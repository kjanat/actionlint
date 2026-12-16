package suppression_test

import (
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
)

const reusableIgnoreSource = `on: push
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
      - id: generated
        name: Generated action
        uses: ./generated
        with:
          value: '${{ invalid }}'
      - uses: ./different
  other:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
      - uses: ./generated
permissions: {}
`

func TestReusableIgnoreAnalysisIntegration(t *testing.T) {
	t.Parallel()
	const source = `on: push
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - id: check
        run: echo '${{ invalid }}'
permissions: {}
`
	if findings := testutil.WorkflowDiagnostics(t, source, "ignores: [{rule: expression-reference, job: build, step: check}]"); len(findings) != 0 {
		t.Fatal(findings)
	}
	if findings := testutil.WorkflowDiagnostics(t, source, "ignores: [{rule: expression-reference, job: other}]"); len(findings) != 1 || findings[0].Rule != "expression-reference" {
		t.Fatal(findings)
	}
}

func TestReusableIgnoreLiteralSelectors(t *testing.T) {
	t.Parallel()
	for _, field := range []struct{ key, value, selector string }{
		{"uses", "./generated", "uses"},
		{"id", "generated", "step"},
		{"name", "Generated action", "step"},
	} {
		t.Run(field.key, func(t *testing.T) {
			t.Parallel()
			source := strings.Replace(reusableIgnoreSource, field.key+": "+field.value, field.key+": ${{ '"+field.value+"' }}", 1)
			config := "lint: {rules: {disable: [workspace-relative-uses]}}\nignores: [{rule: expression-reference, " + field.selector + ": '" + field.value + "'}]"
			if findings := testutil.WorkflowDiagnostics(t, source, config); len(findings) != 0 {
				t.Fatalf("literal selector did not suppress finding: %+v", findings)
			}
		})
	}
}

func TestReusableIgnoreDisabledRulePolicy(t *testing.T) {
	t.Parallel()
	for _, report := range []string{"suppression", "all", "violation"} {
		t.Run(report, func(t *testing.T) {
			t.Parallel()
			config := "lint: {rules: {disable: [workspace-relative-uses], correctness: {expression-reference: off}}}\nignores: [{rule: expression-reference, job: build}]\npolicy: {disallow-suppressions: {report: " + report + "}}"
			if findings := testutil.WorkflowDiagnostics(t, reusableIgnoreSource, config); len(findings) != 0 {
				t.Fatalf("disabled finding triggered suppression policy: %+v", findings)
			}
		})
	}
}

func TestReusableIgnoreDisabledCompositeRule(t *testing.T) {
	t.Parallel()
	for _, level := range []string{"off", "error"} {
		t.Run(level, func(t *testing.T) {
			t.Parallel()
			root, _ := testutil.ExecutableFixture(t, "shellcheck")
			fixturefiles.Write(t, root, ".github/actionlint.yaml", "lint: {rules: {correctness: {context-availability: "+level+"}}}\nignores: [{rule: context-availability, file: inner/action.yml, step: validate}]\npolicy: {disallow-suppressions: {report: suppression}}\n")
			fixturefiles.Write(t, root, "inner/action.yml", "name: Inner\ndescription: Inner\nruns:\n  using: composite\n  steps:\n    - id: validate\n      shell: bash\n      run: echo '${{ invalid }}'\n")
			result := testutil.Composite(t, root, "- uses: actions/checkout@v6\n- uses: ./inner", checking.Options{})
			if level == "off" {
				if len(result.Diagnostics) != 0 {
					t.Fatalf("disabled composite finding triggered policy: %+v", result.Diagnostics)
				}
			} else if len(result.Diagnostics) != 1 || result.Diagnostics[0].Rule != "forbidden-suppression" {
				t.Fatalf("enabled composite finding bypassed policy: %+v", result.Diagnostics)
			}
		})
	}
}

func TestReusableIgnoreLiteralMissingAction(t *testing.T) {
	t.Parallel()
	root, _ := testutil.ExecutableFixture(t, "shellcheck")
	fixturefiles.Write(t, root, ".github/actionlint.yaml", "ignores: [{rule: missing-local-action, uses: ./generated}]\n")
	result := testutil.Composite(t, root, "- uses: ${{ './generated' }}\n  id: generated", checking.Options{})
	if len(result.Diagnostics) != 0 {
		t.Fatalf("literal missing action was not suppressed: %+v", result.Diagnostics)
	}
}

func TestReusableIgnoreMetadataScope(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		selector string
		want     []string
	}{
		{`uses: './inner'`, []string{"context-availability"}},
		{`file: 'inner/action.yml', step: validate`, nil},
		{`file: '.github/workflows/**', step: validate`, []string{"context-availability", "unused-suppression"}},
	} {
		t.Run(tc.selector, func(t *testing.T) {
			t.Parallel()
			root, _ := testutil.ExecutableFixture(t, "shellcheck")
			fixturefiles.Write(t, root, ".github/actionlint.yaml", "tools: {shellcheck: false, ruff: false}\nignores: [{rule: context-availability, "+tc.selector+"}]")
			fixturefiles.Write(t, root, "inner/action.yml", `name: inner
description: test
runs:
  using: composite
  steps:
    - id: validate
      shell: bash
      run: echo '${{ invalid }}'
`)
			result := testutil.Composite(t, root, "- uses: actions/checkout@v6\n- uses: ./inner", checking.Options{})
			if got := diagnosticRules(result.Diagnostics); !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v: %+v", got, tc.want, result.Diagnostics)
			}
		})
	}
}
