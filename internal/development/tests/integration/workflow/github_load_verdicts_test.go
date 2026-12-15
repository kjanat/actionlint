package workflow_test

import (
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/finding"
)

func requireWorkflowFindings(t *testing.T, source string, want ...string) {
	t.Helper()
	diagnostics := testutil.WorkflowDiagnostics(t, source, "")
	slices.SortFunc(diagnostics, func(a, b results.Diagnostic) int {
		return finding.Compare(finding.FromDiagnostic(a), finding.FromDiagnostic(b))
	})
	got := make([]string, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		got = append(got, formatDiagnostic(diagnostic))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("findings differ\n got: %q\nwant: %q", got, want)
	}
}

func TestEmptyKeyFromAnInsertedExpressionIsReportedOnce(t *testing.T) {
	t.Parallel()
	requireWorkflowFindings(t, `on: push
permissions: {}
env:
  ${{ insert }}: ${{ fromJSON('{"":"x"}') }}
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
`,
		`test.yaml:4:18: env has an empty property name [expression]`,
	)
}
