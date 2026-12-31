package workflow_test

import (
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
)

func TestReusableWorkflowInputInsertionDiagnostic(t *testing.T) {
	t.Parallel()
	const caller = "on: push\npermissions: {}\njobs:\n  call:\n    uses: ./.github/workflows/callee.yml\n    with:\n"
	const callee = "on:\n  workflow_call:\n    inputs:\n      name:\n        type: string\n        required: true\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ok\n"
	for _, tc := range []struct {
		name, inputs string
		want         []string
	}{
		{"insertion", "      ${{ insert }}: ${{ fromJSON('{\"name\":\"ok\"}') }}\n", []string{".github/workflows/caller.yml:7:7 syntax-check"}},
		{"insertion alongside an explicit input", "      name: ok\n      ${{ insert }}: ${{ fromJSON('{}') }}\n", []string{".github/workflows/caller.yml:8:7 syntax-check"}},
		{"insertion alongside a misspelled input", "      typo: ok\n      ${{ insert }}: ${{ fromJSON('{}') }}\n", []string{".github/workflows/caller.yml:7:7 workflow-call", ".github/workflows/caller.yml:8:7 syntax-check"}},
		{"explicit input", "      name: ok\n", nil},
		{"unknown input", "      typo: ok\n", []string{".github/workflows/caller.yml:5:11 workflow-call", ".github/workflows/caller.yml:7:7 workflow-call"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			fixturefiles.Write(t, root, ".github/workflows/callee.yml", callee)
			fixturefiles.Write(t, root, ".github/workflows/caller.yml", caller+tc.inputs)
			if reported := findingsOfTheWorkflowFile(t, root, ".github/workflows/caller.yml"); !slices.Equal(reported, tc.want) {
				t.Fatalf("got %q, want %q", reported, tc.want)
			}
		})
	}
}
