package workflowrun

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestMatrixExpressionsInSequences(t *testing.T) {
	t.Parallel()
	source := `on: push
jobs:
  plan:
    runs-on: ubuntu-latest
    outputs:
      versions: ${{ steps.data.outputs.versions }}
      extra: ${{ steps.data.outputs.extra }}
      excluded: ${{ steps.data.outputs.excluded }}
      number: ${{ steps.data.outputs.number }}
    steps: [{id: data, run: generate}]
  test:
    runs-on: ubuntu-latest
    needs: plan
    strategy:
      matrix:
        version:
          - " ${{ fromJSON(needs.plan.outputs.number) }} "
          - ${{ fromJSON(needs.plan.outputs.versions) }}
        exclude:
          - ${{ fromJSON(needs.plan.outputs.excluded) }}
        include:
          - ${{ fromJSON(needs.plan.outputs.extra) }}
    steps: [{run: echo}]
`
	report, err := Run(t.Context(), source, Request{Job: "test"}, func(_ context.Context, c Command) (Result, error) {
		if c.ID == "data" {
			return Result{Outputs: map[string]string{"number": "1", "versions": "[2,3]", "excluded": `[{"version":2}]`, "extra": `[{"version":3,"label":"last"}]`}}, nil
		}
		return Result{}, nil
	})
	if err != nil || len(report.Jobs) != 3 || report.Jobs[1].Matrix["version"] != float64(1) || report.Jobs[2].Matrix["version"] != float64(3) || report.Jobs[2].Matrix["label"] != "last" {
		t.Fatalf("jobs %+v, error %v", report.Jobs, err)
	}
}

func TestJSONMatrixAxisOrder(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, json, expression string }{
		{"object", `{"version":[1,2],"os":["linux","mac"]}`, "fromJSON(needs.plan.outputs.data)"},
		{"nested object", `{"build":{"version":[1,2],"os":["linux","mac"]}}`, "fromJSON(needs.plan.outputs.data).build"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			source := fmt.Sprintf(`on: push
jobs:
  plan:
    runs-on: ubuntu-latest
    outputs: {data: "${{ steps.plan.outputs.data }}"}
    steps: [{id: plan, run: plan}]
  build:
    needs: plan
    runs-on: ubuntu-latest
    strategy:
      matrix: ${{ %s }}
    steps:
      - run: ${{ strategy.job-index }}-${{ matrix.version }}-${{ matrix.os }}
`, tt.expression)
			report, err := Run(t.Context(), source, Request{Job: "build"}, func(_ context.Context, c Command) (Result, error) {
				if c.ID == "plan" {
					return Result{Outputs: map[string]string{"data": tt.json}}, nil
				}
				return Result{Stdout: c.Script}, nil
			})
			want := []string{"0-1-linux", "1-1-mac", "2-2-linux", "3-2-mac"}
			if err != nil || len(report.Jobs) != 1+len(want) {
				t.Fatalf("jobs %+v, error %v", report.Jobs, err)
			}
			for i, row := range report.Jobs[1:] {
				if len(row.Steps) != 1 || row.Steps[0].Stdout != want[i] {
					t.Errorf("row %d: %+v, want %q", i, row, want[i])
				}
			}
		})
	}
}

func TestFailedAndSkippedJobAncestors(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, predicate, needs, want string
		exit                         int
	}{
		{"skipped dependency", "false", "[bridge, first]", "skipped", 0},
		{"failed ancestor", "true", "bridge", "success", 7},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			source := fmt.Sprintf(`on: push
jobs:
  first:
    if: ${{ %s }}
    runs-on: ubuntu-latest
    steps: [{id: first, run: first}]
  bridge:
    if: always()
    runs-on: ubuntu-latest
    needs: first
    steps: [{id: bridge, run: bridge}]
  last:
    if: failure()
    needs: %s
    runs-on: ubuntu-latest
    steps: [{id: last, run: last}]
`, tt.predicate, tt.needs)
			report, err := Run(t.Context(), source, Request{Job: "last"}, func(_ context.Context, c Command) (Result, error) {
				if c.ID == "first" {
					return Result{Code: tt.exit}, nil
				}
				return Result{}, nil
			})
			if err != nil || len(report.Jobs) != 3 || report.Jobs[2].Status != tt.want {
				t.Fatalf("jobs %+v, error %v", report.Jobs, err)
			}
		})
	}
}

func TestMatrixOutputFromLastCompletedRow(t *testing.T) {
	t.Parallel()
	source := `on: push
jobs:
  build:
    runs-on: ubuntu-latest
    strategy: {matrix: {row: [slow, fast, empty]}}
    outputs: {version: "${{ steps.set.outputs.version }}"}
    steps:
      - id: set
        run: ${{ matrix.row }}
  read:
    needs: build
    runs-on: ubuntu-latest
    steps: [{run: "echo ${{ needs.build.outputs.version }}"}]
`
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	fastFinished := make(chan struct{})
	report, err := Run(ctx, source, Request{Job: "read"}, func(ctx context.Context, c Command) (Result, error) {
		switch c.Script {
		case "slow":
			select {
			case <-fastFinished:
			case <-ctx.Done():
				return Result{}, ctx.Err()
			}
		case "empty":
			// The second worker starts the third row after the fast row has completed.
			close(fastFinished)
			return Result{Outputs: map[string]string{"version": ""}}, nil
		case "fast":
		default:
			return Result{Stdout: c.Script}, nil
		}
		return Result{Outputs: map[string]string{"version": c.Script}}, nil
	})
	if err != nil || len(report.Jobs) != 4 || report.Jobs[0].Matrix["row"] != "slow" || len(report.Jobs[3].Steps) != 1 || report.Jobs[3].Steps[0].Stdout != "echo slow" {
		t.Fatalf("jobs %+v, error %v", report.Jobs, err)
	}
}

func TestMatrixRetainsErrorDuringCleanup(t *testing.T) {
	t.Parallel()
	source := `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    strategy: {matrix: {row: [error, failure]}}
    steps: [{run: "${{ matrix.row }}"}]
`
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	enteredCleanup := make(chan struct{})
	var cancelled <-chan struct{}
	req := Request{End: func(session string) {
		if session == "test/0" {
			close(enteredCleanup)
			select {
			case <-cancelled:
			case <-ctx.Done():
			}
		}
	}}
	sentinel := errors.New("guest disconnected")
	_, err := Run(ctx, source, req, func(ctx context.Context, c Command) (Result, error) {
		if c.Script == "error" {
			cancelled = ctx.Done()
			return Result{}, sentinel
		}
		select {
		case <-enteredCleanup:
			return Result{Code: 1}, nil
		case <-ctx.Done():
			return Result{}, ctx.Err()
		}
	})
	if !errors.Is(err, sentinel) {
		t.Errorf("matrix error %v, want %v", err, sentinel)
	}
}
