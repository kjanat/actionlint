package workflow_test

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
	"actionlint.kjanat.dev/v2/internal/results"
)

func trailingZeroFloatInputs(diagnostics []results.Diagnostic) []results.Diagnostic {
	var out []results.Diagnostic
	for _, diagnostic := range diagnostics {
		if diagnostic.Rule == "numeric-values" && diagnostic.Code == "trailing-zero-float-input" {
			out = append(out, diagnostic)
		}
	}
	return out
}

func TestTrailingZeroFloatInputEnabledByDefault(t *testing.T) {
	t.Parallel()
	source := "on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/setup-python@v6\n        with:\n          python-version: 3.10\n      - uses: actions/setup-node@v6\n        with:\n          node-version: 1.20.1\n"
	findings := trailingZeroFloatInputs(testutil.WorkflowDiagnostics(t, source, "tools: {shellcheck: false, ruff: false}\n"))
	if len(findings) != 1 || findings[0].Severity != "warning" || findings[0].Start != (sourcetext.Position{Line: 9, Column: 27}) || len(findings[0].Fixes) != 1 {
		t.Fatalf("findings: %+v", findings)
	}
	off := testutil.WorkflowDiagnostics(t, source, "tools: {shellcheck: false, ruff: false}\nlint: {rules: {correctness: {numeric-values: off}}}")
	if got := trailingZeroFloatInputs(off); len(got) != 0 {
		t.Fatalf("disabled rule reported: %+v", got)
	}
}

func TestTrailingZeroFloatInputInCompositeAction(t *testing.T) {
	t.Parallel()
	root, _ := testutil.ExecutableFixture(t, "shellcheck")
	config := "tools: {shellcheck: false, ruff: false}\n"
	fixturefiles.Write(t, root, ".github/actionlint.yaml", config)
	body := "name: inner\ndescription: test\nruns:\n  using: composite\n  steps:\n    - uses: actions/setup-go@v6\n      with:\n        go-version: 1.20\n"
	fixturefiles.Write(t, root, "inner/action.yml", body)
	cfg, err := checking.ConfigurationRules().ParseConfig([]byte(config))
	if err != nil {
		t.Fatal(err)
	}
	standalone, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: root}, []workspace.InputFile{{Path: "inner/action.yml", Content: []byte(body), Config: cfg}})
	if err != nil {
		t.Fatal(err)
	}
	invoked := testutil.Composite(t, root, "- uses: ./inner", checking.Options{})
	for name, diagnostics := range map[string][]results.Diagnostic{"standalone": results.Diagnostics(standalone.Diagnostics), "invoked": results.Diagnostics(invoked.Diagnostics)} {
		findings := trailingZeroFloatInputs(diagnostics)
		if len(findings) != 1 || findings[0].Start != (sourcetext.Position{Line: 8, Column: 21}) || len(findings[0].Fixes) != 1 || findings[0].Fixes[0].Edits[0].Start != (sourcetext.Position{Line: 8, Column: 21}) || findings[0].Message != `input "go-version" receives 1.2 instead of 1.20. YAML reads an unquoted 1.20 as a number. Quote it to pass "1.20"` {
			t.Fatalf("%s findings: %+v", name, diagnostics)
		}
	}
}
