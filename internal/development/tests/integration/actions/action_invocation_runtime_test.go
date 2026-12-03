package actions_test

import (
	"fmt"
	"maps"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/model/repository"
)

const (
	runtimeFixtureCommit    = "1111111111111111111111111111111111111111"
	runtimeFixtureReference = "example/runtime@" + runtimeFixtureCommit
)

func runtimeManifestProvider(t *testing.T, body string) pinnedMetadataFixture {
	t.Helper()
	ref, err := actions.ParseReference("github.com", runtimeFixtureReference)
	if err != nil {
		t.Fatal(err)
	}
	id, err := actions.NewIdentity(ref.Host(), ref.Repository(), repository.ID{}, runtimeFixtureCommit, "")
	if err != nil {
		t.Fatal(err)
	}
	selection, err := actions.NewReferenceSelection(ref, id, runtimeFixtureCommit, actions.ObjectRoute(), "test")
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := actions.NewManifest(selection, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return pinnedMetadataFixture{manifest}
}

func TestActionInvocationInputDiagnostics(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, inputs, runs, with, rule string
		count                          int
	}{
		{"empty manifest arguments", "", "{using: docker, image: 'docker://alpine', args: [], entrypoint: /bin/sh}", "{args: test, entryPoint: /bin/date}", "container-action-override-precedence", 2},
		{"absent arguments and entrypoint", "", "{using: docker, image: 'docker://alpine'}", "{args: test, entrypoint: /bin/date}", "container-action-override-precedence", 0},
		{"manifest expression reads caller", "", "{using: docker, image: 'docker://alpine', args: ['${{ inputs.args }}']}", "{args: test}", "container-action-override-precedence", 1},
		{"declared ordinary input", "inputs: {args: {description: arguments}}\n", "{using: docker, image: 'docker://alpine', args: []}", "{args: test}", "container-action-override-precedence", 0},
		{"unknown caller mapping", "", "{using: docker, image: 'docker://alpine', args: []}", "${{ fromJSON(vars.INPUTS) }}", "container-action-override-precedence", 0},
		{"node zero inputs", "", "{using: node24, main: index.js}", "{entrypoint: anything}", "unknown-input", 1},
		{"node unrelated input", "inputs: {token: {description: token}}\n", "{using: node24, main: index.js}", "{entrypoint: anything}", "unknown-input", 1},
		{"node declared input", "inputs: {entrypoint: {description: executable}}\n", "{using: node24, main: index.js}", "{entrypoint: anything}", "unknown-input", 0},
	} {
		for _, local := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/local=%t", tc.name, local), func(t *testing.T) {
				t.Parallel()
				root, _ := testutil.ExecutableFixture(t, "shellcheck", "ruff")
				manifest := "name: fixture\ndescription: fixture\n" + tc.inputs + "runs: " + tc.runs + "\n"
				spec := runtimeFixtureReference
				if local {
					spec = "./fixture"
					fixturefiles.Write(t, root, "fixture/action.yml", manifest)
				}
				result := testutil.Composite(t, root, "- uses: "+spec+"\n  with: "+tc.with, checking.Options{RemoteActions: runtimeManifestProvider(t, manifest)})
				count := 0
				for _, d := range result.Diagnostics {
					if d.Rule == tc.rule {
						count++
						if d.Rule == "container-action-override-precedence" && string(d.Severity) != "info" {
							t.Errorf("severity %s", d.Severity)
						}
					}
				}
				if count != tc.count {
					t.Fatalf("want %d %s findings, got %+v", tc.count, tc.rule, result.Diagnostics)
				}
			})
		}
	}
}

func TestLocalActionPreHookInvocation(t *testing.T) {
	t.Parallel()
	root, _ := testutil.ExecutableFixture(t, "shellcheck", "ruff")
	for name, runs := range map[string]string{
		"node":            "{using: node24, main: index.js, pre: start.js, pre-if: 'false'}",
		"docker":          "{using: docker, image: 'docker://alpine', pre-entrypoint: start.sh}",
		"post":            "{using: node24, main: index.js, post: cleanup.js}",
		"outer":           "{using: composite, steps: [{uses: '$/inner'}]}",
		"inner":           "{using: composite, steps: [{uses: '" + runtimeFixtureReference + "'}]}",
		"workspace-child": "{using: composite, steps: [{uses: './node'}]}",
		"unknown":         "{using: composite, steps: [{uses: 'unknown/action@v1'}]}",
	} {
		fixturefiles.Write(t, root, name+"/action.yml", "name: fixture\ndescription: fixture\nruns: "+runs+"\n")
	}
	steps := []string{"./node", "./docker", "./post", "./outer", "./workspace-child", "./unknown", "$/node", runtimeFixtureReference}
	result := testutil.Composite(t, root, "- uses: "+strings.Join(steps, "\n- uses: "), checking.Options{RemoteActions: runtimeManifestProvider(t, "name: remote\ndescription: remote\nruns: {using: node24, main: index.js, pre: start.js}\n")})
	got := map[string]int{}
	for _, d := range result.Diagnostics {
		if d.Rule == "local-action-pre-hook" {
			if d.Severity != "warning" {
				t.Errorf("severity %s", d.Severity)
			}
			file := "workflow"
			if strings.HasSuffix(filepath.ToSlash(d.Path), "workspace-child/action.yml") {
				file = "workspace-child"
			}
			got[file+" "+d.Message]++
		}
	}
	want := map[string]int{}
	for _, spec := range []string{"./node", "./docker", "./outer"} {
		want[fmt.Sprintf("workflow the runner skips the pre-hook of local action %q", spec)] = 1
	}
	want["workspace-child the runner skips the pre-hook of local action \"./node\""] = 1
	if !maps.Equal(got, want) {
		t.Fatalf("got %v, want %v; diagnostics: %+v", got, want, result.Diagnostics)
	}
}

