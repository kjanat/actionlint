package cli_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/cli"
	"actionlint.kjanat.dev/v2/internal/integrations/dependencycache"
	"actionlint.kjanat.dev/v2/internal/results/report"
	validator "github.com/santhosh-tekuri/jsonschema/v6"
)

const analyzerCoverageWorkflow = `on: push
permissions: {}
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo $FOO
`

const analyzerCoverageUnusedIgnore = `ignores:
  - rule: missing-permissions
    file: .github/workflows/ci.yml
    reason: probe
`

func TestAnalyzerCoverageFailingToolHelper(t *testing.T) {
	t.Parallel()
	if !slices.Contains(os.Args, "--") {
		return
	}
	os.Exit(1)
}

func TestAnalyzerCoverageCleanShellcheckHelper(t *testing.T) {
	t.Parallel()
	if !slices.Contains(os.Args, "--") {
		return
	}
	fmt.Print(`{"comments":[]}`)
	os.Exit(0)
}

func TestAnalyzerCoverageInvalidOutputToolHelper(t *testing.T) {
	t.Parallel()
	if !slices.Contains(os.Args, "--") {
		return
	}
	fmt.Print("-n output")
	os.Exit(0)
}

func TestAnalyzerCoverageEmptyOutputToolHelper(t *testing.T) {
	t.Parallel()
	if !slices.Contains(os.Args, "--") {
		return
	}
	os.Exit(0)
}

func analyzerCoverageToolFlag(t *testing.T, tool, helper string) string {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf(`--tool=%s="%s" -test.run=^%s$ --`, tool, filepath.ToSlash(executable), helper)
}

func requireToolProvider(t *testing.T, result report.CheckResult, name string) report.ProviderStatus {
	t.Helper()
	index := slices.IndexFunc(result.Providers, func(p report.ProviderStatus) bool { return p.Kind == "tool" && p.Name == name })
	if index < 0 {
		t.Fatalf("providers = %+v, want tool %s", result.Providers, name)
	}
	return result.Providers[index]
}

