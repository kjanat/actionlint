package suppression_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/checking/scriptanalysis/registry"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/integrations/hostprocess"
)

func TestSourcedShellcheckDeclarationSuppression(t *testing.T) {
	t.Parallel()
	command := testutil.RequireTool(t, "shellcheck")
	for _, composite := range []bool{false, true} {
		for _, tc := range []struct {
			name, declaration, config, directive string
			keep                                 bool
		}{
			{"inline", "run: . ./scripts/check.sh # actionlint:ignore shellcheck -- reviewed", "", "", false},
			{"block", "run: | # actionlint:ignore shellcheck -- reviewed\n  . ./scripts/check.sh", "", "", false},
			{"next-line", "# actionlint:ignore-next-line shellcheck -- reviewed\nrun: . ./scripts/check.sh", "", "", false},
			{"split-header", `run: !!str
  | # actionlint:ignore shellcheck -- reviewed
  . ./scripts/check.sh`, "", "", false},
			{"split-key", `run: # actionlint:ignore shellcheck -- reviewed
  !!str
  |
  . ./scripts/check.sh`, "", "", false},
			{"split-anchor", `run:
  !!str
  &script # actionlint:ignore shellcheck -- reviewed
  |
  . ./scripts/check.sh
name: *script`, "", "", false},
			{"optional-reason", "run: . ./scripts/check.sh # actionlint:ignore shellcheck", "", "", false},
			{"empty-reason", "run: . ./scripts/check.sh # actionlint:ignore shellcheck --", "", "inline-suppression", true},
			{"forbidden", "run: . ./scripts/check.sh # actionlint:ignore shellcheck -- reviewed", "policy: {disallow-suppressions: true}\n", "forbidden-suppression", true},
			{"report-suppression", "run: . ./scripts/check.sh # actionlint:ignore shellcheck -- reviewed", "policy: {disallow-suppressions: {report: suppression}}\n", "forbidden-suppression", false},
			{"report-violation", "run: . ./scripts/check.sh # actionlint:ignore shellcheck -- reviewed", "policy: {disallow-suppressions: {report: violation}}\n", "", true},
			{"other-declaration", "run: . ./scripts/check.sh\nenv: {OTHER: value} # actionlint:ignore shellcheck -- reviewed", "", "unused-suppression", true},
		} {
			for _, ending := range []string{"\n", "\r\n"} {
				t.Run(fmt.Sprintf("composite=%t/%s/%q", composite, tc.name, ending), func(t *testing.T) {
					t.Parallel()
					root, _ := testutil.ExecutableFixture(t, "shellcheck")
					fixturefiles.Write(t, root, ".github/actionlint.yaml", "tools: {shellcheck: true}\n"+tc.config)
					script := fixturefiles.Write(t, root, "scripts/check.sh", "echo $VALUE\n")
					script, err := filepath.EvalSymlinks(script)
					if err != nil {
						t.Fatal(err)
					}
					declaration := strings.ReplaceAll(tc.declaration, "\n", ending)
					steps := `- shell: bash
  working-directory: .
  ` + strings.ReplaceAll(declaration, "\n", "\n  ")
					origin := ".github/workflows/composite.yml"
					if composite {
						origin = "local/action.yml"
						fixturefiles.Write(t, root, origin, `name: local
description: test
runs:
  using: composite
  steps:
    `+strings.ReplaceAll(steps, "\n", "\n    ")+"\n")
						steps = "- uses: actions/checkout@v6\n- uses: ./local"
					}
					result := testutil.Composite(t, root, steps, checking.Options{Tools: registry.Registrations(registry.ToolSelections{"shellcheck": {Command: command, Process: &hostprocess.CommandOptions{Arguments: []string{"--check-sourced"}}}})})
					manifest := map[string]sourcetext.Position{}
					if composite && tc.name == "split-anchor" {
						manifest[`YAML anchors are not supported in action metadata; remove anchor "script"`] = sourcetext.Position{Line: 9, Column: 9}
						manifest[`YAML aliases are not supported in action metadata; replace alias "script"`] = sourcetext.Position{Line: 13, Column: 13}
					}
					manifestCount := len(manifest)
					counts := map[string]int{}
					for _, diagnostic := range result.Diagnostics {
						counts[diagnostic.Rule]++
						if diagnostic.Rule == "shellcheck" {
							if filepath.ToSlash(diagnostic.Path) != "scripts/check.sh" || diagnostic.Code != "SC2086" || diagnostic.Severity != "info" || diagnostic.Start != (sourcetext.Position{Line: 1, Column: 6}) || diagnostic.End != (sourcetext.Position{Line: 1, Column: 12}) || diagnostic.Snippet != "echo $VALUE" {
								t.Fatalf("source diagnostic was changed: %+v", diagnostic)
							}
						} else if expected, ok := manifest[diagnostic.Message]; ok {
							if diagnostic.Rule != "syntax-check" || filepath.ToSlash(diagnostic.Path) != origin || diagnostic.Start != expected {
								t.Fatal("manifest diagnostic lost origin", diagnostic)
							}
							delete(manifest, diagnostic.Message)
						} else if diagnostic.Rule != tc.directive || filepath.ToSlash(diagnostic.Path) != origin {
							t.Fatalf("directive diagnostic lost origin: %+v", diagnostic)
						}
					}
					want := manifestCount
					if len(manifest) != 0 {
						t.Fatal("manifest validation findings missing", manifest)
					}
					if tc.keep {
						want++
						if counts["shellcheck"] != 1 {
							t.Fatalf("source finding missing: %+v", result.Diagnostics)
						}
					}
					if tc.directive != "" {
						want++
						if counts[tc.directive] != 1 {
							t.Fatalf("directive finding missing: %+v", result.Diagnostics)
						}
					}
					if len(result.Diagnostics) != want || !slices.Contains(result.Inputs, script) {
						t.Fatalf("want %d findings and script input, got %+v, %v", want, result.Diagnostics, result.Inputs)
					}
				})
			}
		}
	}
}

