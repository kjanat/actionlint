package results_test

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/calls/callreferences"
	"actionlint.kjanat.dev/v2/internal/model/outputformat"
	"actionlint.kjanat.dev/v2/internal/results/outline"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/checking/scriptanalysis/registry"
	"actionlint.kjanat.dev/v2/internal/cli/exitcode"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/configuration/ruleconfig"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
	"actionlint.kjanat.dev/v2/internal/integrations/buildinfo"
	"actionlint.kjanat.dev/v2/internal/output"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

func TestAnalysisWorkflowOutlines(t *testing.T) {
	t.Parallel()
	const source = `name: Build
on: [push, workflow_dispatch]
jobs:
  ZBuild:
    name: "${{ github.ref }}"
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
      - id: script
        run: echo hi
  ADeploy:
    needs: ZBuild
    uses: ./.github/workflows/deploy.yml
`
	analysis, err := checking.Analyze(t.Context(), checking.Options{}, []workspace.InputFile{
		{Path: "clean.yml", Content: []byte(source)},
		{Path: "partial.yml", Content: []byte(strings.Replace(source, "run: echo hi", "unexpected: value", 1))},
		{Path: "broken.yml", Content: []byte("jobs: [")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(analysis.Documents) != 3 {
		t.Fatalf("lost input inventory: %+v", analysis.Documents)
	}
	clean := requireWorkflowOutline(t, analysis.Documents[0])
	partial := requireWorkflowOutline(t, analysis.Documents[1])
	broken := requireWorkflowOutline(t, analysis.Documents[2])
	if clean.DocumentPath() != "clean.yml" || clean.Name != "Build" || clean.ParseStatus != "complete" || !reflect.DeepEqual(clean.Triggers, []string{"push", "workflow_dispatch"}) {
		t.Fatalf("wrong workflow: %+v", clean)
	}
	if len(clean.Jobs) != 2 || clean.Jobs[0].ID != "ZBuild" || clean.Jobs[1].ID != "ADeploy" {
		t.Fatalf("job casing/source order lost: %+v", clean.Jobs)
	}
	build, deploy := clean.Jobs[0], clean.Jobs[1]
	if build.Name != "${{ github.ref }}" || build.Start == nil || *build.Start != (sourcetext.Position{Line: 4, Column: 3}) {
		t.Fatalf("declared expression/location lost: %+v", build)
	}
	if len(build.Steps) != 2 || build.Steps[0].Kind != "uses" || build.Steps[0].Uses != "actions/checkout@v7" || build.Steps[1].Kind != "run" || build.Steps[1].ID != "script" {
		t.Fatalf("wrong steps: %+v", build.Steps)
	}
	if build.Steps[0].Start == nil || *build.Steps[0].Start != (sourcetext.Position{Line: 8, Column: 9}) {
		t.Fatalf("step location lost: %+v", build.Steps[0])
	}
	if !reflect.DeepEqual(deploy.Needs, []string{"ZBuild"}) || deploy.Uses != "./.github/workflows/deploy.yml" || deploy.Steps == nil || len(deploy.Steps) != 0 {
		t.Fatalf("reusable call lost: %+v", deploy)
	}
	if !reflect.DeepEqual(deploy.Reference(), callreferences.SelfRepositoryReference{Path: ".github/workflows/deploy.yml"}) {
		t.Fatalf("local workflow call is not a self-repository reference: %#v", deploy.Reference())
	}
	if partial.DocumentPath() != "partial.yml" || partial.ParseStatus != "partial" || len(partial.Jobs) != 2 || partial.Jobs[0].Steps[1].Kind != "unknown" {
		t.Fatalf("partial tree lost: %+v", partial)
	}
	if broken.DocumentPath() != "broken.yml" || broken.ParseStatus != "failed" || broken.Jobs == nil || len(broken.Jobs) != 0 {
		t.Fatalf("failed parse missing: %+v", broken)
	}
	renderer, err := output.New(outputformat.JSON, "", false, buildinfo.Version, nil)
	if err != nil {
		t.Fatal(err)
	}
	var rendered bytes.Buffer
	presentation := output.FromAnalysis(*analysis)
	presentation.CheckResult = exitcode.AnalysisResult(*analysis, false)
	if err := renderer.Render(&rendered, presentation); err != nil {
		t.Fatal(err)
	}
	var report report.CheckResult
	if err := json.Unmarshal(rendered.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(report.Documents, analysis.Documents.WithDiagnosticCounts(results.Diagnostics(analysis.Diagnostics))) {
		t.Fatalf("JSON lost outlines: %s", &rendered)
	}
	if strings.Contains(rendered.String(), "echo hi") {
		t.Fatal("outline unexpectedly includes script bodies")
	}
}

func TestAnalysisActionDocuments(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	const manifest = `name: Local
description: Local test action
inputs:
  Token:
    description: A token
    required: true
    default: ''
runs:
  using: composite
  steps:
    - id: child
      uses: actions/checkout@v7
`
	for name, content := range map[string]string{"action.yml": manifest, "broken/action.yml": "runs: ["} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const source = `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: $/
      - uses: $/
      - uses: $/broken
      - uses: $/missing
permissions: {}
`
	analysis, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: dir}, []workspace.InputFile{{Path: "ci.yml", Content: []byte(source), Project: workspace.Identity(dir)}})
	if err != nil {
		t.Fatal(err)
	}
	if len(analysis.Documents) != 3 {
		t.Fatalf("wanted workflow and two read manifests: %+v", analysis.Documents)
	}
	action, ok := analysis.Documents[1].(outline.Action)
	if !ok || action.DocumentPath() != "action.yml" || action.ParseStatus != "complete" {
		t.Fatalf("wrong action document: %+v", analysis.Documents[1])
	}
	broken, ok := analysis.Documents[2].(outline.Action)
	if !ok || broken.ParseStatus != "failed" {
		t.Fatalf("missing failed parse document: %+v", analysis.Documents[2])
	}
	data, err := json.Marshal(exitcode.AnalysisResult(*analysis, false))
	if err != nil {
		t.Fatal(err)
	}
	var result report.CheckResult
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result.Documents, analysis.Documents.WithDiagnosticCounts(results.Diagnostics(analysis.Diagnostics))) {
		t.Fatalf("document roundtrip lost data: %s", data)
	}
}

func TestAnalysisActionOutlineValidationDiagnostics(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, manifest string
		messages       []string
	}{
		{"missing identity", "runs: {using: composite, steps: []}", []string{"name is required", "description is required"}},
		{"conflicting runtime", `name: Test
description: Test
runs: {using: node24, main: main.mjs, image: docker://alpine:3}`, []string{`"image" is not allowed in "runs" section`}},
		{"conflicting step", `name: Test
description: Test
runs: {using: composite, steps: [{run: echo hi, uses: actions/checkout@v7, shell: bash}]}`, []string{`cannot have both "run" and "uses" keys`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "action.yml"), []byte(tc.manifest), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.name == "conflicting runtime" {
				if err := os.WriteFile(filepath.Join(dir, "main.mjs"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			const source = `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: $/
permissions: {}
`
			analysis, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: dir}, []workspace.InputFile{{Path: "ci.yml", Content: []byte(source), Project: workspace.Identity(dir)}})
			if err != nil {
				t.Fatal(err)
			}
			if len(analysis.Documents) != 2 {
				t.Fatalf("missing action inventory: %+v", analysis.Documents)
			}
			action, ok := analysis.Documents[1].(outline.Action)
			if !ok || action.ParseStatus != "complete" {
				t.Fatalf("analysis validation changed decoding status: %+v", analysis.Documents[1])
			}
			for _, message := range tc.messages {
				found := false
				for _, diagnostic := range analysis.Diagnostics {
					if strings.Contains(diagnostic.Message, message) {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("missing validation diagnostic containing %q: %+v", message, analysis.Diagnostics)
				}
			}
		})
	}
}

func requireWorkflowOutline(t *testing.T, document outline.Outline) outline.WorkflowOutline {
	t.Helper()
	workflow, ok := document.(outline.WorkflowOutline)
	if !ok {
		t.Fatalf("expected workflow, got %T", document)
	}
	return workflow
}

func TestCalledActionConfigurationValidatedForEveryRuntime(t *testing.T) {
	t.Parallel()
	const caller = "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: ./local\npermissions: {}\n"
	for _, tc := range []struct{ name, runs string }{
		{"javascript", "using: node24\n  main: index.js\n"},
		{"docker", "using: docker\n  image: docker://alpine:3\n"},
		{"composite", "using: composite\n  steps:\n    - run: echo ok\n      shell: bash\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			fixturefiles.Write(t, root, "local/index.js", "console.log('ok');\n")
			fixturefiles.Write(t, root, "local/action.yml", "name: local\ndescription: test\nruns:\n  "+tc.runs)
			setting, err := ruleconfig.NewSetting("bogus", nil)
			if err != nil {
				t.Fatal(err)
			}
			lint := &configuration.LintConfig{Rules: configuration.LintRulesConfig{Correctness: ruleconfig.NewGroup("", "", map[string]ruleconfig.Setting{"inline-suppression": setting})}}
			config := &configuration.Config{Overrides: []configuration.Override{{Includes: []string{"local/action.yml"}, Lint: lint}}}
			analysis, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: root}, []workspace.InputFile{{Path: "ci.yml", Content: []byte(caller), Project: workspace.Identity(root), Config: config}})
			if err == nil || !strings.Contains(err.Error(), "rule level") {
				t.Fatalf("invalid action configuration was accepted: %v", err)
			}
			if analysis == nil || len(analysis.Documents) != 2 {
				t.Fatalf("configuration failure discarded parsed documents: %+v", analysis)
			}
		})
	}
}

