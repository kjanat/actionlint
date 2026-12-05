package cli_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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
		if index < 0 || result.Providers[index].Inactive == "" {
			t.Fatalf("providers = %+v, want shellcheck inactive", result.Providers)
		}
	})
}