func TestSourcedShellcheckOriginIsolation(t *testing.T) {
	t.Parallel()
	command := testutil.RequireTool(t, "shellcheck")
	const directive = " # actionlint:ignore shellcheck -- reviewed"
	for _, composite := range []bool{false, true} {
		for _, both := range []bool{false, true} {
			t.Run(fmt.Sprintf("composite=%t/both=%t", composite, both), func(t *testing.T) {
				t.Parallel()
				root, _ := testutil.ExecutableFixture(t, "shellcheck")
				fixturefiles.Write(t, root, ".github/actionlint.yaml", "tools: {shellcheck: true}\nlint: {rules: {disable: [workspace-relative-uses]}}\n")
				fixturefiles.Write(t, root, "scripts/check.sh", "echo $VALUE\n")
				step := `- shell: bash
  working-directory: .
  run: . ./scripts/check.sh`
				steps := step + directive + "\n" + step
				if both {
					steps += directive
				}
				if composite {
					fixturefiles.Write(t, root, "local/action.yml", `name: local
description: test
runs:
  using: composite
  steps:
    `+strings.ReplaceAll(steps, "\n", "\n    ")+"\n")
					fixturefiles.Write(t, root, "outer/action.yml", `name: outer
description: test
runs:
  using: composite
  steps:
    - uses: ./local
`)
					steps = "- uses: actions/checkout@v6\n- uses: ./outer"
				}
				result := testutil.Composite(t, root, steps, checking.Options{Tools: registry.Registrations(registry.ToolSelections{"shellcheck": {Command: command, Process: &hostprocess.CommandOptions{Arguments: []string{"--check-sourced"}}}})})
				want := 1
				if both {
					want = 0
				}
				if len(result.Diagnostics) != want {
					t.Fatalf("suppression crossed run origins: %+v", result.Diagnostics)
				}
			})
		}
	}
}

func TestSourcedShellcheckAliasOrigin(t *testing.T) {
	t.Parallel()
	command := testutil.RequireTool(t, "shellcheck")
	root, _ := testutil.ExecutableFixture(t, "shellcheck")
	fixturefiles.Write(t, root, ".github/actionlint.yaml", "tools: {shellcheck: true}\n")
	fixturefiles.Write(t, root, "scripts/check.sh", "echo $VALUE\n")
	steps := `- shell: bash
  env: {SCRIPT: &script '. ./scripts/check.sh'}
  run: echo safe
- shell: bash
  run: echo safe # actionlint:ignore shellcheck -- other run
- shell: bash
  working-directory: .
  run: *script`
	result := testutil.Composite(t, root, steps, checking.Options{Tools: registry.Registrations(registry.ToolSelections{"shellcheck": {Command: command, Process: &hostprocess.CommandOptions{Arguments: []string{"--check-sourced"}}}})})
	if len(result.Diagnostics) != 2 {
		t.Fatalf("alias origin crossed intervening declarations: %+v", result.Diagnostics)
	}
	want := map[string]string{"shellcheck": "scripts/check.sh", "unused-suppression": ".github/workflows/composite.yml"}
	for _, diagnostic := range result.Diagnostics {
		if path, exists := want[diagnostic.Rule]; !exists || filepath.ToSlash(diagnostic.Path) != path {
			t.Fatalf("alias origin crossed intervening declarations: %+v", diagnostic)
		}
		if diagnostic.Rule == "shellcheck" && diagnostic.Code != "SC2086" {
			t.Fatalf("sourced diagnostic lost its native code: %+v", diagnostic)
		}
		if diagnostic.Rule == "unused-suppression" && (diagnostic.Severity != "info" || len(diagnostic.Fixes) != 1) {
			t.Fatalf("unused intervening selector is not fixable: %+v", diagnostic)
		}
		delete(want, diagnostic.Rule)
	}
}

