package workflowrun

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"
)

func TestFailureConditions(t *testing.T) {
	t.Parallel()
	source := `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - id: tolerated
        continue-on-error: true
        run: exit 5
      - id: fail
        if: steps.tolerated.outcome == 'failure' && steps.tolerated.conclusion == 'success'
        run: exit 7
      - id: skip
        run: exit 99
      - id: cleanup
        if: always() && failure() && !cancelled()
        run: exit 8
`
	ids := []string{}
	report, err := Run(t.Context(), source, Request{}, func(_ context.Context, cmd Command) (Result, error) {
		ids = append(ids, cmd.ID)
		return Result{Code: map[string]int{"tolerated": 5, "fail": 7, "cleanup": 8}[cmd.ID]}, nil
	})
	if err != nil || report.Code != 7 || !slices.Equal(ids, []string{"tolerated", "fail", "cleanup"}) {
		t.Fatalf("ran %v, report %+v, error %v", ids, report, err)
	}
}

func TestEnvironmentRecords(t *testing.T) {
	t.Parallel()
	got, err := Records("A=x=y\r\nB<<END\r\none\r\n\r\nthree\r\nEND\r\n")
	if err != nil || !maps.Equal(got, map[string]string{"A": "x=y", "B": "one\r\n\r\nthree"}) {
		t.Fatalf("records: %v, %v", got, err)
	}
	got, err = Records("OUT<<END\none\r\ntwo\nEND\n")
	if err != nil || got["OUT"] != "one\r\ntwo" {
		t.Fatalf("mixed line endings: %q, %v", got["OUT"], err)
	}
	if _, err := Records("A<<EOF\nunterminated"); err == nil {
		t.Fatal("accepted unterminated value")
	}
}

func TestMatrixFromDependencyAxis(t *testing.T) {
	t.Parallel()
	source := `on: push
jobs:
  plan:
    runs-on: ubuntu-latest
    outputs:
      versions: ${{ steps.plan.outputs.list }}
    steps:
      - id: plan
        run: generate
  test:
    runs-on: ubuntu-latest
    needs: plan
    strategy:
      matrix:
        version: ${{ fromJSON(needs.plan.outputs.versions) }}
        include: [{version: 2, extra: second}]
    steps:
      - run: echo "${{ matrix.version }}"
`
	report, err := Run(t.Context(), source, Request{Job: "test"}, func(_ context.Context, c Command) (Result, error) {
		if c.ID == "plan" {
			return Result{Outputs: map[string]string{"list": "[1,2]"}}, nil
		}
		return Result{Stdout: c.Script}, nil
	})
	if err != nil || len(report.Jobs) != 3 || len(report.Jobs[1].Steps) == 0 || report.Jobs[1].Steps[0].Stdout != `echo "1"` || report.Jobs[2].Matrix["extra"] != "second" {
		t.Fatalf("jobs %+v, err %v", report.Jobs, err)
	}
}

func TestParentCancellation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	called := false
	_, err := Run(ctx, "on: push\njobs:\n  x:\n    runs-on: ubuntu-latest\n    steps: [{run: echo}]\n", Request{}, func(context.Context, Command) (Result, error) { called = true; return Result{}, nil })
	if called {
		t.Fatal("cancelled row started")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}
