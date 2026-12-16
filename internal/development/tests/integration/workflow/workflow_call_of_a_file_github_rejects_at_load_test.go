package workflow_test

import (
	"slices"
	"strings"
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
			name: "unknown key at the workflow root",
			called: `on: workflow_call
bogus: 1
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
permissions: {}
`,
			want: []string{`caller.yml:4:11: reusable workflow "./.github/workflows/called.yml" has an error that GitHub rejects at load, and GitHub rejects the workflow that calls it. line:2, column:1: unexpected key "bogus" for "workflow" section. expected one of "cache-mode", "concurrency", "defaults", "description", "env", "jobs", "name", "on", "permissions", "run-name" [workflow-call]`},
		},
		{
			name: "unknown key on a step",
			called: `on: workflow_call
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
        bogus: 1
permissions: {}
`,
			want: []string{`caller.yml:4:11: reusable workflow "./.github/workflows/called.yml" has an error that GitHub rejects at load, and GitHub rejects the workflow that calls it. line:7, column:9: unexpected key "bogus" for step to run shell command. expected one of "background", "continue-on-error", "env", "id", "if", "name", "run", "shell", "timeout-minutes", "working-directory" [workflow-call]`},
		},
		{
			name: "unknown key under an event",
			called: `on:
  workflow_call:
  push:
    bogus: [a]
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
permissions: {}
`,
			want: []string{},
		},
		{
			name: "expression longer than 21000 characters",
			called: `on: workflow_call
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo ${{ '` + strings.Repeat("x", 20999) + `' }}
permissions: {}
`,
			want: []string{`caller.yml:4:11: reusable workflow "./.github/workflows/called.yml" has an error that GitHub rejects at load, and GitHub rejects the workflow that calls it. line:6, column:19: the expression is 21001 characters long, and GitHub rejects an expression longer than 21000 characters when it loads the workflow [workflow-call]`},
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
