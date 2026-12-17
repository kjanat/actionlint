package correctness_test

import (
	"fmt"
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

func trailingZeroFloatFindings(t *testing.T, content string) []reporting.StepFinding {
	t.Helper()
	return trailingZeroFloatFindingsBesideSyntaxFindings(t, content, "[]")
}

func trailingZeroFloatFindingsBesideSyntaxFindings(t *testing.T, content, syntaxFindings string) []reporting.StepFinding {
	t.Helper()
	ast, errs := parser.ParseWorkflow([]byte(content))
	if got := fmt.Sprint(errs); got != syntaxFindings {
		t.Fatalf("%s: syntax findings %s, want %s", content, got, syntaxFindings)
	}
	check := correctness.NumericValuesRule.Checks(define.RuleInputs{})
	workflow := workflows.Bind("test", content, ast, false, "").Workflow()
	out := check.Workflow(workflow)
	for _, job := range workflow.Jobs() {
		for _, finding := range check.Job(job) {
			if finding.Code == "trailing-zero-float" {
				out = append(out, finding)
			}
		}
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

type expectedFloat struct {
	line, column int
	text         string
}

func checkTrailingZeroFloats(t *testing.T, content string, want []expectedFloat, quoted ...string) {
	t.Helper()
	checkTrailingZeroFloatsBesideSyntaxFindings(t, content, "[]", want, quoted...)
}

func checkTrailingZeroFloatsBesideSyntaxFindings(t *testing.T, content, syntaxFindings string, want []expectedFloat, quoted ...string) {
	t.Helper()
	findings := trailingZeroFloatFindingsBesideSyntaxFindings(t, content, syntaxFindings)
	if len(findings) != len(want) {
		t.Fatalf("findings: %+v", findings)
	}
	for i, w := range want {
		got := findings[i]
		if got.Rule != "numeric-values" || got.Code != "trailing-zero-float" || got.Start != (sourcetext.Position{Line: w.line, Column: w.column}) || !strings.HasPrefix(got.Message, "YAML reads the unquoted "+w.text+" as ") {
			t.Fatalf("finding %d: %+v", i, got.Finding)
		}
		if len(got.Fixes) != 1 || got.Fixes[0].Applicability != applicability.Suggested || len(got.Fixes[0].Edits) != 1 {
			t.Fatalf("finding %d fixes: %+v", i, got.Fixes)
		}
		if edit := got.Fixes[0].Edits[0]; got.Start != edit.Start || got.End != edit.End || edit.End != (sourcetext.Position{Line: w.line, Column: w.column + len(w.text)}) {
			t.Fatalf("finding %d range %v-%v differs from its fix %+v", i, got.Start, got.End, edit)
		}
	}
	slices.SortFunc(findings, func(a, b reporting.StepFinding) int {
		if a.Fixes[0].Edits[0].Start.IsBefore(b.Fixes[0].Edits[0].Start) {
			return 1
		}
		return -1
	})
	findings = slices.CompactFunc(findings, func(a, b reporting.StepFinding) bool {
		return a.Fixes[0].Edits[0] == b.Fixes[0].Edits[0]
	})
	fixed := content
	for _, finding := range findings {
		edit := finding.Fixes[0].Edits[0]
		fixed = applyEdit(fixed, edit.Start, edit.End, edit.Replacement)
	}
	for _, text := range quoted {
		if !strings.Contains(fixed, text+"\n") {
			t.Fatalf("missing %s in fixed source:\n%s", text, fixed)
		}
	}
	if again := trailingZeroFloatFindingsBesideSyntaxFindings(t, fixed, syntaxFindings); len(again) != 0 {
		t.Fatalf("fix leaves findings: %+v\n%s", again, fixed)
	}
}

func TestTrailingZeroFloatActionInputs(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, with, message, fixed string
	}{
		{"python minor version", "python-version: 3.10", `YAML reads the unquoted 3.10 as the number 3.1. Quote it to keep "3.10"`, `python-version: "3.10"`},
		{"node version", "node-version: 1.30 # pinned", `YAML reads the unquoted 1.30 as the number 1.3. Quote it to keep "1.30"`, `node-version: "1.30" # pinned`},
		{"whole number", "go-version: 1.0", `YAML reads the unquoted 1.0 as the number 1. Quote it to keep "1.0"`, `go-version: "1.0"`},
		{"signed", "offset: +2.50", `YAML reads the unquoted +2.50 as the number 2.5. Quote it to keep "+2.50"`, `offset: "+2.50"`},
		{"leading dot", "ratio: .50", `YAML reads the unquoted .50 as the number 0.5. Quote it to keep ".50"`, `ratio: ".50"`},
		{"negative zero", "level: -0.0", `YAML reads the unquoted -0.0 as a number and drops its trailing zeros. Quote it to keep "-0.0"`, `level: "-0.0"`},
		{"exponent formatting", "size: 1000000000000000000.0", `YAML reads the unquoted 1000000000000000000.0 as a number and drops its trailing zeros. Quote it to keep "1000000000000000000.0"`, `size: "1000000000000000000.0"`},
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
			if tc.message == "" {
				if findings := trailingZeroFloatFindings(t, content); len(findings) != 0 {
					t.Fatalf("unexpected findings: %+v", findings)
				}
				return
			}
			text := strings.Fields(strings.SplitN(tc.with, ": ", 2)[1])[0]
			checkTrailingZeroFloats(t, content, []expectedFloat{{8, 11 + strings.Index(tc.with, ":") + 2, text}}, "          "+tc.fixed)
			if got := trailingZeroFloatFindings(t, content)[0]; got.Message != tc.message || !got.Step.Present() {
				t.Fatalf("finding: %+v", got.Finding)
			}
		})
	}
}