func TestSourcedShellcheckMetadataScope(t *testing.T) {
	t.Parallel()
	command := testutil.RequireTool(t, "shellcheck")
	for _, ignoredPath := range []string{"", "scripts/**", "local/**"} {
		t.Run(ignoredPath, func(t *testing.T) {
			t.Parallel()
			root, _ := testutil.ExecutableFixture(t, "shellcheck")
			config := `tools: {shellcheck: true}
policy: {disallow-suppressions: true}
lint: {rules: {disable: [workspace-relative-uses], policy: {require-job-timeout: {level: on, options: {min-minutes: 5}}}}}
overrides:
  - includes: ['local/**']
    lint: {rules: {policy: {require-job-timeout: {level: on, options: {max-minutes: 3}}, disallow-suppressions: off}}}
  - includes: ['alias/**']
    lint: {rules: {policy: {disallow-suppressions: warn}}}
`
			if ignoredPath != "" {
				config += "paths:\n  '" + ignoredPath + `':
    ignore: ['SC2086']
`
			}
			fixturefiles.Write(t, root, ".github/actionlint.yaml", config)
			fixturefiles.Write(t, root, "scripts/check.sh", "echo $VALUE\n")
			fixturefiles.Write(t, root, "local/action.yml", `name: local
description: test
runs:
  using: composite
  steps:
    - shell: bash
      working-directory: .
      run: . ./scripts/check.sh # actionlint:ignore shellcheck -- reviewed
`)
			if err := os.Symlink(filepath.Join(root, "local"), filepath.Join(root, "alias")); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			result := testutil.Composite(t, root, "- uses: actions/checkout@v6\n- uses: ./local\n- uses: ./alias", checking.Options{Tools: registry.Registrations(registry.ToolSelections{"shellcheck": {Command: command, Process: &hostprocess.CommandOptions{Arguments: []string{"--check-sourced"}}}})})
			var sourced, policy int
			for _, diagnostic := range result.Diagnostics {
				switch diagnostic.Rule {
				case "shellcheck":
					sourced++
					if filepath.ToSlash(diagnostic.Path) != "scripts/check.sh" || diagnostic.Snippet != "echo $VALUE" || diagnostic.Code != "SC2086" {
						t.Fatalf("sourced diagnostic changed: %+v", diagnostic)
					}
				case "forbidden-suppression":
					policy++
					if diagnostic.Severity != "warning" {
						t.Fatalf("alias policy lost severity: %+v", diagnostic)
					}
				case "job-timeout":
				default:
					t.Fatalf("unexpected finding: %+v", diagnostic)
				}
			}
			want := 1
			if ignoredPath == "scripts/**" {
				want = 0
			}
			if sourced != want || policy != 1 {
				t.Fatalf("metadata policy or actual-script path filter lost: %+v", result.Diagnostics)
			}
		})
	}
}

func TestSourcedScriptsAreNotSuppressionMetadata(t *testing.T) {
	t.Parallel()
	command := testutil.RequireTool(t, "shellcheck")
	for _, suffix := range []string{".sh", ".yml", ".yaml"} {
		for _, composite := range []bool{false, true} {
			for _, tc := range []struct{ name, directive, policy string }{
				{"valid", "# actionlint:ignore shellcheck -- reviewed", ""},
				{"malformed", "# actionlint:ignore shellcheck", ""},
				{"prohibited", "# actionlint:ignore shellcheck -- reviewed", "policy: {disallow-suppressions: true}\n"},
			} {
				t.Run(fmt.Sprintf("%s/composite=%t/%s", suffix, composite, tc.name), func(t *testing.T) {
					t.Parallel()
					root, _ := testutil.ExecutableFixture(t, "shellcheck")
					fixturefiles.Write(t, root, ".github/actionlint.yaml", "tools: {shellcheck: true}\n"+tc.policy)
					name := "scripts/check" + suffix
					fixturefiles.Write(t, root, name, "echo $VALUE "+tc.directive+"\n")
					steps := "- run: . ./" + name + `
  shell: bash
  working-directory: .`
					if composite {
						fixturefiles.Write(t, root, "local/action.yml", `name: local
description: test
runs:
  using: composite
  steps:
    - shell: bash
      run: . ./`+name+"\n")
						steps = "- uses: actions/checkout@v6\n- uses: ./local"
					}
					result := testutil.Composite(t, root, steps, checking.Options{Tools: registry.Registrations(registry.ToolSelections{"shellcheck": {Command: command, Process: &hostprocess.CommandOptions{Arguments: []string{"--check-sourced"}}}})})
					if len(result.Diagnostics) != 1 {
						t.Fatalf("sourced script comment changed diagnostics: %+v", result.Diagnostics)
					}
					finding := result.Diagnostics[0]
					if finding.Rule != "shellcheck" || finding.Code != "SC2086" || filepath.ToSlash(finding.Path) != name || finding.Start != (sourcetext.Position{Line: 1, Column: 6}) {
						t.Fatalf("sourced finding lost or replaced: %+v", finding)
					}
				})
			}
		}
	}
}
