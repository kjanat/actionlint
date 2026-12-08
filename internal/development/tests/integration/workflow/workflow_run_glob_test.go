package workflow_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
)

func TestWorkflowRunGlobDiagnostics(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		pattern, producer, rule string
	}{
		{"Build [", "Build", "glob"},
		{"??Build", "Build", "glob"},
		{"?Build", "Pre Build", ""},
		{"+Build", "Pre Build", "workflow-run-names"},
		{"Build [z-a]", "Build", "glob"},
		{"Build [A-z]", "Build", "workflow-run-names"},
		{"Build [ab_]", "Build", "glob"},
		{"!Build [", "Build", "glob"},
		{"Build*", "Build CI", ""},
		{"Missing*", "Build CI", "workflow-run-names"},
		{"Build [a]", "Build a", ""},
		{"Build: CI", "Build: CI", ""},
		{" Build ", " Build ", ""},
		{"./Build", "./Build", ""},
		{`\[Build\]`, "[Build]", ""},
	} {
		t.Run(tc.pattern, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			producer := fixturefiles.Write(t, root, ".github/workflows/build.yml", "name: '"+tc.producer+"'\n"+testutil.GoodWorkflow)
			workflow := `on:
  workflow_run:
    workflows: ['` + tc.pattern + `']
    types: [completed]
jobs:
  test:
    runs-on: ubuntu-latest
    steps: [{run: echo ok}]
permissions: {}
`
			result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: root}, []workspace.InputFile{{Path: ".github/workflows/consumer.yml", Content: []byte(workflow), Project: workspace.Identity(root)}})
			if err != nil {
				t.Fatal(err)
			}
			want := 0
			if tc.rule != "" {
				want = 1
			}
			if len(result.Diagnostics) != want || (want == 1 && (result.Diagnostics[0].Rule != tc.rule || result.Diagnostics[0].Start.Line != 3)) {
				t.Fatalf("want %d %s findings, got %+v", want, tc.rule, result.Diagnostics)
			}
			if !slices.Contains(result.Inputs, producer) {
				t.Fatalf("repository producer lost from inputs: %v", result.Inputs)
			}
		})
	}
}

func TestWorkflowRunGlobWithoutProject(t *testing.T) {
	t.Parallel()
	for _, config := range []string{"", "lint: {rules: {correctness: {glob: off}}}"} {
		cfg, err := checking.ConfigurationRules().ParseConfig([]byte(config))
		if err != nil {
			t.Fatal(err)
		}
		source := `on: {workflow_run: {workflows: ['??Build'], types: [completed]}}
jobs: {test: {runs-on: ubuntu-latest, steps: [{run: echo ok}]}}
permissions: {}
`
		result, err := checking.Analyze(t.Context(), checking.Options{}, []workspace.InputFile{{Path: filepath.Join("outside", "workflow.yml"), Content: []byte(source), Config: cfg}})
		if err != nil {
			t.Fatal(err)
		}
		want := 1
		if strings.Contains(config, "off") {
			want = 0
		}
		if len(result.Diagnostics) != want || (want == 1 && result.Diagnostics[0].Rule != "glob") {
			t.Fatalf("project-free glob validation: %+v", result.Diagnostics)
		}
	}
}
