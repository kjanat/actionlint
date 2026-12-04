package runneracquisition

import (
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/runners"
	"actionlint.kjanat.dev/v2/internal/model/runners/runnerapi"
)

func TestContainerTargetsCoverEachConditionalRunnerAndMatrixRow(t *testing.T) {
	t.Parallel()
	fixture := runnerSource(t, "on: push\njobs:\n  test:\n    strategy:\n      matrix: {node: ['20', '22']}\n    runs-on: ${{ github.ref == 'refs/heads/main' && 'windows-latest' || 'ubuntu-latest' }}\n    container: node:${{ matrix.node }}\n    steps:\n      - run: echo ok\n")
	knowledge, err := Prepare(t.Context(), fixture.Snapshot, nil, runnerapi.Options{}, "scope")
	if err != nil {
		t.Fatal(err)
	}
	got := knowledge.ContainerLimitations(fixture.Views["test"])
	var nodes []string
	for _, target := range got {
		node, _ := target.Matrix.Get("node")
		text, _ := node.ScalarString()
		if target.Runner != "windows-latest" || target.Limitation != runners.ContainerRequiresLinux || !target.MatrixKnown {
			t.Fatalf("target=%+v, want windows-latest with its matrix row", target)
		}
		nodes = append(nodes, text)
	}
	if !slices.Equal(nodes, []string{"20", "22"}) {
		t.Fatalf("targets=%+v, want one windows-latest target per matrix row", got)
	}
}

func TestContainerTargetsSkipConditionalRunnerThatDependsOnMatrixRow(t *testing.T) {
	t.Parallel()
	for _, condition := range []string{"matrix.os == 'windows-latest'", "strategy.job-index == 5"} {
		t.Run(condition, func(t *testing.T) {
			t.Parallel()
			fixture := runnerSource(t, "on: push\njobs:\n  test:\n    strategy:\n      matrix: {os: [ubuntu-latest, ubuntu-24.04]}\n    runs-on: ${{ "+condition+" && 'windows-latest' || 'ubuntu-latest' }}\n    container: node:20\n    steps:\n      - run: echo ok\n")
			knowledge, err := Prepare(t.Context(), fixture.Snapshot, nil, runnerapi.Options{}, "scope")
			if err != nil {
				t.Fatal(err)
			}
			if got := knowledge.ContainerLimitations(fixture.Views["test"]); len(got) != 0 {
				t.Fatalf("targets=%+v, want none for a runner choice that depends on the matrix row", got)
			}
		})
	}
}

func TestContainerTargetsUseProviderEvidence(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		os        runnerapi.OS
		freshness runnerapi.Freshness
		complete  bool
		want      int
	}{
		{"Windows", runnerapi.Windows, runnerapi.Fresh, true, 1},
		{"macOS", runnerapi.MacOS, runnerapi.Fresh, true, 1},
		{"Linux overrides label", runnerapi.Linux, runnerapi.Fresh, true, 0},
		{"unknown", runnerapi.UnknownOS, runnerapi.Fresh, true, 0},
		{"stale", runnerapi.Windows, runnerapi.Stale, true, 0},
		{"incomplete", runnerapi.Windows, runnerapi.Fresh, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fixture := runnerWorkflow(t, "ubuntu-slim")
			provider := &testProvider{resolve: func(request runnerapi.Request) ([]runnerapi.Answer, error) {
				answers := make([]runnerapi.Answer, len(request.Selectors))
				for i := range answers {
					answers[i] = runnerapi.Answer{Resolution: runnerapi.Resolved{Candidates: []runnerapi.Candidate{{Name: "configured", OS: tc.os}}}, DatasetStatus: runnerapi.DatasetStatus{DatasetID: "custom", Scope: request.Scope, Freshness: tc.freshness, Complete: tc.complete}}
				}
				return answers, nil
			}}
			knowledge, err := Prepare(t.Context(), fixture.Snapshot, nil, runnerapi.Options{Provider: "queues", Providers: []runnerapi.Registration{{Provider: provider, ImplementationID: "test"}}}, "scope")
			if err != nil {
				t.Fatal(err)
			}
			if got := knowledge.ContainerLimitations(fixture.Views["test"]); len(got) != tc.want {
				t.Fatalf("targets=%+v, want %d", got, tc.want)
			}
		})
	}
}
