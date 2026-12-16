package workflow_test

import (
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
)

func TestCallOutsideTheWorkflowsDirectoryGetsNoFindingFromTheCalledFile(t *testing.T) {
	t.Parallel()
	const called = `on:
  workflow_call:
    inputs:
      count:
        type: number
      label:
        type: string
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
permissions: {}
`
	for directory, want := range map[string][]string{
		".github/workflows": {
			`caller.yml:6:14: input "count" is typed as number by reusable workflow "./.github/workflows/called.yml". bool value cannot be assigned [expression]`,
			`caller.yml:7:14: YAML reads the unquoted 1.10 as the number 1.1. Quote it to keep "1.10" [numeric-values]`,
		},
		"workflows": {`caller.yml:4:11: reusable workflow call "./workflows/called.yml" at "uses" names a file outside ".github/workflows". GitHub calls only a workflow file that lies directly in that directory [workflow-call]`},
	} {
		t.Run(directory, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			fixturefiles.Write(t, root, directory+"/called.yml", called)
			caller := `on: push
jobs:
  call:
    uses: ./` + directory + `/called.yml
    with:
      count: true
      label: 1.10
permissions: {}
`
			result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: root}, []workspace.InputFile{{Path: "caller.yml", Content: []byte(caller), Project: workspace.Identity(root)}})
			if err != nil {
				t.Fatal(err)
			}
			got := make([]string, 0, len(result.Diagnostics))
			for _, diagnostic := range result.Diagnostics {
				got = append(got, formatDiagnostic(diagnostic.Diagnostic))
			}
			if !slices.Equal(got, want) {
				t.Fatalf("findings differ\n got: %q\nwant: %q", got, want)
			}
		})
	}
}
