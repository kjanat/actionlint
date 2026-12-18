package cli_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

const ignoreRuleConfigWithoutForbiddenSuppression = `plugins = []
[lint.rules]
preset = "none"
[lint.rules.correctness]
script-interpolation = "error"
unused-suppression = "info"
`

const staleIgnoreEntry = `[[ignores]]
rule = "script-interpolation"
file = ".github/workflows/stale.yml"
`

const unusedSuppressionIgnoreEntry = `[[ignores]]
rule = "unused-suppression"
file = ".github/actionlint.toml"
`

type configuredIgnoreDiagnosticPosition struct {
	rule string
	line int
}

func configuredIgnoreDiagnosticPositions(result report.CheckResult) []configuredIgnoreDiagnosticPosition {
	var positions []configuredIgnoreDiagnosticPosition
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.Path == filepath.FromSlash(ignoreConfig) {
			positions = append(positions, configuredIgnoreDiagnosticPosition{diagnostic.Rule, diagnostic.Start.Line})
		}
	}
	slices.SortFunc(positions, func(a, b configuredIgnoreDiagnosticPosition) int {
		if a.line != b.line {
			return a.line - b.line
		}
		return strings.Compare(a.rule, b.rule)
	})
	return positions
}

func TestUnusedConfiguredIgnoreNoticeMeetsConfiguredIgnores(t *testing.T) {
	root := t.TempDir()
	gitRepository(t, root)
	fixturefiles.Write(t, root, ignoreRelease, ignoreFindingWorkflow)
	for _, tc := range []struct {
		name, ruleConfig, entries string
		args, want                []string
		rulesAtFirstEntry         []string
		rulesAtSecondEntry        []string
	}{
		{
			"notice suppressed by an unused-suppression ignore",
			ignoreRuleConfigWithoutForbiddenSuppression, staleIgnoreEntry + unusedSuppressionIgnoreEntry, nil,
			[]string{"script-interpolation"},
			nil,
			nil,
		},
		{
			"unused-suppression ignore without other notices",
			ignoreRuleConfigWithoutForbiddenSuppression, unusedSuppressionIgnoreEntry, nil,
			[]string{"script-interpolation", "unused-suppression"},
			[]string{"unused-suppression"},
			nil,
		},
		{
			"notice suppression forbidden by policy",
			ignoreRuleConfig, staleIgnoreEntry + unusedSuppressionIgnoreEntry, nil,
			[]string{"forbidden-suppression", "script-interpolation", "unused-suppression"},
			[]string{"unused-suppression"},
			[]string{"forbidden-suppression"},
		},
		{
			"notice hidden by ignore-regex",
			ignoreRuleConfigWithoutForbiddenSuppression, staleIgnoreEntry,
			[]string{"--ignore-regex=^configured ignore of "},
			[]string{"script-interpolation"},
			nil,
			nil,
		},
		{
			"notice hidden by ignore selector",
			ignoreRuleConfigWithoutForbiddenSuppression, staleIgnoreEntry,
			[]string{"--ignore=unused-suppression"},
			[]string{"script-interpolation"},
			nil,
			nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(root)
			fixturefiles.Write(t, root, ignoreConfig, tc.ruleConfig+tc.entries)
			result := checkIgnoreRules(t, tc.want, tc.args...)
			firstEntryLine := strings.Count(tc.ruleConfig, "\n") + 1
			var want []configuredIgnoreDiagnosticPosition
			for _, rule := range tc.rulesAtFirstEntry {
				want = append(want, configuredIgnoreDiagnosticPosition{rule, firstEntryLine})
			}
			secondEntryLine := firstEntryLine + strings.Count(staleIgnoreEntry, "\n")
			for _, rule := range tc.rulesAtSecondEntry {
				want = append(want, configuredIgnoreDiagnosticPosition{rule, secondEntryLine})
			}
			if got := configuredIgnoreDiagnosticPositions(result); !slices.Equal(got, want) {
				t.Fatalf("config diagnostics = %+v, want %+v", got, want)
			}
		})
	}
}

func TestUnusedConfiguredIgnoreOfUnusedInlineSelector(t *testing.T) {
	root := t.TempDir()
	gitRepository(t, root)
	t.Chdir(root)
	fixturefiles.Write(t, root, ignoreRelease, strings.Replace(commandGoodWorkflow, "echo ok", "echo ok # actionlint:ignore script-interpolation -- probe", 1))
	fixturefiles.Write(t, root, ignoreConfig, ignoreRuleConfigWithoutForbiddenSuppression+`[[ignores]]
rule = "unused-suppression"
file = ".github/workflows/release-build.yml"
`)
	checkIgnoreRules(t, nil)
}