func TestLocalActionPreHookSourceAndSuppressions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, level, workflowComment, compositeComment, config string
		wantWorkflow, wantComposite                            int
	}{
		{"enabled", "warn", "", "", "", 1, 1},
		{"ignore workflow call", "warn", " # ignore[local-action-pre-hook]", "", "", 0, 1},
		{"ignore composite call", "warn", "", " # ignore[local-action-pre-hook]", "", 1, 0},
		{"ignore composite step by ID", "warn", "", "", "ignores: [{rule: local-action-pre-hook, file: wrapper/action.yml, job: test, step: init}]\n", 1, 0},
		{"disabled", "off", "", "", "", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, _ := testutil.ExecutableFixture(t, "shellcheck", "ruff")
			fixturefiles.Write(t, root, ".github/actionlint.yaml", "tools: {shellcheck: false, ruff: false}\nlint: {rules: {preset: none, correctness: {local-action-pre-hook: "+tc.level+"}}}\n"+tc.config)
			fixturefiles.Write(t, root, "native/action.yml", "name: native\ndescription: native\nruns: {using: node24, main: index.js, pre: start.js}\n")
			fixturefiles.Write(t, root, "wrapper/action.yml", "name: wrapper\ndescription: wrapper\nruns:\n  using: composite\n  steps:\n    - uses: ./native"+tc.compositeComment+"\n      id: init\n")
			result := testutil.Composite(t, root, "- uses: ./native"+tc.workflowComment+"\n- uses: ./wrapper", checking.Options{})
			var workflow, composite int
			for _, d := range result.Diagnostics {
				if d.Rule != "local-action-pre-hook" {
					continue
				}
				path := filepath.ToSlash(d.Path)
				switch {
				case strings.HasSuffix(path, ".github/workflows/composite.yml") && d.Start.Line == 10 && d.Start.Column == 15:
					workflow++
				case strings.HasSuffix(path, "wrapper/action.yml") && d.Start.Line == 6 && d.Start.Column == 13:
					composite++
				default:
					t.Errorf("unexpected call site %s:%d:%d", d.Path, d.Start.Line, d.Start.Column)
				}
			}
			if workflow != tc.wantWorkflow || composite != tc.wantComposite {
				t.Fatalf("got workflow=%d composite=%d, want workflow=%d composite=%d: %+v", workflow, composite, tc.wantWorkflow, tc.wantComposite, result.Diagnostics)
			}
		})
	}
}

func TestDeprecatedRequiredActionInput(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, declaration, with, want string }{
		{"supplied", "required: true", "  with: {old: value}", "deprecated-input"},
		{"omitted", "required: true", "", "required-input"},
		{"uses default", "required: true, default: fallback", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			meta := "name: fixture\ndescription: fixture\ninputs: {old: {description: old, " + tc.declaration + ", deprecationMessage: use replacement}}\nruns: {using: node24, main: index.js}\n"
			root, _ := testutil.ExecutableFixture(t, "shellcheck", "ruff")
			result := testutil.Composite(t, root, "- uses: "+runtimeFixtureReference+"\n"+tc.with, checking.Options{RemoteActions: runtimeManifestProvider(t, meta)})
			var got []string
			for _, d := range result.Diagnostics {
				if d.Rule == "required-input" || d.Rule == "deprecated-input" {
					got = append(got, d.Rule)
					if d.Rule == "deprecated-input" && !strings.HasSuffix(d.Message, ": use replacement") {
						t.Errorf("deprecation message: %s", d.Message)
					}
				}
			}
			if strings.Join(got, ",") != tc.want {
				t.Fatalf("got %v, want %q; diagnostics: %+v", got, tc.want, result.Diagnostics)
			}
		})
	}
}

func TestActionInvocationAdvisorySelection(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, level, comment string
		want                 int
	}{
		{"selected", "on", "", 1},
		{"disabled", "off", "", 0},
		{"suppressed", "on", " # ignore[container-action-override-precedence]", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: " + runtimeFixtureReference + "\n        with:\n          args: override" + tc.comment + "\n"
			cfg := "lint: {rules: {preset: none, correctness: {container-action-override-precedence: " + tc.level + "}}}"
			findings := testutil.WorkflowDiagnosticsWithOptions(t, source, cfg, checking.Options{RemoteActions: runtimeManifestProvider(t, "name: fixture\ndescription: fixture\nruns: {using: docker, image: 'docker://alpine', args: []}\n")})
			count := 0
			for _, d := range findings {
				if d.Rule == "container-action-override-precedence" {
					count++
					if d.Start.Line != 8 || d.Start.Column != 11 {
						t.Errorf("caller key position: %+v", d.Start)
					}
				}
			}
			if count != tc.want {
				t.Fatalf("got %d, want %d; diagnostics: %+v", count, tc.want, findings)
			}
		})
	}
}
