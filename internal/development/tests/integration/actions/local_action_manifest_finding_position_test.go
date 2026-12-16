package actions_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
	"actionlint.kjanat.dev/v2/internal/results"
)

const configurationWithoutToolsAndWorkspaceRelativeUses = "tools: {shellcheck: false, ruff: false}\nlint: {rules: {disable: [workspace-relative-uses]}}\n"

func workflowCallingLocalAction(uses string) string {
	return "on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v6\n      - uses: " + uses + "\n"
}

func diagnosticPositionsRulesAndCodes(diagnostics []results.PublishedDiagnostic) []string {
	reported := make([]string, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		reported = append(reported, fmt.Sprintf("%s:%d:%d %s/%s", filepath.ToSlash(diagnostic.Path), diagnostic.Start.Line, diagnostic.Start.Column, diagnostic.Rule, diagnostic.Code))
	}
	return reported
}

func TestLocalActionManifestDefectIsReportedInTheManifest(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, manifest, want string
	}{
		{"deprecated runtime", "name: inner\ndescription: test\nruns:\n  using: node16\n  main: index.js\n", "inner/action.yml:4:10 action-runtime/runtime-deprecated"},
		{"unknown runtime", "name: inner\ndescription: test\nruns:\n  using: node14\n  main: index.js\n", "inner/action.yml:4:10 action-runtime/runtime-unsupported"},
		{"unknown branding icon", "name: inner\ndescription: test\nbranding:\n  icon: not-an-icon\nruns:\n  using: composite\n  steps: []\n", "inner/action.yml:4:9 action-branding/invalid-branding-icon"},
		{"forbidden runs key", "name: inner\ndescription: test\nruns:\n  using: composite\n  steps: []\n  env:\n    NAME: value\n", "inner/action.yml:6:3 syntax-check/unexpected-field"},
		{"unparsable manifest", "name: inner\ndescription: test\nruns:\n  using: [composite\n", "inner/action.yml:4:10 syntax-check/yaml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, _ := testutil.ExecutableFixture(t, "shellcheck")
			fixturefiles.Write(t, root, ".github/actionlint.yaml", configurationWithoutToolsAndWorkspaceRelativeUses)
			manifest := fixturefiles.Write(t, root, "inner/action.yml", tc.manifest)
			fixturefiles.Write(t, root, "inner/index.js", "")
			workflow := fixturefiles.Write(t, root, ".github/workflows/ci.yml", workflowCallingLocalAction("./inner"))

			called, err := checking.Check(t.Context(), checking.Options{WorkingDir: root}, checkrequest.Request{Kind: checkrequest.Files, Paths: []string{workflow}})
			if err != nil {
				t.Fatal(err)
			}
			if got := diagnosticPositionsRulesAndCodes(called.Diagnostics); !slices.Equal(got, []string{tc.want}) {
				t.Fatalf("workflow check: got %q, want %q", got, tc.want)
			}

			standalone, err := checking.Check(t.Context(), checking.Options{WorkingDir: root}, checkrequest.Request{Kind: checkrequest.Files, Paths: []string{manifest}})
			if err != nil {
				t.Fatal(err)
			}
			if len(standalone.Diagnostics) != 1 {
				t.Fatalf("standalone check: got %q, want one finding", diagnosticPositionsRulesAndCodes(standalone.Diagnostics))
			}
			if got, want := standalone.Diagnostics[0], called.Diagnostics[0]; filepath.ToSlash(got.Path) != filepath.ToSlash(want.Path) || got.Start != want.Start || got.Rule != want.Rule {
				t.Fatalf("standalone check reports %s:%d:%d [%s], workflow check reports %s:%d:%d [%s]", got.Path, got.Start.Line, got.Start.Column, got.Rule, want.Path, want.Start.Line, want.Start.Column, want.Rule)
			}
		})
	}
}

