package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/integrations/dependencycache"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

func runCheckJSONForCoverage(t *testing.T, workflow string, args ...string) (int, []byte, []byte) {
	t.Helper()
	var out, log bytes.Buffer
	command := Command{
		Stdin:       strings.NewReader(workflow),
		Stdout:      &out,
		Stderr:      &log,
		Acquisition: dependencycache.Acquisition{UserCacheDir: t.TempDir()},
	}
	status := command.MainContext(t.Context(), append(append([]string{"actionlint", "check", "--no-config", "--offline", "--json", "--summary=false"}, args...), "-"))
	return status, out.Bytes(), log.Bytes()
}

func TestCheckJSONReportsProvidersAndRulesThatRan(t *testing.T) {
	t.Parallel()
	status, out, log := runCheckJSONForCoverage(t, "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ok\n", "--no-tool=shellcheck", "--no-tool=ruff")
	var result report.CheckResult
	if err := json.Unmarshal(out, &result); err != nil {
		t.Fatalf("status=%d error=%v stderr=%s stdout=%s", status, err, log, out)
	}
	if status != 1 {
		t.Fatalf("status = %d, want 1; stderr=%s stdout=%s", status, log, out)
	}
	disabled := "disabled by --no-tool or disable-tools"
	wantProviders := []report.ProviderStatus{
		{Kind: report.ToolProvider, Name: "ruff", Inactive: disabled},
		{Kind: report.ToolProvider, Name: "shellcheck", Inactive: disabled},
	}
	if !reflect.DeepEqual(result.Providers, wantProviders) {
		t.Fatalf("providers = %+v, want %+v", result.Providers, wantProviders)
	}
	if !slices.IsSortedFunc(result.RuleOutcomes, func(a, b report.RuleOutcome) int { return strings.Compare(a.Rule, b.Rule) }) {
		t.Fatalf("rules are unsorted: %+v", result.RuleOutcomes)
	}
	var permissions *report.RuleOutcome
	for i, outcome := range result.RuleOutcomes {
		if outcome.Completed == nil || *outcome.Completed != 1 {
			t.Errorf("rule %s completed = %v, want 1 document", outcome.Rule, outcome.Completed)
		}
		switch outcome.Rule {
		case "missing-permissions":
			permissions = &result.RuleOutcomes[i]
		case "shellcheck", "ruff":
			t.Errorf("disabled tool rule %s reported as run", outcome.Rule)
		default:
			if outcome.Collected != 0 || outcome.AddedDuringSuppressionEvaluation != 0 {
				t.Errorf("rule %s = %+v, want no findings", outcome.Rule, outcome)
			}
		}
	}
	if permissions == nil || permissions.Collected != 1 {
		t.Fatalf("missing-permissions outcome = %+v, want 1 collected finding", permissions)
	}
}

func TestCheckJSONRulesIncludeEveryReportedRule(t *testing.T) {
	t.Parallel()
	status, out, log := runCheckJSONForCoverage(t, "on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ok # actionlint:ignore expression\n", "--no-tool=shellcheck", "--no-tool=ruff")
	var result report.CheckResult
	if err := json.Unmarshal(out, &result); err != nil {
		t.Fatalf("status=%d error=%v stderr=%s stdout=%s", status, err, log, out)
	}
	ran := map[string]report.RuleOutcome{}
	for _, outcome := range result.RuleOutcomes {
		ran[outcome.Rule] = outcome
	}
	for _, diagnostic := range result.Diagnostics {
		if _, ok := ran[diagnostic.Rule]; !ok {
			t.Errorf("diagnostic rule %s missing from rules %+v", diagnostic.Rule, result.RuleOutcomes)
		}
	}
	unused, ok := ran["unused-suppression"]
	if !ok || unused.Collected != 0 || unused.AddedDuringSuppressionEvaluation != 1 || unused.Completed != nil {
		t.Fatalf("unused-suppression outcome = %+v, want 1 finding added during suppression evaluation; stdout=%s", unused, out)
	}
}

func TestFailingShellcheckHelper(t *testing.T) {
	t.Parallel()
	if !slices.Contains(os.Args, "--") {
		return
	}
	os.Exit(1)
}

func TestCheckJSONFailureKeepsProvidersAndRules(t *testing.T) {
	t.Parallel()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	failing := fmt.Sprintf(`"%s" -test.run=^TestFailingShellcheckHelper$ --`, filepath.ToSlash(executable))
	status, out, log := runCheckJSONForCoverage(t, "on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo $FOO\n", "--tool=shellcheck="+failing, "--no-tool=ruff")
	if status != 3 {
		t.Fatalf("status = %d, want 3; stderr=%s stdout=%s", status, log, out)
	}
	var result report.CheckResult
	if err := json.Unmarshal(log, &result); err != nil {
		t.Fatalf("error=%v stderr=%s", err, log)
	}
	if result.Error == "" || result.Completed || result.Status != "failure" {
		t.Fatalf("failure result = %s", log)
	}
	shellcheck := slices.IndexFunc(result.Providers, func(p report.ProviderStatus) bool {
		return p.Kind == report.ToolProvider && p.Name == "shellcheck"
	})
	if shellcheck < 0 {
		t.Fatalf("providers = %+v, want the failing shellcheck tool", result.Providers)
	}
	failed := result.Providers[shellcheck]
	if failed.Inactive == "" || !slices.ContainsFunc(failed.Incomplete, func(reason string) bool { return strings.Contains(reason, "exited with status 1") }) {
		t.Errorf("shellcheck provider = %+v, want inactive with the tool error in incomplete", failed)
	}
	if !slices.ContainsFunc(result.IncompleteChecks, func(check report.IncompleteCheck) bool {
		return check.Rule == "shellcheck" && strings.Contains(check.Reason, "exited with status 1")
	}) {
		t.Errorf("incomplete_checks = %+v, want the shellcheck failure", result.IncompleteChecks)
	}
	if !slices.ContainsFunc(result.RuleOutcomes, func(o report.RuleOutcome) bool { return o.Rule == "expression" }) {
		t.Errorf("rules = %+v, want the rules that ran", result.RuleOutcomes)
	}
}
