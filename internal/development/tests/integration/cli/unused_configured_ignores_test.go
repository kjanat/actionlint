package cli_test

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/repositoryfixture"
	"actionlint.kjanat.dev/v2/internal/model/severity"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

const (
	ignorePreview = ".github/workflows/actionlint-preview.yml"
	ignoreRelease = ".github/workflows/release-build.yml"
	ignoreConfig  = ".github/actionlint.toml"
)

const ignoreFindingWorkflow = `on: push
permissions: {}
jobs:
  refresh:
    runs-on: ubuntu-latest
    steps:
      - id: commit
        run: echo ${{ github.event.head_commit.message }}
`

const ignoreRuleConfig = `plugins = []
[lint.rules]
preset = "none"
[lint.rules.correctness]
script-interpolation = "error"
unused-suppression = "info"
[lint.rules.conventions]
forbidden-suppression = "error"
`

func TestUnusedConfiguredIgnore(t *testing.T) {
	root := t.TempDir()
	gitRepository(t, root)
	fixturefiles.Write(t, root, ignorePreview, ignoreFindingWorkflow)
	fixturefiles.Write(t, root, ignoreRelease, commandGoodWorkflow)

	for _, tc := range []struct {
		name, selector string
		args, want     []string
	}{
		{"repository", ignoreRelease, nil, []string{"script-interpolation", "unused-suppression"}},
		{"unrelated workflow", ignoreRelease, []string{ignorePreview}, []string{"script-interpolation"}},
		{"explicit workflows", ignoreRelease, []string{ignorePreview, ignoreRelease}, []string{"script-interpolation", "unused-suppression"}},
		{"only selected target", ignoreRelease, []string{ignoreRelease}, []string{"unused-suppression"}},
		{"glob partial", ".github/workflows/*.yml", []string{ignorePreview}, []string{"script-interpolation"}},
		{"glob complete", ".github/workflows/*.yml", nil, []string{"script-interpolation", "unused-suppression"}},
		{"no file selector", "", nil, []string{"script-interpolation", "unused-suppression"}},
		{"CLI ignore selector", ignoreRelease, []string{"--ignore=unused-suppression"}, []string{"script-interpolation"}},
		{"no-ignore", ignoreRelease, []string{"--no-ignore"}, []string{"script-interpolation", "unused-suppression"}},
		{"matched but forbidden", ignorePreview, nil, []string{"forbidden-suppression", "script-interpolation"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(root)
			job := "absent"
			if tc.selector == ignoreRelease || tc.selector == ignorePreview {
				job = "refresh"
			}
			entry := fmt.Sprintf("[[ignores]]\nrule = %q\njob = %q\nstep = %q\n", "script-interpolation", job, "commit")
			if tc.selector != "" {
				entry += fmt.Sprintf("file = %q\n", tc.selector)
			}
			fixturefiles.Write(t, root, ignoreConfig, ignoreRuleConfig+entry)
			checked := checkIgnoreRules(t, tc.want, tc.args...)
			for _, diagnostic := range checked.Diagnostics {
				if diagnostic.Rule == "unused-suppression" && (diagnostic.Path != filepath.FromSlash(ignoreConfig) ||
					diagnostic.Start.Line != strings.Count(ignoreRuleConfig, "\n")+1 || diagnostic.Start.Column != 1 ||
					diagnostic.Message != `configured ignore of "script-interpolation" did not match any findings`) {
					t.Fatalf("unexpected unused suppression: %+v", diagnostic)
				}
			}
		})
	}
}

func TestUnusedConfiguredIgnoreSharedConfig(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	gitRepository(t, root)
	gitRepository(t, other)
	fixturefiles.Write(t, root, ignorePreview, ignoreFindingWorkflow)
	fixturefiles.Write(t, root, ignoreRelease, commandGoodWorkflow)
	fixturefiles.Write(t, root, ignoreConfig, ignoreRuleConfig+`[[ignores]]
rule = "script-interpolation"
file = ".github/workflows/release-build.yml"
job = "refresh"
step = "commit"
`)
	for _, tc := range []struct {
		name, otherRelease string
		want               []string
	}{
		{"used in second repository", ignoreFindingWorkflow, []string{"forbidden-suppression", "script-interpolation", "script-interpolation"}},
		{"unused in both repositories", commandGoodWorkflow, []string{"script-interpolation", "unused-suppression"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(root)
			fixturefiles.Write(t, other, ignoreRelease, tc.otherRelease)
			checkIgnoreRules(t, tc.want, "--config", ignoreConfig, ignorePreview, ignoreRelease, filepath.Join(other, ignoreRelease))
		})
	}
}