func TestLocalActionManifestDefectIsReportedOnceForTwoCallingWorkflows(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, manifest, want string
	}{
		{"deprecated runtime", "name: inner\ndescription: test\nruns:\n  using: node16\n  main: index.js\n", "inner/action.yml:4:10 action-runtime/runtime-deprecated"},
		{"unparsable manifest", "name: inner\ndescription: test\nruns:\n  using: [composite\n", "inner/action.yml:4:10 syntax-check/yaml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, _ := testutil.ExecutableFixture(t, "shellcheck")
			fixturefiles.Write(t, root, ".github/actionlint.yaml", configurationWithoutToolsAndWorkspaceRelativeUses)
			fixturefiles.Write(t, root, "inner/action.yml", tc.manifest)
			fixturefiles.Write(t, root, "inner/index.js", "")
			first := fixturefiles.Write(t, root, ".github/workflows/first.yml", workflowCallingLocalAction("./inner"))
			second := fixturefiles.Write(t, root, ".github/workflows/second.yml", workflowCallingLocalAction("./inner"))
			result, err := checking.Check(t.Context(), checking.Options{WorkingDir: root}, checkrequest.Request{Kind: checkrequest.Files, Paths: []string{first, second}})
			if err != nil {
				t.Fatal(err)
			}
			if got := diagnosticPositionsRulesAndCodes(result.Diagnostics); !slices.Equal(got, []string{tc.want}) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestReusableWorkflowWithYAMLErrorIsReportedAtTheCallingJob(t *testing.T) {
	t.Parallel()
	root, _ := testutil.ExecutableFixture(t, "shellcheck")
	fixturefiles.Write(t, root, ".github/actionlint.yaml", configurationWithoutToolsAndWorkspaceRelativeUses)
	fixturefiles.Write(t, root, ".github/workflows/called.yml", "on:\n  workflow_call: [\n")
	caller := fixturefiles.Write(t, root, ".github/workflows/caller.yml", "on: push\npermissions: {}\njobs:\n  call:\n    uses: ./.github/workflows/called.yml\n")
	result, err := checking.Check(t.Context(), checking.Options{WorkingDir: root}, checkrequest.Request{Kind: checkrequest.Files, Paths: []string{caller}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Diagnostics) != 1 {
		t.Fatalf("got %q, want one finding", diagnosticPositionsRulesAndCodes(result.Diagnostics))
	}
	finding := result.Diagnostics[0]
	if filepath.ToSlash(finding.Path) != ".github/workflows/caller.yml" || finding.Start.Line != 5 || finding.Start.Column != 11 || !strings.Contains(finding.Message, "error while parsing reusable workflow") {
		t.Fatalf("got %s:%d:%d %q", finding.Path, finding.Start.Line, finding.Start.Column, finding.Message)
	}
}

func TestUnparsableLocalActionManifestFindingIsSuppressedFromTheCallSite(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, configuredIgnores, callSiteDirective string
	}{
		{"inline directive at the calling step", "", " # actionlint:ignore syntax-check -- covered elsewhere"},
		{"configured ignore of the calling workflow file", "ignores: [{rule: syntax-check, file: '.github/workflows/ci.yml'}]\n", ""},
		{"configured ignore of the calling job", "ignores: [{rule: syntax-check, job: test}]\n", ""},
		{"configured ignore of the manifest file", "ignores: [{rule: syntax-check, file: inner/action.yml}]\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, _ := testutil.ExecutableFixture(t, "shellcheck")
			fixturefiles.Write(t, root, ".github/actionlint.yaml", configurationWithoutToolsAndWorkspaceRelativeUses+tc.configuredIgnores)
			fixturefiles.Write(t, root, "inner/action.yml", "name: inner\ndescription: test\nruns:\n  using: [composite\n")
			workflow := fixturefiles.Write(t, root, ".github/workflows/ci.yml", workflowCallingLocalAction("./inner"+tc.callSiteDirective))
			result, err := checking.Check(t.Context(), checking.Options{WorkingDir: root}, checkrequest.Request{Kind: checkrequest.Files, Paths: []string{workflow}})
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Diagnostics) != 0 {
				t.Fatalf("got %q, want no findings", diagnosticPositionsRulesAndCodes(result.Diagnostics))
			}
		})
	}
}