func TestTrailingZeroFloatActionInputsInFlowMapping(t *testing.T) {
	t.Parallel()
	content := "on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - {uses: actions/setup-node@v6, with: {node-version: 1.30, cache: npm, python-version: 3.10}}\n"
	checkTrailingZeroFloats(t, content, []expectedFloat{{6, 60, "1.30"}, {6, 94, "3.10"}},
		`      - {uses: actions/setup-node@v6, with: {node-version: "1.30", cache: npm, python-version: "3.10"}}`)
}

func TestTrailingZeroFloatActionInputInsertions(t *testing.T) {
	t.Parallel()
	content := `on: push
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/setup-python@v6
        with:
          ${{ insert }}:
            python-version: 3.10
            ${{ insert }}:
              cache-version: 1.20
`
	checkTrailingZeroFloatsBesideSyntaxFindings(t, content,
		`[9:13: "${{ insert }}" in "with" section takes an expression, and GitHub rejects a mapping here [syntax-check] 11:15: "${{ insert }}" in "with" section takes an expression, and GitHub rejects a mapping here [syntax-check]]`,
		[]expectedFloat{{9, 29, "3.10"}, {11, 30, "1.20"}}, `python-version: "3.10"`, `cache-version: "1.20"`)
}

func TestTrailingZeroFloatThroughAnchor(t *testing.T) {
	t.Parallel()
	content := `on: push
env:
  PYTHON: &python 3.10
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/setup-python@v6
        with:
          python-version: *python
      - uses: actions/setup-python@v6
        with:
          python-version: *python
`
	checkTrailingZeroFloats(t, content, []expectedFloat{{3, 19, "3.10"}, {3, 19, "3.10"}, {3, 19, "3.10"}}, `  PYTHON: &python "3.10"`)
}

func TestTrailingZeroFloatEnvironmentVariables(t *testing.T) {
	t.Parallel()
	content := `on: push
env:
  WORKFLOW: 1.10
jobs:
  build:
    runs-on: ubuntu-latest
    env:
      JOB: 2.20
      QUOTED: "3.30"
      PLAIN: 3.3
      ${{ insert }}:
        INSERTED: 2.40
    container:
      image: alpine:3
      env:
        CONTAINER: 4.40
    services:
      db:
        image: postgres:17
        env:
          SERVICE: 5.50
    steps:
      - run: echo ok
        env:
          STEP: 6.60
`
	checkTrailingZeroFloatsBesideSyntaxFindings(t, content,
		`[12:9: "${{ insert }}" in "env" section takes an expression, and GitHub rejects a mapping here [syntax-check]]`,
		[]expectedFloat{{3, 13, "1.10"}, {8, 12, "2.20"}, {12, 19, "2.40"}, {16, 20, "4.40"}, {21, 20, "5.50"}, {25, 17, "6.60"}},
		`  WORKFLOW: "1.10"`, `      JOB: "2.20"`, `        INSERTED: "2.40"`, `        CONTAINER: "4.40"`, `          SERVICE: "5.50"`, `          STEP: "6.60"`)
}

func TestTrailingZeroFloatMatrixValues(t *testing.T) {
	t.Parallel()
	content := `on: push
jobs:
  build:
    strategy:
      matrix:
        python: [3.9, 3.10, "3.11", &py 3.20, *py]
        nested: [[1.50]]
        os:
          - {name: linux, go: 1.20}
        include:
          - python: 3.30
            node: 22.20.0
        exclude:
          - python: 3.10
        ${{ insert }}:
          ruby: [3.40]
    runs-on: ubuntu-latest
    steps:
      - run: echo ok
`
	checkTrailingZeroFloats(t, content,
		[]expectedFloat{{7, 19, "1.50"}, {9, 31, "1.20"}, {6, 23, "3.10"}, {6, 41, "3.20"}, {6, 41, "3.20"}, {11, 21, "3.30"}, {16, 18, "3.40"}},
		`        python: [3.9, "3.10", "3.11", &py "3.20", *py]`, `        nested: [["1.50"]]`, `          - {name: linux, go: "1.20"}`, `          - python: "3.30"`, `          - python: 3.10`, `          ruby: ["3.40"]`)
}

func TestTrailingZeroFloatSkipsOtherValues(t *testing.T) {
	t.Parallel()
	content := "on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    timeout-minutes: 1.50\n    steps:\n      - run: echo 3.10\n"
	if findings := trailingZeroFloatFindings(t, content); len(findings) != 0 {
		t.Fatalf("unexpected findings: %+v", findings)
	}
}