func TestUnusedConfiguredIgnoreInheritedLocation(t *testing.T) {
	root := t.TempDir()
	gitRepository(t, root)
	t.Chdir(root)
	fixturefiles.Write(t, root, ignoreRelease, commandGoodWorkflow)
	fixturefiles.Write(t, root, ignoreConfig, "extends = [\"../ignore-base.toml\"]\n")
	fixturefiles.Write(t, root, "ignore-base.toml", ignoreRuleConfig+`[[ignores]]
rule = "script-interpolation"
file = ".github/workflows/release-build.yml"
`)
	result := checkIgnoreRules(t, []string{"unused-suppression"})
	got := result.Diagnostics[0]
	if got.Path != "ignore-base.toml" || got.Start.Line != strings.Count(ignoreRuleConfig, "\n")+1 || got.Start.Column != 1 {
		t.Fatalf("inherited ignore location = %s:%d:%d", got.Path, got.Start.Line, got.Start.Column)
	}
}

func TestUnusedConfiguredIgnoreWithToolsDisabled(t *testing.T) {
	root := t.TempDir()
	gitRepository(t, root)
	t.Chdir(root)
	fixturefiles.Write(t, root, ignoreRelease, strings.Replace(commandGoodWorkflow, "echo ok", "echo $VALUE", 1))
	fixturefiles.Write(t, root, ignoreConfig, `plugins = []
[[ignores]]
rule = "shellcheck"
file = ".github/workflows/release-build.yml"
`)
	checkIgnoreRules(t, nil)
}

func TestUnusedConfiguredIgnoreAliasAndRuleLevel(t *testing.T) {
	root := t.TempDir()
	gitRepository(t, root)
	fixturefiles.Write(t, root, ignoreRelease, strings.Replace(commandGoodWorkflow, "  test:\n", "  test:\n    timeout-minutes: 5\n", 1))
	for _, tc := range []struct {
		level string
		want  []string
	}{
		{"error", []string{"unused-suppression"}},
		{"off", nil},
	} {
		t.Run(tc.level, func(t *testing.T) {
			t.Chdir(root)
			fixturefiles.Write(t, root, ignoreConfig, fmt.Sprintf(`plugins = []
[lint.rules]
preset = "none"
[lint.rules.correctness]
unused-suppression = "info"
[lint.rules.conventions]
job-timeout = %q
[[ignores]]
rule = "require-job-timeout"
job = "absent"
`, tc.level))
			checkIgnoreRules(t, tc.want)
		})
	}
}

func checkIgnoreRules(t *testing.T, want []string, args ...string) report.CheckResult {
	t.Helper()
	output := testRunCommand("", append([]string{"check", "--offline", "--no-tools", "--json"}, args...)...)
	var result report.CheckResult
	if err := json.Unmarshal([]byte(output.Stdout), &result); err != nil {
		t.Fatalf("check status=%d stderr=%s stdout=%s", output.Status, output.Stderr, output.Stdout)
	}
	if !result.Completed || result.ExitCode != output.Status {
		t.Fatalf("incomplete check: status=%d stderr=%s stdout=%s", output.Status, output.Stderr, output.Stdout)
	}
	var got []string
	for _, finding := range result.Diagnostics {
		got = append(got, finding.Rule)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("rules = %v, want %v", got, want)
	}
	return result
}

func TestUnusedConfiguredIgnoreReusesDirectorySelection(t *testing.T) {
	root := t.TempDir()
	gitRepository(t, root)
	t.Chdir(root)
	fixturefiles.Write(t, root, ignoreRelease, commandGoodWorkflow)
	fixturefiles.Write(t, root, ignoreConfig, ignoreRuleConfig+`[[ignores]]
rule = "script-interpolation"
file = ".github/workflows/*.yml"
`)
	pathWithGitShim, countQueries := repositoryfixture.NewGitFileListingQueryCounter(t)
	t.Setenv("PATH", pathWithGitShim)
	checkIgnoreRules(t, []string{"unused-suppression"}, ".")
	if got := countQueries(); got != 2 {
		t.Fatalf("checking a repository directory made %d Git file queries, want the 2 from one discovery pass", got)
	}
}

func TestUnusedConfiguredIgnoreRepositoryScanError(t *testing.T) {
	root := t.TempDir()
	gitRepository(t, root)
	t.Chdir(root)
	fixturefiles.Write(t, root, ignoreRelease, ignoreFindingWorkflow)
	fixturefiles.Write(t, root, ignoreConfig, ignoreRuleConfig+`[[ignores]]
rule = "script-interpolation"
job = "absent"
`)
	fixturefiles.Write(t, root, ".git/index", strings.Repeat("broken index ", 12))

	result := checkIgnoreRules(t, []string{"script-interpolation"}, ignoreRelease)
	if result.FileCount == nil || *result.FileCount != 1 || !slices.ContainsFunc(result.IncompleteChecks, func(check report.IncompleteCheck) bool {
		return check.Rule == "unused-suppression" &&
			strings.Contains(check.Reason, "could not list files for configured ignores") &&
			strings.Contains(check.Reason, "git ls-files")
	}) {
		t.Fatalf("expected the explicit workflow result and an incomplete configured-ignore check: %+v", result)
	}
}