func TestUnusedConfiguredIgnoreCompleteRepositorySpellings(t *testing.T) {
	root := t.TempDir()
	gitRepository(t, root)
	fixturefiles.Write(t, root, ".github/workflows/ci.yml", commandGoodWorkflow)
	fixturefiles.Write(t, root, "sub/README.md", "")
	fixturefiles.Write(t, root, ignoreConfig, ignoreRuleConfigWithoutForbiddenSuppression+`[[ignores]]
rule = "script-interpolation"
file = ".github/workflows/*.yml"
job = "absent"
`)
	link := filepath.Join(t.TempDir(), "repository")
	symlinkErr := os.Symlink(root, link)
	for _, tc := range []struct {
		name, workingDirectory string
		args                   []string
	}{
		{"no path", root, nil},
		{"dot", root, []string{"."}},
		{"dot slash", root, []string{"./"}},
		{"absolute root", root, []string{root}},
		{"absolute root with trailing separator", root, []string{root + string(filepath.Separator)}},
		{"workflow file", root, []string{".github/workflows/ci.yml"}},
		{"workflow directory", root, []string{".github/workflows"}},
		{"github directory", root, []string{".github"}},
		{"parent from subdirectory", filepath.Join(root, "sub"), []string{".."}},
		{"directory flag", t.TempDir(), []string{"-C", root}},
		{"symlinked root", t.TempDir(), []string{link}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "symlinked root" && symlinkErr != nil {
				t.Skipf("cannot create directory symlink: %v", symlinkErr)
			}
			t.Chdir(tc.workingDirectory)
			checkIgnoreRules(t, []string{"unused-suppression"}, tc.args...)
		})
	}
	t.Run("stdin", func(t *testing.T) {
		t.Chdir(root)
		output := testRunCommand(commandGoodWorkflow, "check", "--offline", "--no-tools", "--json", "-")
		if output.Status != 0 || strings.Contains(output.Stdout, "unused-suppression") {
			t.Fatalf("stdin check reported a configured ignore: %+v", output)
		}
	})
}

func TestUnusedConfiguredIgnoreYAMLAnchors(t *testing.T) {
	root := t.TempDir()
	gitRepository(t, root)
	t.Chdir(root)
	fixturefiles.Write(t, root, ignoreRelease, ignoreFindingWorkflow)
	const config = `plugins: []
lint:
  rules:
    preset: none
    correctness:
      script-interpolation: error
      unused-suppression: info
ignores:
  - &base
    rule: script-interpolation
    job: absent
  - *base
  - <<: *base
    step: nowhere
  - {rule: script-interpolation, job: also-absent}
  - &named
    rule: script-interpolation
    job: refresh
  - *named
`
	fixturefiles.Write(t, root, ".github/actionlint.yaml", config)
	result := checkIgnoreRules(t, []string{"unused-suppression", "unused-suppression", "unused-suppression", "unused-suppression"})
	lines := strings.Split(config, "\n")
	var want []int
	for index, line := range lines {
		if strings.HasPrefix(line, "  - &base") || strings.HasPrefix(line, "  - *base") ||
			strings.HasPrefix(line, "  - <<: *base") || strings.HasPrefix(line, "  - {rule") {
			want = append(want, index+1)
		}
	}
	var got []int
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.Start.Column != 5 {
			t.Errorf("notice column = %d, want 5: %+v", diagnostic.Start.Column, diagnostic)
		}
		got = append(got, diagnostic.Start.Line)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("notice lines = %v, want %v", got, want)
	}
}

func TestUnusedConfiguredIgnoreSyntaxErrorTarget(t *testing.T) {
	root := t.TempDir()
	gitRepository(t, root)
	t.Chdir(root)
	fixturefiles.Write(t, root, ".github/workflows/broken.yml", ignoreFindingWorkflow+"    bad: [unclosed\n")
	fixturefiles.Write(t, root, ".github/workflows/badexpr.yml", strings.Replace(ignoreFindingWorkflow, "message }}", "message }", 1))
	brokenEntry := `[[ignores]]
rule = "script-interpolation"
file = ".github/workflows/broken.yml"
`
	fixturefiles.Write(t, root, ignoreConfig, ignoreRuleConfigWithoutForbiddenSuppression+brokenEntry+`[[ignores]]
rule = "script-interpolation"
file = ".github/workflows/badexpr.yml"
`)
	result := checkIgnoreRules(t, []string{"unused-suppression"})
	badexprLine := strings.Count(ignoreRuleConfigWithoutForbiddenSuppression+brokenEntry, "\n") + 1
	if got := configuredIgnoreDiagnosticPositions(result); !slices.Equal(got, []configuredIgnoreDiagnosticPosition{{"unused-suppression", badexprLine}}) {
		t.Fatalf("config diagnostics = %+v, want only the badexpr.yml entry at line %d", got, badexprLine)
	}
	if !slices.ContainsFunc(result.IncompleteChecks, func(check report.IncompleteCheck) bool {
		return strings.HasSuffix(filepath.ToSlash(check.Source.Document), ".github/workflows/broken.yml")
	}) {
		t.Fatalf("broken.yml is missing from incomplete checks: %+v", result.IncompleteChecks)
	}
}
