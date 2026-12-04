package suppression_test

import (
	"reflect"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/results"
)

const scriptCommentSteps = `- shell: actions-shell deno {0}
  run: |
    // actionlint:ignore-next-line script-interpolation -- Import from the workflow commit
    import { input } from 'https://raw.githubusercontent.com/${{ github.repository }}/${{ github.sha }}/lib.ts';
    const ref = '${{ github.ref_name }}'; // actionlint:ignore script-interpolation
    console.log('${{ github.workflow }}');
`

func indent(text, prefix string) string {
	return strings.ReplaceAll(strings.TrimSuffix(text, "\n"), "\n", "\n"+prefix) + "\n"
}

func scriptCommentFindings(diagnostics []results.Diagnostic) map[string][]int {
	lines := map[string][]int{}
	for _, diagnostic := range diagnostics {
		lines[diagnostic.Rule] = append(lines[diagnostic.Rule], diagnostic.Start.Line)
	}
	return lines
}

func TestJavaScriptCommentSuppressionInWorkflow(t *testing.T) {
	t.Parallel()
	source := "on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      " +
		indent(scriptCommentSteps, "      ") + "      - shell: node {0}\n        run: |\n          f(); // actionlint:ignore script-interpolation\n" +
		"          const a = '${{ github.ref_name }}'; // ignore script-interpolation/unknown-script-value\n" +
		"          const b = '${{ github.ref_name }}'; // ignore script-interpolation/other-code\n"
	got := scriptCommentFindings(testutil.WorkflowDiagnostics(t, source, ""))
	if want := map[string][]int{"script-interpolation": {12, 17}, "unused-suppression": {15, 17}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestJavaScriptCommentSuppressionInCompositeAction(t *testing.T) {
	t.Parallel()
	root, _ := testutil.ExecutableFixture(t, "shellcheck")
	fixturefiles.Write(t, root, ".github/actionlint.yaml", "tools: {shellcheck: false, ruff: false}\n")
	fixturefiles.Write(t, root, "inner/action.yml", "name: inner\ndescription: test\nruns:\n  using: composite\n  steps:\n    "+indent(scriptCommentSteps, "    "))
	result := testutil.Composite(t, root, "- uses: ./inner", checking.Options{})
	if len(result.Diagnostics) != 1 || result.Diagnostics[0].Rule != "script-interpolation" || result.Diagnostics[0].Start.Line != 11 {
		t.Fatalf("want only the unsuppressed interpolation on line 11: %+v", result.Diagnostics)
	}
}