func TestUnusedConfiguredIgnoreLiteralYAML(t *testing.T) {
	root := t.TempDir()
	gitRepository(t, root)
	t.Chdir(root)
	const yamlPath = ".github/workflows/check.yaml"
	fixturefiles.Write(t, root, yamlPath, commandGoodWorkflow)
	fixturefiles.Write(t, root, ignoreConfig, ignoreRuleConfig+`[[ignores]]
rule = "script-interpolation"
file = ".github/workflows/check.yaml"
`)
	fixturefiles.Write(t, root, ".git/index", strings.Repeat("broken index ", 12))
	result := checkIgnoreRules(t, []string{"unused-suppression"}, yamlPath)
	if slices.ContainsFunc(result.IncompleteChecks, func(check report.IncompleteCheck) bool {
		return check.Rule == "unused-suppression"
	}) {
		t.Fatalf("literal YAML selector produced an incomplete configured-ignore check: %+v", result)
	}
}

func TestUnusedConfiguredIgnoreDiagnosticSettings(t *testing.T) {
	root := t.TempDir()
	gitRepository(t, root)
	fixturefiles.Write(t, root, ignoreRelease, commandGoodWorkflow)
	const entry = `[[ignores]]
rule = "script-interpolation"
file = ".github/workflows/release-build.yml"
`
	const hiddenByPath = ignoreRuleConfig + `[lint.message-ignores]
".github/actionlint.toml" = ["^configured ignore of "]
`
	fixturefiles.Write(t, root, "src/README.md", "")
	for _, tc := range []struct {
		name, config, workingDirectory string
		want                           []string
	}{
		{"diagnostic enabled", ignoreRuleConfig, "", []string{"unused-suppression"}},
		{"diagnostic enabled from subdirectory", ignoreRuleConfig, "src", []string{"unused-suppression"}},
		{"diagnostic disabled", strings.Replace(ignoreRuleConfig, `unused-suppression = "info"`, `unused-suppression = "off"`, 1), "", nil},
		{"diagnostic hidden by path", hiddenByPath, "", nil},
		{"diagnostic hidden by path from subdirectory", hiddenByPath, "src", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workingDirectory := filepath.Join(root, tc.workingDirectory)
			t.Chdir(workingDirectory)
			fixturefiles.Write(t, root, ignoreConfig, tc.config+entry)
			target, err := filepath.Rel(workingDirectory, filepath.Join(root, ignoreRelease))
			if err != nil {
				t.Fatal(err)
			}
			result := checkIgnoreRules(t, tc.want, target)
			for _, notice := range result.Diagnostics {
				if notice.Severity != severity.Info {
					t.Errorf("configured ignore notice severity = %q, want info", notice.Severity)
				}
			}
		})
	}
}

func TestUnusedConfiguredIgnoreJobScopedCompositeAction(t *testing.T) {
	root := t.TempDir()
	gitRepository(t, root)
	const action = "inner/action.yml"
	fixturefiles.Write(t, root, action, `name: inner
description: inner
runs:
  using: composite
  steps:
    - id: commit
      shell: bash
      run: echo ${{ github.event.head_commit.message }}
`)
	fixturefiles.Write(t, root, ignoreConfig, ignoreRuleConfig+`[[ignores]]
rule = "script-interpolation"
file = "inner/action.yml"
job = "build"
`)
	for _, tc := range []struct {
		name, callerJob string
		args, want      []string
	}{
		{"action without its callers", "build", []string{action}, []string{"script-interpolation"}},
		{"repository with the matching caller", "build", nil, []string{"forbidden-suppression", "script-interpolation"}},
		{"repository without a matching caller", "deploy", nil, []string{"script-interpolation", "unused-suppression"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(root)
			fixturefiles.Write(t, root, ignoreRelease, fmt.Sprintf(`on: push
permissions: {}
jobs:
  %s:
    runs-on: ubuntu-latest
    steps:
      - uses: ./inner
`, tc.callerJob))
			checkIgnoreRules(t, tc.want, tc.args...)
		})
	}
}

func TestUnusedConfiguredIgnoreMissingShellCheck(t *testing.T) {
	root := t.TempDir()
	gitRepository(t, root)
	t.Chdir(root)
	fixturefiles.Write(t, root, ignoreRelease, strings.Replace(commandGoodWorkflow, "echo ok", "echo $VALUE", 1))
	fixturefiles.Write(t, root, ignoreConfig, `plugins = []
[[ignores]]
rule = "shellcheck"
file = ".github/workflows/release-build.yml"
`)
	output := testRunCommand("", "check", "--offline", "--json", "--tool=shellcheck="+filepath.Join(root, "missing-shellcheck"))
	var result report.CheckResult
	if err := json.Unmarshal([]byte(output.Stderr), &result); err != nil {
		t.Fatalf("decode missing ShellCheck result: %v: %+v", err, output)
	}
	if output.Status != 3 || result.ExitCode != output.Status || result.Completed ||
		result.FileCount == nil || *result.FileCount != 1 ||
		!strings.Contains(result.Error, "could not initialize shellcheck") ||
		!strings.Contains(result.Error, "missing-shellcheck") {
		t.Fatalf("expected a failed check after ShellCheck initialization failed: %+v", result)
	}
	for _, d := range result.Diagnostics {
		if d.Rule == "unused-suppression" {
			t.Fatalf("missing executable caused a false unused notice: %+v", result)
		}
	}
}
