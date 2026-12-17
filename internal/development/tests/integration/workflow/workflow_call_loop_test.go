package workflow_test

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
)

func calledWorkflowThatCalls(next string) string {
	source := "on: workflow_call\npermissions: {}\njobs:\n"
	if next == "" {
		return source + "  work:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo\n"
	}
	return source + "  next:\n    uses: ./.github/workflows/" + next + "\n"
}

func TestWorkflowCallLoopIsReportedAtEachCallIntoTheLoop(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{"chain without a loop", map[string]string{"first.yml": calledWorkflowThatCalls("second.yml"), "second.yml": calledWorkflowThatCalls("")}, nil},
		{"loop of two workflows", map[string]string{"first.yml": calledWorkflowThatCalls("second.yml"), "second.yml": calledWorkflowThatCalls("first.yml")}, []string{
			".github/workflows/entry.yml:5:11 workflow-call",
			".github/workflows/first.yml:5:11 workflow-call",
			".github/workflows/second.yml:5:11 workflow-call",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, _ := testutil.ExecutableFixture(t, "shellcheck")
			fixturefiles.Write(t, root, ".github/actionlint.yaml", "tools: {shellcheck: false, ruff: false}\n")
			paths := []string{fixturefiles.Write(t, root, ".github/workflows/entry.yml", "on: push\npermissions: {}\njobs:\n  call:\n    uses: ./.github/workflows/first.yml\n")}
			for _, name := range slices.Sorted(maps.Keys(tc.files)) {
				paths = append(paths, fixturefiles.Write(t, root, ".github/workflows/"+name, tc.files[name]))
			}
			result, err := checking.Check(t.Context(), checking.Options{WorkingDir: root}, checkrequest.Request{Kind: checkrequest.Files, Paths: paths})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, diagnostic := range result.Diagnostics {
				got = append(got, fmt.Sprintf("%s:%d:%d %s", filepath.ToSlash(diagnostic.Path), diagnostic.Start.Line, diagnostic.Start.Column, diagnostic.Rule))
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("findings = %q, want %q", got, tc.want)
			}
		})
	}
}