func analyzerCoverageRepository(t *testing.T, root, name, workflow, config string) string {
	t.Helper()
	dir := filepath.Join(root, name)
	gitRepository(t, dir)
	if err := os.MkdirAll(filepath.Join(dir, ".github", "workflows"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".github", "workflows", "ci.yml"), []byte(workflow), 0o600); err != nil {
		t.Fatal(err)
	}
	if config != "" {
		if err := os.WriteFile(filepath.Join(dir, ".github", "actionlint.yaml"), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func analyzerCoverageSchema(t *testing.T) *validator.Schema {
	t.Helper()
	data, err := os.ReadFile("schemas/results/v1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var document any
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	compiler := validator.NewCompiler()
	const location = "https://example.com/result.schema.json"
	if err := compiler.AddResource(location, document); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile(location)
	if err != nil {
		t.Fatal(err)
	}
	return schema
}

func runAnalyzerCoverage(t *testing.T, schema *validator.Schema, args ...string) (int, report.CheckResult, string) {
	t.Helper()
	var out, log bytes.Buffer
	command := cli.Command{Stdout: &out, Stderr: &log, Acquisition: dependencycache.Acquisition{UserCacheDir: t.TempDir()}}
	status := command.MainContext(t.Context(), append([]string{"actionlint", "check", "--offline", "--no-color", "--summary=false"}, args...))
	document := out.Bytes()
	if status == 3 {
		document = log.Bytes()
	}
	var value any
	if err := json.Unmarshal(document, &value); err != nil {
		t.Fatalf("status=%d error=%v stdout=%s stderr=%s", status, err, &out, &log)
	}
	if err := schema.Validate(value); err != nil {
		t.Fatalf("result violates its schema: %v\n%s", err, document)
	}
	var result report.CheckResult
	if err := json.Unmarshal(document, &result); err != nil {
		t.Fatal(err)
	}
	return status, result, log.String()
}

func ruleOutcomeByName(result report.CheckResult, name string) (report.RuleOutcome, bool) {
	index := slices.IndexFunc(result.RuleOutcomes, func(outcome report.RuleOutcome) bool { return outcome.Rule == name })
	if index < 0 {
		return report.RuleOutcome{}, false
	}
	return result.RuleOutcomes[index], true
}

func requireReportedRulesListed(t *testing.T, result report.CheckResult) {
	t.Helper()
	for _, diagnostic := range result.Diagnostics {
		if _, listed := ruleOutcomeByName(result, diagnostic.Rule); !listed {
			t.Errorf("diagnostic rule %s missing from rules %+v", diagnostic.Rule, result.RuleOutcomes)
		}
	}
}

func TestAnalyzerCoverageCountsConfiguredIgnoreNotices(t *testing.T) {
	t.Parallel()
	schema := analyzerCoverageSchema(t)
	root := t.TempDir()
	inline := strings.Replace(analyzerCoverageWorkflow, "echo $FOO", "echo ok # actionlint:ignore expression", 1)
	both := analyzerCoverageRepository(t, root, "h", inline, analyzerCoverageUnusedIgnore)
	notice := analyzerCoverageRepository(t, root, "i", analyzerCoverageWorkflow, analyzerCoverageUnusedIgnore)
	tools := []string{"--no-tool=shellcheck", "--no-tool=ruff", "--json"}
	for _, tc := range []struct {
		name  string
		args  []string
		added int
	}{
		{"configured and inline notices", []string{both}, 2},
		{"configured notice only", []string{notice}, 1},
		{"single file argument", []string{filepath.Join(notice, ".github", "workflows", "ci.yml")}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, result, log := runAnalyzerCoverage(t, schema, append(tools, tc.args...)...)
			requireReportedRulesListed(t, result)
			unused, ok := ruleOutcomeByName(result, "unused-suppression")
			if !ok || unused.AddedDuringSuppressionEvaluation != tc.added || unused.Completed != nil {
				t.Fatalf("unused-suppression = %+v, want %d added and no completed count; stderr=%s", unused, tc.added, log)
			}
		})
	}
	t.Run("batch order", func(t *testing.T) {
		t.Parallel()
		_, forward, _ := runAnalyzerCoverage(t, schema, append(tools, both, notice)...)
		_, reversed, _ := runAnalyzerCoverage(t, schema, append(tools, notice, both)...)
		requireReportedRulesListed(t, forward)
		got, err := json.Marshal([]any{forward.Providers, forward.RuleOutcomes})
		if err != nil {
			t.Fatal(err)
		}
		want, err := json.Marshal([]any{reversed.Providers, reversed.RuleOutcomes})
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(want) {
			t.Fatalf("coverage depends on argument order:\n%s\n%s", got, want)
		}
		if unused, _ := ruleOutcomeByName(forward, "unused-suppression"); unused.AddedDuringSuppressionEvaluation != 3 {
			t.Fatalf("unused-suppression = %+v, want 3 added across both batches", unused)
		}
	})
	t.Run("verbose lines match rules", func(t *testing.T) {
		t.Parallel()
		_, result, _ := runAnalyzerCoverage(t, schema, append(tools, notice)...)
		var out, log bytes.Buffer
		command := cli.Command{Stdout: &out, Stderr: &log, Acquisition: dependencycache.Acquisition{UserCacheDir: t.TempDir()}}
		command.MainContext(t.Context(), []string{"actionlint", "check", "--offline", "--no-color", "--summary=false", "--verbose", "--no-tool=shellcheck", "--no-tool=ruff", notice})
		for _, outcome := range result.RuleOutcomes {
			if outcome.Collected == 0 && outcome.AddedDuringSuppressionEvaluation == 0 {
				continue
			}
			prefix := fmt.Sprintf("verbose: rule %s: %d collected, ", outcome.Rule, outcome.Collected)
			if outcome.AddedDuringSuppressionEvaluation != 0 {
				prefix += fmt.Sprintf("%d added during suppression evaluation, ", outcome.AddedDuringSuppressionEvaluation)
			}
			if !strings.Contains(log.String(), prefix) {
				t.Errorf("verbose log lacks %q:\n%s", prefix, &log)
			}
		}
	})
}

func TestAnalyzerCoverageMarksFailedTool(t *testing.T) {
	t.Parallel()
	schema := analyzerCoverageSchema(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	failing := "--tool=shellcheck=" + fmt.Sprintf(`"%s" -test.run=^TestAnalyzerCoverageFailingToolHelper$ --`, filepath.ToSlash(executable))
	root := t.TempDir()
	plain := analyzerCoverageRepository(t, root, "plain", analyzerCoverageWorkflow, "")
	notices := analyzerCoverageRepository(t, root, "h", strings.Replace(analyzerCoverageWorkflow, "echo $FOO", "echo $FOO # actionlint:ignore expression", 1), analyzerCoverageUnusedIgnore)
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"plain", []string{"--json", plain}},
		{"with notices", []string{"--json", notices}},
		{"two batches", []string{"--json", notices, plain}},
		{"jsonl failure record", []string{"-o", "jsonl", plain}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			status, result, _ := runAnalyzerCoverage(t, schema, append([]string{"--no-tool=ruff", failing}, tc.args...)...)
			if status != 3 || result.Completed || result.Error == "" {
				t.Fatalf("status=%d result=%+v, want a failed check", status, result)
			}
			index := slices.IndexFunc(result.Providers, func(p report.ProviderStatus) bool {
				return p.Kind == "tool" && p.Name == "shellcheck"
			})
			if index < 0 {
				t.Fatalf("providers = %+v, want shellcheck", result.Providers)
			}
			shellcheck := result.Providers[index]
			if shellcheck.Inactive == "" || !slices.ContainsFunc(shellcheck.Incomplete, func(reason string) bool { return strings.Contains(reason, "exited with status 1") }) {
				t.Fatalf("shellcheck = %+v, want inactive with the tool error", shellcheck)
			}
			if outcome, ok := ruleOutcomeByName(result, "shellcheck"); !ok || outcome.Completed == nil || *outcome.Completed != 0 {
				t.Fatalf("shellcheck rule = %+v, want 0 completed documents", outcome)
			}
		})
	}
	t.Run("missing executable", func(t *testing.T) {
		t.Parallel()
		missing := "--tool=shellcheck=" + filepath.Join(t.TempDir(), "missing-shellcheck")
		status, result, _ := runAnalyzerCoverage(t, schema, "--no-tool=ruff", missing, "--json", plain)
		if status != 3 {
			t.Fatalf("status=%d result=%+v, want a failed check", status, result)
		}
		index := slices.IndexFunc(result.Providers, func(p report.ProviderStatus) bool {
			return p.Kind == "tool" && p.Name == "shellcheck"
		})
		if index < 0 || result.Providers[index].Inactive == "" || len(result.Providers[index].Incomplete) == 0 {
			t.Fatalf("providers = %+v, want shellcheck inactive with its error; error=%s", result.Providers, result.Error)
		}
		reason := result.Providers[index].Incomplete[0]
		if !strings.Contains(result.Error, reason) {
			t.Errorf("shellcheck incomplete reason %q is missing from the check error %q", reason, result.Error)
		}
		if !slices.ContainsFunc(result.IncompleteChecks, func(check report.IncompleteCheck) bool {
			return check.Rule == "shellcheck" && check.Reason == reason
		}) {
			t.Errorf("incomplete_checks = %+v, want the shellcheck build error", result.IncompleteChecks)
		}
	})
}

const analyzerCoverageUsesOnlyWorkflow = `on: push
permissions: {}
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
`

const analyzerCoverageShellAndPythonWorkflow = `on: push
permissions: {}
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo $FOO
      - run: print(1)
        shell: python
`

func TestAnalyzerCoverageToolOutcomes(t *testing.T) {
	t.Parallel()
	schema := analyzerCoverageSchema(t)
	root := t.TempDir()
	shellOnly := analyzerCoverageRepository(t, root, "shell-only", analyzerCoverageWorkflow, "")
	usesOnly := analyzerCoverageRepository(t, root, "uses-only", analyzerCoverageUsesOnlyWorkflow, "")
	shellAndPython := analyzerCoverageRepository(t, root, "shell-and-python", analyzerCoverageShellAndPythonWorkflow, "")
	composite := analyzerCoverageRepository(t, root, "composite", strings.Replace(analyzerCoverageUsesOnlyWorkflow, "      - uses: actions/checkout@v6\n", "      - uses: actions/checkout@v6\n      - uses: ./.github/actions/local\n", 1), "")
	if err := os.MkdirAll(filepath.Join(composite, ".github", "actions", "local"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(composite, ".github", "actions", "local", "action.yml"), []byte("name: local\ndescription: local\nruns:\n  using: composite\n  steps:\n    - run: echo $BAR\n      shell: bash\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	clean := analyzerCoverageToolFlag(t, "shellcheck", "TestAnalyzerCoverageCleanShellcheckHelper")
	failingShellcheck := analyzerCoverageToolFlag(t, "shellcheck", "TestAnalyzerCoverageFailingToolHelper")
	active := func(t *testing.T, provider report.ProviderStatus) {
		t.Helper()
		if provider.Inactive != "" || len(provider.Incomplete) != 0 {
			t.Fatalf("%s = %+v, want an active provider", provider.Name, provider)
		}
	}
	failed := func(t *testing.T, result report.CheckResult, provider report.ProviderStatus, reason string) {
		t.Helper()
		if provider.Inactive == "" || !slices.ContainsFunc(provider.Incomplete, func(r string) bool { return strings.Contains(r, reason) }) {
			t.Fatalf("%s = %+v, want inactive with %q", provider.Name, provider, reason)
		}
		if !slices.ContainsFunc(result.IncompleteChecks, func(check report.IncompleteCheck) bool {
			return check.Rule == provider.Name && strings.Contains(check.Reason, reason)
		}) {
			t.Fatalf("incomplete_checks = %+v, want a %s record with %q", result.IncompleteChecks, provider.Name, reason)
		}
	}
	for _, tc := range []struct {
		name   string
		args   []string
		status int
		check  func(*testing.T, report.CheckResult)
	}{
		{"clean shellcheck on scripts", []string{"--no-tool=ruff", clean, shellOnly}, 0, func(t *testing.T, r report.CheckResult) {
			t.Helper()
			active(t, requireToolProvider(t, r, "shellcheck"))
		}},
		{"clean shellcheck without scripts", []string{"--no-tool=ruff", clean, usesOnly}, 0, func(t *testing.T, r report.CheckResult) {
			t.Helper()
			active(t, requireToolProvider(t, r, "shellcheck"))
		}},
		{"clean shellcheck in two batches", []string{"--no-tool=ruff", clean, shellOnly, usesOnly}, 0, func(t *testing.T, r report.CheckResult) {
			t.Helper()
			active(t, requireToolProvider(t, r, "shellcheck"))
			if outcome, _ := ruleOutcomeByName(r, "shellcheck"); outcome.Completed == nil || *outcome.Completed != 2 {
				t.Fatalf("shellcheck rule = %+v, want 2 completed documents", outcome)
			}
		}},
		{"failing shellcheck without scripts", []string{"--no-tool=ruff", failingShellcheck, usesOnly}, 0, func(t *testing.T, r report.CheckResult) {
			t.Helper()
			active(t, requireToolProvider(t, r, "shellcheck"))
		}},
		{"failing shellcheck beside python", []string{"--no-tool=ruff", failingShellcheck, shellAndPython}, 3, func(t *testing.T, r report.CheckResult) {
			t.Helper()
			failed(t, r, requireToolProvider(t, r, "shellcheck"), "exited with status 1")
		}},
		{"rejected ruff command beside shell", []string{analyzerCoverageToolFlag(t, "ruff", "TestAnalyzerCoverageFailingToolHelper"), clean, shellAndPython}, 3, func(t *testing.T, r report.CheckResult) {
			t.Helper()
			failed(t, r, requireToolProvider(t, r, "ruff"), "silent output is not supported")
			active(t, requireToolProvider(t, r, "shellcheck"))
		}},
		{"failing shellcheck in a local composite action", []string{"--no-tool=ruff", failingShellcheck, composite}, 3, func(t *testing.T, r report.CheckResult) {
			t.Helper()
			failed(t, r, requireToolProvider(t, r, "shellcheck"), "exited with status 1")
			for _, document := range []string{filepath.Join(".github", "actions", "local", "action.yml"), filepath.Join(".github", "workflows", "ci.yml")} {
				if !slices.ContainsFunc(r.IncompleteChecks, func(check report.IncompleteCheck) bool {
					return check.Rule == "shellcheck" && strings.HasSuffix(check.Source.Document, document)
				}) {
					t.Errorf("incomplete_checks = %+v, want a shellcheck record for %s", r.IncompleteChecks, document)
				}
			}
		}},
		{"shellcheck with invalid output", []string{"--no-tool=ruff", analyzerCoverageToolFlag(t, "shellcheck", "TestAnalyzerCoverageInvalidOutputToolHelper"), shellOnly}, 3, func(t *testing.T, r report.CheckResult) {
			t.Helper()
			failed(t, r, requireToolProvider(t, r, "shellcheck"), "decode tool output")
		}},
		{"shellcheck with empty output", []string{"--no-tool=ruff", analyzerCoverageToolFlag(t, "shellcheck", "TestAnalyzerCoverageEmptyOutputToolHelper"), shellOnly}, 3, func(t *testing.T, r report.CheckResult) {
			t.Helper()
			failed(t, r, requireToolProvider(t, r, "shellcheck"), "decode tool output")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			status, result, log := runAnalyzerCoverage(t, schema, append([]string{"--json"}, tc.args...)...)
			if status != tc.status {
				t.Fatalf("status = %d, want %d; error=%s stderr=%s", status, tc.status, result.Error, log)
			}
			tc.check(t, result)
		})
	}
	t.Run("clean shellcheck on stdin without scripts", func(t *testing.T) {
		t.Parallel()
		var out, log bytes.Buffer
		command := cli.Command{Stdin: strings.NewReader(analyzerCoverageUsesOnlyWorkflow), Stdout: &out, Stderr: &log, Acquisition: dependencycache.Acquisition{UserCacheDir: t.TempDir()}}
		if status := command.MainContext(t.Context(), []string{"actionlint", "check", "--offline", "--json", "--summary=false", "--no-tool=ruff", clean, "-"}); status != 0 {
			t.Fatalf("status = %d; stderr=%s", status, &log)
		}
		var result report.CheckResult
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		active(t, requireToolProvider(t, result, "shellcheck"))
	})
}

func analyzerCoverageDirectoryWithOnlyGit(t *testing.T) string {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	gitOnly := t.TempDir()
	wrapper, content := filepath.Join(gitOnly, "git"), fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", git)
	if runtime.GOOS == "windows" {
		wrapper, content = filepath.Join(gitOnly, "git.cmd"), fmt.Sprintf("@\"%s\" %%*\r\n", git)
	}
	if err := os.WriteFile(wrapper, []byte(content), 0o700); err != nil {
		t.Fatal(err)
	}
	return gitOnly
}

func TestAnalyzerCoverageReportsExplicitToolMissingFromPath(t *testing.T) {
	schema := analyzerCoverageSchema(t)
	flagged := analyzerCoverageRepository(t, t.TempDir(), "shell-only", analyzerCoverageWorkflow, "")
	t.Setenv("PATH", analyzerCoverageDirectoryWithOnlyGit(t))
	status, result, _ := runAnalyzerCoverage(t, schema, "--json", "--no-tool=ruff", "--tool=shellcheck", flagged)
	if status != 3 {
		t.Fatalf("status = %d, error=%s, want a failed check", status, result.Error)
	}
	shellcheck := requireToolProvider(t, result, "shellcheck")
	if shellcheck.Inactive == "" || !slices.ContainsFunc(shellcheck.Incomplete, func(reason string) bool { return strings.Contains(result.Error, reason) }) {
		t.Fatalf("shellcheck = %+v, want inactive with the check error %q", shellcheck, result.Error)
	}
	if !slices.ContainsFunc(result.IncompleteChecks, func(check report.IncompleteCheck) bool { return check.Rule == "shellcheck" }) {
		t.Fatalf("incomplete_checks = %+v, want a shellcheck record", result.IncompleteChecks)
	}
}

func TestAnalyzerCoverageReportsAutodiscoveredToolsMissingFromPath(t *testing.T) {
	schema := analyzerCoverageSchema(t)
	discovered := analyzerCoverageRepository(t, t.TempDir(), "no-plugins", analyzerCoverageWorkflow, "plugins: []\n")
	t.Setenv("PATH", analyzerCoverageDirectoryWithOnlyGit(t))
	status, result, _ := runAnalyzerCoverage(t, schema, "--json", discovered)
	if status != 0 {
		t.Fatalf("status = %d, error=%s, want a completed check", status, result.Error)
	}
	for _, name := range []string{"ruff", "shellcheck"} {
		provider := requireToolProvider(t, result, name)
		if provider.Inactive == "" || !slices.Contains(provider.Incomplete, "tool was unavailable for this analysis") {
			t.Fatalf("%s = %+v, want unavailable", name, provider)
		}
	}
}
