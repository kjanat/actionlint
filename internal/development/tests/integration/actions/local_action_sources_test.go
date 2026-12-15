package actions_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
	"actionlint.kjanat.dev/v2/internal/results"
)

func TestLocalActionSourceConfig(t *testing.T) {
	t.Parallel()
	config, err := checking.ConfigurationRules().ParseConfig([]byte("local-actions: {'$/generated/': './source'}\noverrides:\n  - includes: ['special.yml']\n    local-actions: {'./generated': './other'}\n  - includes: ['reset.yml']\n    local-actions: null\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, want string }{{"ordinary.yml", "./source"}, {"special.yml", "./other"}, {"reset.yml", ""}} {
		got, err := checking.ConfigurationRules().ForFile(config, tc.path, "")
		if err != nil || got.LocalActions["./generated"] != tc.want {
			t.Fatalf("%s: %+v %v", tc.path, got, err)
		}
	}
	if config.LocalActions["./generated"] != "./source" {
		t.Fatal("override mutated shared config")
	}
	programmatic := &configuration.Config{LocalActions: configuration.LocalActionSources{"$/generated/": "$/source"}, Overrides: []configuration.Override{{Includes: []string{"special.yml"}, LocalActions: configuration.LocalActionSources{"$/generated": "$/other"}}}}
	got, err := checking.ConfigurationRules().ForFile(programmatic, "special.yml", "")
	if err != nil || got.LocalActions["./generated"] != "./other" {
		t.Fatalf("programmatic mappings: %+v %v", got, err)
	}
	for _, value := range []string{"{'./generated': '../outside'}", "{'./generated': 42}", "{'./generated': './source', '$/generated': './other'}", "{'./generated': '${{ inputs.path }}'}", "[]"} {
		if _, err := checking.ConfigurationRules().ParseConfig([]byte("local-actions: " + value)); err == nil {
			t.Fatalf("accepted %s", value)
		}
	}
	root := t.TempDir()
	fixturefiles.Write(t, root, "base.yml", "local-actions: {'./generated': './source', './second': './two'}\n")
	file := fixturefiles.Write(t, root, "config.yml", "extends: [base.yml]\nlocal-actions: {'$/generated/': './override'}\n")
	merged, err := checking.ConfigurationRules().LoadConfig(file)
	if err != nil || merged.LocalActions["./generated"] != "./override" || merged.LocalActions["./second"] != "./two" {
		t.Fatalf("extends: %+v %v", merged, err)
	}
}

func TestLocalActionSourceValidation(t *testing.T) {
	t.Parallel()
	root, _ := testutil.ExecutableFixture(t, "shellcheck")
	fixturefiles.Write(t, root, ".github/actionlint.yaml", "local-actions: {'./generated': './source'}\n")
	fixturefiles.Write(t, root, "source/action.yml", `name: source
description: source
inputs:
  token:
    description: token
    required: true
outputs:
  result:
    description: result
runs:
  using: composite
  steps:
    - uses: actions/checkout
`)
	result := testutil.Composite(t, root, "- uses: ./generated\n  id: generated\n  with:\n    unexpected: value\n- run: echo '${{ steps.generated.outputs.unknown }}'", checking.Options{})
	for _, want := range []struct{ rule, message string }{{"required-input", "token"}, {"unknown-input", "unexpected"}, {"expression-reference", "unknown"}} {
		if !slices.ContainsFunc(result.Diagnostics, func(d results.PublishedDiagnostic) bool {
			return d.Rule == want.rule && strings.Contains(d.Message, want.message)
		}) {
			t.Fatalf("missing %s/%s: %+v", want.rule, want.message, result.Diagnostics)
		}
	}
	if !slices.ContainsFunc(result.Diagnostics, func(d results.PublishedDiagnostic) bool {
		return d.Rule == "invalid-action-reference" && filepath.ToSlash(d.Path) == "source/action.yml" && d.Start.Line == 13
	}) {
		t.Fatalf("lost source diagnostic: %+v", result.Diagnostics)
	}
}

func TestLocalActionSourceFailureReportedOncePerReference(t *testing.T) {
	t.Parallel()
	for _, failure := range []string{"missing", "directory-symlink", "manifest-symlink"} {
		t.Run(failure, func(t *testing.T) {
			t.Parallel()
			root, _ := testutil.ExecutableFixture(t, "shellcheck")
			fixturefiles.Write(t, root, ".github/actionlint.yaml", "local-actions: {'./generated': './source'}\n")
			if failure != "missing" {
				outside := t.TempDir()
				manifest := fixturefiles.Write(t, outside, "action.yml", "name: Outside\n")
				target, link := outside, filepath.Join(root, "source")
				if failure == "manifest-symlink" {
					if err := os.Mkdir(link, 0o755); err != nil {
						t.Fatal(err)
					}
					target, link = manifest, filepath.Join(link, "action.yml")
				}
				if err := os.Symlink(target, link); err != nil {
					t.Skip(err)
				}
			}
			result := testutil.Composite(t, root, "- uses: ./generated\n  id: first\n- uses: ./generated\n- uses: ./generated\n  id: third", checking.Options{})
			if len(result.Diagnostics) != 3 {
				t.Fatalf("want one failure per reference: %+v", result.Diagnostics)
			}
			for _, diagnostic := range result.Diagnostics {
				wantRule := "action-metadata-read"
				if failure == "missing" {
					wantRule = "missing-local-action"
				}
				if diagnostic.Rule != wantRule || !strings.Contains(diagnostic.Message, "source mapping") {
					t.Fatalf("unexpected diagnostic: %+v", diagnostic)
				}
			}
		})
	}
}

func TestMissingLocalActionRuntimeCheckout(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, checkout string
		missing        bool
	}{
		{"private", "- uses: actions/checkout@v6\n  with:\n    repository: ${{ secrets.PRIVATE_REPOSITORY }}\n    token: ${{ secrets.PRIVATE_TOKEN }}", false},
		{"conditional", "- uses: actions/checkout@v6\n  if: github.event_name == 'push'", false},
		{"continue-on-error", "- uses: actions/checkout@v6\n  continue-on-error: true", false},
		{"known", "- uses: actions/checkout@v6", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, _ := testutil.ExecutableFixture(t, "shellcheck")
			result := testutil.Composite(t, root, tc.checkout+"\n- uses: ./private-action", checking.Options{})
			found := slices.ContainsFunc(result.Diagnostics, func(d results.PublishedDiagnostic) bool { return d.Rule == "missing-local-action" })
			if found != tc.missing {
				t.Fatalf("missing=%t, expected=%t: %+v", found, tc.missing, result.Diagnostics)
			}
		})
	}
}

