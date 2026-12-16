package workflow_test

import (
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
)

const callerOfVersionOutput = `on: push
jobs:
  call:
    uses: ./.github/workflows/called.yml
permissions: {}
`

// Runs 49750411848 and 49750412345 of kjanat/actionlint-rs measured the first two callees.
func TestCallOfAWorkflowThatGitHubRejectsAtLoad(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, called string
		want         []string
	}{
		{
			name: "unknown context in an output value",
			called: `on:
  workflow_call:
    outputs:
      version:
        value: ${{ outputs.version }}
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
permissions: {}
`,
			want: []string{`caller.yml:4:11: reusable workflow "./.github/workflows/called.yml" has an error that GitHub rejects at load, and GitHub rejects the workflow that calls it. line:5, column:20: undefined variable "outputs". available variables are "env", "github", "inputs", "job", "jobs", "matrix", "needs", "runner", "secrets", "steps", "strategy", "vars" [workflow-call]`},
		},
		{
			name: "job output in an output value",
			called: `on:
  workflow_call:
    outputs:
      version:
        value: ${{ jobs.test.outputs.version }}
jobs:
  test:
    runs-on: ubuntu-latest
    outputs:
      version: ${{ steps.v.outputs.version }}
    steps:
      - run: echo
        id: v
permissions: {}
`,
			want: []string{},
		},
		{
			name: "input default that fails the run at startup",
			called: `on:
  workflow_call:
    inputs:
      count:
        type: number
        default: ${{ 'text' }}
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
permissions: {}
`,
			want: []string{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			fixturefiles.Write(t, root, ".github/workflows/called.yml", tc.called)
			result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: root}, []workspace.InputFile{{Path: "caller.yml", Content: []byte(callerOfVersionOutput), Project: workspace.Identity(root)}})
			if err != nil {
				t.Fatal(err)
			}
			got := make([]string, 0, len(result.Diagnostics))
			for _, diagnostic := range result.Diagnostics {
				got = append(got, formatDiagnostic(diagnostic.Diagnostic))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("findings differ\n got: %q\nwant: %q", got, tc.want)
			}
		})
	}
}