func TestLocalActionManifestFindingStaysWhileAnotherCallingSiteKeepsIt(t *testing.T) {
	t.Parallel()
	const directive = " # actionlint:ignore %s -- covered elsewhere"
	for _, tc := range []struct {
		name, manifest, rule, want string
	}{
		{"deprecated runtime", "name: inner\ndescription: test\nruns:\n  using: node16\n  main: index.js\n", "action-runtime", "inner/action.yml:4:10 action-runtime/runtime-deprecated"},
		{"missing file", "name: inner\ndescription: test\nruns:\n  using: node24\n  main: missing.js\n", "missing-file", "inner/action.yml:5:9 missing-file/missing-file"},
		{"unparsable manifest", "name: inner\ndescription: test\nruns:\n  using: [composite\n", "syntax-check", "inner/action.yml:4:10 syntax-check/yaml"},
	} {
		for _, suppressing := range []string{"first", "second"} {
			t.Run(tc.name+"/"+suppressing+" caller suppresses", func(t *testing.T) {
				t.Parallel()
				for attempt := range 10 {
					root, _ := testutil.ExecutableFixture(t, "shellcheck")
					fixturefiles.Write(t, root, ".github/actionlint.yaml", configurationWithoutToolsAndWorkspaceRelativeUses)
					fixturefiles.Write(t, root, "inner/action.yml", tc.manifest)
					fixturefiles.Write(t, root, "inner/index.js", "")
					var paths []string
					for _, caller := range []string{"first", "second"} {
						uses := "./inner"
						if caller == suppressing {
							uses += fmt.Sprintf(directive, tc.rule)
						}
						paths = append(paths, fixturefiles.Write(t, root, ".github/workflows/"+caller+".yml", workflowCallingLocalAction(uses)))
					}
					result, err := checking.Check(t.Context(), checking.Options{WorkingDir: root}, checkrequest.Request{Kind: checkrequest.Files, Paths: paths})
					if err != nil {
						t.Fatal(err)
					}
					if got := diagnosticPositionsRulesAndCodes(result.Diagnostics); !slices.Equal(got, []string{tc.want}) {
						t.Fatalf("attempt %d: got %q, want %q", attempt, got, tc.want)
					}
				}
			})
		}
	}
}

func TestLocalActionManifestCheckedAsAnInputKeepsItsFindingWhenACallingSiteSuppressesIt(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, manifest, rule, want string
	}{
		{"deprecated runtime", "name: inner\ndescription: test\nruns:\n  using: node16\n  main: index.js\n", "action-runtime", "inner/action.yml:4:10 action-runtime/runtime-deprecated"},
		{"missing file", "name: inner\ndescription: test\nruns:\n  using: node24\n  main: missing.js\n", "missing-file", "inner/action.yml:5:9 missing-file/missing-file"},
		{"unparsable manifest", "name: inner\ndescription: test\nruns:\n  using: [composite\n", "syntax-check", "inner/action.yml:4:10 syntax-check/yaml"},
	} {
		for _, manifestFirst := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/manifest first=%t", tc.name, manifestFirst), func(t *testing.T) {
				t.Parallel()
				root, _ := testutil.ExecutableFixture(t, "shellcheck")
				fixturefiles.Write(t, root, ".github/actionlint.yaml", configurationWithoutToolsAndWorkspaceRelativeUses)
				manifest := fixturefiles.Write(t, root, "inner/action.yml", tc.manifest)
				fixturefiles.Write(t, root, "inner/index.js", "")
				workflow := fixturefiles.Write(t, root, ".github/workflows/ci.yml", workflowCallingLocalAction("./inner # actionlint:ignore "+tc.rule+" -- covered elsewhere"))
				paths := []string{workflow, manifest}
				if manifestFirst {
					paths = []string{manifest, workflow}
				}
				result, err := checking.Check(t.Context(), checking.Options{WorkingDir: root}, checkrequest.Request{Kind: checkrequest.Files, Paths: paths})
				if err != nil {
					t.Fatal(err)
				}
				if got := diagnosticPositionsRulesAndCodes(result.Diagnostics); !slices.Equal(got, []string{tc.want}) {
					t.Fatalf("got %q, want %q", got, tc.want)
				}
			})
		}
	}
}