func TestMissingLocalActionSourceSuppression(t *testing.T) {
	t.Parallel()
	for _, runner := range []string{"ubuntu-latest", "windows-latest"} {
		for _, ignored := range []bool{false, true} {
			root, _ := testutil.ExecutableFixture(t, "shellcheck")
			config, err := checking.ConfigurationRules().ParseConfig([]byte("local-actions: {'./generated': './absent-source'}\n"))
			if err != nil {
				t.Fatal(err)
			}
			comment := ""
			if ignored {
				comment = " # actionlint:ignore missing-local-action"
			}
			content := []byte("on: push\njobs:\n  test:\n    runs-on: " + runner + "\n    steps:\n      - uses: ./generated" + comment + "\n" + "\npermissions: {}\n")
			result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: root}, []workspace.InputFile{{Path: ".github/workflows/test.yml", Content: content, Config: config, Project: workspace.Identity(root)}})
			if err != nil {
				t.Fatal(err)
			}
			want := 1
			if ignored {
				want = 0
			}
			if len(result.Diagnostics) != want {
				t.Fatalf("%s ignored=%t: %+v", runner, ignored, result.Diagnostics)
			}
			if !ignored && (result.Diagnostics[0].Rule != "missing-local-action" || strings.Contains(result.Diagnostics[0].Message, root)) {
				t.Fatalf("%s: %+v", runner, result.Diagnostics)
			}
		}
	}
}

