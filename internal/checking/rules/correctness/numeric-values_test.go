package correctness_test

import (
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/checking/rules/correctness"
	"actionlint.kjanat.dev/v2/internal/checking/rules/reporting"
	"actionlint.kjanat.dev/v2/internal/model/applicability"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"
)

func floatActionInputFindings(t *testing.T, content string) []reporting.StepFinding {
	t.Helper()
	ast, errs := parser.ParseWorkflow([]byte(content))
	if len(errs) != 0 {
		t.Fatalf("%s: %v", content, errs)
	}
	check := correctness.NumericValuesRule.Checks(define.RuleInputs{})
	var out []reporting.StepFinding
	for _, job := range workflows.Bind("test", content, ast, false, "").Workflow().Jobs() {
		for step := range job.Steps() {
			out = append(out, check.Step(step)...)
		}
	}
	return out
}

func applyEdit(content string, start, end sourcetext.Position, replacement string) string {
	lines := strings.SplitAfter(content, "\n")
	offset := func(pos sourcetext.Position) int {
		prefix := strings.Join(lines[:pos.Line-1], "")
		return len(prefix) + len(string([]rune(lines[pos.Line-1])[:pos.Column-1]))
	}
	return content[:offset(start)] + replacement + content[offset(end):]
}

func TestFloatActionInputsWithTrailingZeros(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, with, message, fixed string
	}{
		{"python minor version", "python-version: 3.10", `input "python-version" receives 3.1 instead of 3.10. YAML reads an unquoted 3.10 as a number. Quote it to pass "3.10"`, `python-version: "3.10"`},
		{"node version", "node-version: 1.30 # pinned", `input "node-version" receives 1.3 instead of 1.30. YAML reads an unquoted 1.30 as a number. Quote it to pass "1.30"`, `node-version: "1.30" # pinned`},
		{"whole number", "go-version: 1.0", `input "go-version" receives 1 instead of 1.0. YAML reads an unquoted 1.0 as a number. Quote it to pass "1.0"`, `go-version: "1.0"`},
		{"signed", "offset: +2.50", `input "offset" receives 2.5 instead of +2.50. YAML reads an unquoted +2.50 as a number. Quote it to pass "+2.50"`, `offset: "+2.50"`},
		{"leading dot", "ratio: .50", `input "ratio" receives 0.5 instead of .50. YAML reads an unquoted .50 as a number. Quote it to pass ".50"`, `ratio: ".50"`},
		{"negative zero", "level: -0.0", `input "level" loses the trailing zeros of -0.0. YAML reads an unquoted -0.0 as a number. Quote it to pass "-0.0"`, `level: "-0.0"`},
		{"exponent formatting", "size: 1000000000000000000.0", `input "size" loses the trailing zeros of 1000000000000000000.0. YAML reads an unquoted 1000000000000000000.0 as a number. Quote it to pass "1000000000000000000.0"`, `size: "1000000000000000000.0"`},
		{"quoted", `python-version: "3.10"`, "", ""},
		{"single quoted", `python-version: '3.10'`, "", ""},
		{"three segments", "node-version: 1.20.1", "", ""},
		{"no trailing zero", "python-version: 3.9", "", ""},
		{"integer", "node-version: 20", "", ""},
		{"exponent", "size: 1.50e3", "", ""},
		{"infinity", "limit: .inf", "", ""},
		{"explicit float tag", "python-version: !!float 3.10", "", ""},
		{"expression", "python-version: ${{ matrix.python }}", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			content := "on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/setup-python@v6\n        with:\n          " + tc.with + "\n"
			findings := floatActionInputFindings(t, content)
			if tc.message == "" {
				if len(findings) != 0 {
					t.Fatalf("unexpected findings: %+v", findings)
				}
				return
			}
			if len(findings) != 1 {
				t.Fatalf("findings: %+v", findings)
			}
			got := findings[0]
			if got.Rule != "numeric-values" || got.Code != "trailing-zero-float-input" || got.Message != tc.message || got.Start != (sourcetext.Position{Line: 8, Column: 11 + strings.Index(tc.with, ":") + 2}) || !got.Step.Present() {
				t.Fatalf("finding: %+v", got.Finding)
			}
			if len(got.Fixes) != 1 || got.Fixes[0].Applicability != applicability.Suggested || len(got.Fixes[0].Edits) != 1 {
				t.Fatalf("fixes: %+v", got.Fixes)
			}
			edit := got.Fixes[0].Edits[0]
			fixed := applyEdit(content, edit.Start, edit.End, edit.Replacement)
			if !strings.Contains(fixed, "          "+tc.fixed+"\n") {
				t.Fatalf("fixed source:\n%s", fixed)
			}
			if again := floatActionInputFindings(t, fixed); len(again) != 0 {
				t.Fatalf("fix leaves findings: %+v", again)
			}
		})
	}
}

func TestFloatActionInputsWithTrailingZerosInFlowMapping(t *testing.T) {
	t.Parallel()
	content := "on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - {uses: actions/setup-node@v6, with: {node-version: 1.30, cache: npm, python-version: 3.10}}\n"
	findings := floatActionInputFindings(t, content)
	if len(findings) != 2 || !strings.HasPrefix(findings[0].Message, `input "node-version" receives 1.3 `) || !strings.HasPrefix(findings[1].Message, `input "python-version" receives 3.1 `) {
		t.Fatalf("findings: %+v", findings)
	}
	fixed := content
	for _, finding := range slices.Backward(findings) {
		edit := finding.Fixes[0].Edits[0]
		fixed = applyEdit(fixed, edit.Start, edit.End, edit.Replacement)
	}
	if want := `with: {node-version: "1.30", cache: npm, python-version: "3.10"}}`; !strings.Contains(fixed, want) {
		t.Fatalf("fixed source:\n%s", fixed)
	}
	if again := floatActionInputFindings(t, fixed); len(again) != 0 {
		t.Fatalf("fix leaves findings: %+v", again)
	}
}

func TestFloatActionInputsWithTrailingZerosThroughAnchor(t *testing.T) {
	t.Parallel()
	content := "on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/setup-python@v6\n        with:\n          python-version: &python 3.10\n      - uses: actions/setup-python@v6\n        with:\n          python-version: *python\n"
	findings := floatActionInputFindings(t, content)
	if len(findings) != 1 || findings[0].Start != (sourcetext.Position{Line: 8, Column: 27}) || len(findings[0].Fixes) != 1 {
		t.Fatalf("findings: %+v", findings)
	}
	edit := findings[0].Fixes[0].Edits[0]
	fixed := applyEdit(content, edit.Start, edit.End, edit.Replacement)
	if !strings.Contains(fixed, `python-version: &python "3.10"`+"\n") {
		t.Fatalf("fixed source:\n%s", fixed)
	}
	if again := floatActionInputFindings(t, fixed); len(again) != 0 {
		t.Fatalf("fix leaves findings: %+v", again)
	}
}

func TestFloatActionInputsWithTrailingZerosSkipsRunSteps(t *testing.T) {
	t.Parallel()
	content := "on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo 3.10\n        env:\n          VERSION: 3.10\n"
	if findings := floatActionInputFindings(t, content); len(findings) != 0 {
		t.Fatalf("unexpected findings: %+v", findings)
	}
}