func TestAnalysisFailureKeepsOutline(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	fixturefiles.Write(t, root, "local/index.js", "console.log('ok');\n")
	fixturefiles.Write(t, root, "local/action.yml", `name: local
description: test
runs:
  using: node24
  main: index.js
`)
	const workflow = `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: ./local
permissions: {}
`
	bogus := func(include string) *configuration.Config {
		setting, err := ruleconfig.NewSetting("bogus", nil)
		if err != nil {
			t.Fatal(err)
		}
		lint := &configuration.LintConfig{Rules: configuration.LintRulesConfig{Correctness: ruleconfig.NewGroup("", "", map[string]ruleconfig.Setting{"inline-suppression": setting})}}
		return &configuration.Config{Overrides: []configuration.Override{{Includes: []string{include}, Lint: lint}}}
	}
	action := filepath.FromSlash("local/action.yml") + ":complete"
	for _, tc := range []struct {
		name    string
		config  *configuration.Config
		ruff    string
		sources map[string]string
		wantErr string
		want    []string
	}{
		{"workflow config", bogus("**"), "", map[string]string{"ci.yml": workflow}, "rule level", []string{"ci.yml:complete"}},
		{"workflow config with partial parse", bogus("**"), "", map[string]string{"ci.yml": strings.Replace(workflow, "    steps:", "    unknown: x\n    steps:", 1)}, "rule level", []string{"ci.yml:partial"}},
		{"workflow config with failed parse", bogus("**"), "", map[string]string{"ci.yml": "on: [\n"}, "rule level", []string{"ci.yml:failed"}},
		{"ruff", nil, filepath.Join(root, "missing-ruff"), map[string]string{"ci.yml": workflow}, "could not initialize ruff", []string{"ci.yml:complete"}},
		{"metadata config", bogus("local/action.yml"), "", map[string]string{"ci.yml": workflow}, "rule level", []string{"ci.yml:complete", action}},
		{"one of several sources", bogus("bad.yml"), "", map[string]string{"bad.yml": workflow, "ok.yml": workflow}, "rule level", []string{"bad.yml:complete", "ok.yml:complete", action}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var sources []workspace.InputFile
			for _, path := range slices.Sorted(maps.Keys(tc.sources)) {
				sources = append(sources, workspace.InputFile{Path: path, Content: []byte(tc.sources[path]), Project: workspace.Identity(root), Config: tc.config})
			}
			analysis, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: root, Tools: registry.Registrations(registry.ToolSelections{"ruff": {Command: tc.ruff}})}, sources)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("fixture must fail with %q: %v", tc.wantErr, err)
			}
			if analysis == nil {
				t.Fatalf("analysis failure discarded result: %v", err)
			}
			got := make([]string, 0, len(analysis.Documents))
			for _, document := range analysis.Documents {
				switch document := document.(type) {
				case outline.WorkflowOutline:
					got = append(got, document.DocumentPath()+":"+document.ParseStatus)
				case outline.Action:
					got = append(got, document.DocumentPath()+":"+document.ParseStatus)
				default:
					t.Fatalf("unexpected document %T", document)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("analysis failure changed documents: got %v, want %v (%v)", got, tc.want, err)
			}
		})
	}
}