func TestInsertedCheckoutLocation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, with                      string
		known, literalMappingIsInserted bool
	}{
		{"literal", "{'${{ insert }}': {path: vendor}}", true, true},
		{"repeated", "{'${{ insert }}': {path: vendor}, '${{ insert }}': {clean: true}}", true, true},
		{"repeated constant objects", `{'${{ insert }}': "${{ fromJSON('{\"path\":\"vendor\"}') }}", '${{ insert }}': "${{ fromJSON('{\"clean\":true}') }}"}`, true, false},
		{"nested", "{'${{ insert }}': {'${{ insert }}': {path: vendor}}}", true, true},
		{"constant object", `{'${{ insert }}': "${{ fromJSON('{\"path\":\"vendor\"}') }}"}`, true, false},
		{"whole constant object", `${{ fromJSON('{"path":"vendor"}') }}`, true, false},
		{"literal expression", `{'${{ insert }}': {path: "${{ 'vendor' }}"}}`, true, true},
		{"unknown name", "{'${{ insert }}': {'${{ vars.NAME }}': vendor}}", false, true},
		{"known name", `{'${{ insert }}': {"${{ 'path' }}": vendor}}`, true, true},
		{"unknown object", "{'${{ insert }}': '${{ fromJSON(vars.INPUTS) }}'}", false, false},
		{"unknown path", "{'${{ insert }}': {path: '${{ vars.PATH }}'}}", false, true},
		{"unknown sibling", "{path: vendor, '${{ insert }}': '${{ fromJSON(vars.INPUTS) }}'}", false, false},
		{"foreign", "{'${{ insert }}': {path: vendor, repository: other/repo}}", false, true},
		{"foreign constant object", `{'${{ insert }}': "${{ fromJSON('{\"path\":\"vendor\",\"repository\":\"other/repo\"}') }}"}`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, _ := testutil.ExecutableFixture(t, "shellcheck")
			result := testutil.Composite(t, root, "- uses: actions/checkout@v6\n  with: "+tc.with+"\n- uses: ./vendor/missing\n- run: ./vendor/bad.sh", checking.Options{})
			rejected := slices.ContainsFunc(result.Diagnostics, func(d results.PublishedDiagnostic) bool {
				return d.Rule == "syntax-check" && strings.Contains(d.Message, `"${{ insert }}" in "with" section takes an expression`)
			})
			if rejected != tc.literalMappingIsInserted {
				t.Fatalf("inserted mapping finding=%v, want=%v: %+v", rejected, tc.literalMappingIsInserted, result.Diagnostics)
			}
			for _, rule := range []string{"missing-local-action", "executable-bit"} {
				found := slices.ContainsFunc(result.Diagnostics, func(d results.PublishedDiagnostic) bool { return d.Rule == rule })
				// The unknown local action invalidates executable state; test that rule independently.
				if rule == "executable-bit" {
					script := testutil.Composite(t, root, "- uses: actions/checkout@v6\n  with: "+tc.with+"\n- run: ./vendor/bad.sh\n  shell: bash\n  working-directory: .", checking.Options{})
					found = slices.ContainsFunc(script.Diagnostics, func(d results.PublishedDiagnostic) bool { return d.Rule == rule })
				}
				if found != tc.known {
					t.Fatalf("%s finding=%v, want=%v: %+v", rule, found, tc.known, result.Diagnostics)
				}
			}
		})
	}
}

func TestConstantEnvironmentInsertionCheckout(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, env string
		known     bool
	}{
		{"constant", `${{ fromJSON('{"VALUE":"text"}') }}`, true},
		{"nested", `{'${{ insert }}': "${{ fromJSON('{\"VALUE\":\"text\"}') }}"}`, true},
		{"unknown", `${{ fromJSON(vars.ENV) }}`, false},
		{"loader", `${{ fromJSON('{"LD_PRELOAD":"custom.so"}') }}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, _ := testutil.ExecutableFixture(t, "shellcheck")
			checkout := "- uses: actions/checkout@v6\n  env:\n    ${{ insert }}: " + tc.env + "\n"
			for _, tcRule := range []struct{ rule, step string }{
				{"missing-local-action", "- uses: ./missing"},
				{"executable-bit", "- run: ./bad.sh\n  shell: bash\n  working-directory: ."},
			} {
				result := testutil.Composite(t, root, checkout+tcRule.step, checking.Options{})
				found := slices.ContainsFunc(result.Diagnostics, func(d results.PublishedDiagnostic) bool { return d.Rule == tcRule.rule })
				if found != tc.known {
					t.Fatalf("%s finding=%v, want=%v: %+v", tcRule.rule, found, tc.known, result.Diagnostics)
				}
			}
		})
	}
}
