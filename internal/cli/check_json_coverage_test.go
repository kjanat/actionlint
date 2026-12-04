package cli

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/integrations/dependencycache"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

func TestCheckJSONReportsProvidersAndRulesThatRan(t *testing.T) {
	t.Parallel()
	var out, log bytes.Buffer
	command := Command{
		Stdin:       strings.NewReader("on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ok\n"),
		Stdout:      &out,
		Stderr:      &log,
		Acquisition: dependencycache.Acquisition{UserCacheDir: t.TempDir()},
	}
	status := command.MainContext(t.Context(), []string{"actionlint", "check", "--no-config", "--offline", "--no-tool=shellcheck", "--no-tool=ruff", "--json", "--summary=false", "-"})
	var result report.CheckResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("status=%d error=%v stderr=%s stdout=%s", status, err, &log, &out)
	}
	if status != 1 {
		t.Fatalf("status = %d, want 1; stderr=%s stdout=%s", status, &log, &out)
	}
	disabled := "disabled by --no-tool or disable-tools"
	wantProviders := []report.ProviderStatus{
		{Kind: report.ToolProvider, Name: "ruff", Inactive: disabled},
		{Kind: report.ToolProvider, Name: "shellcheck", Inactive: disabled},
	}
	if !slices.EqualFunc(result.Providers, wantProviders, func(a, b report.ProviderStatus) bool {
		return a.Kind == b.Kind && a.Name == b.Name && a.Inactive == b.Inactive && a.Version == b.Version &&
			a.Digest == b.Digest && a.OnDemand == b.OnDemand && slices.Equal(a.Incomplete, b.Incomplete)
	}) {
		t.Fatalf("providers = %+v, want %+v", result.Providers, wantProviders)
	}
	if !slices.IsSortedFunc(result.RuleCollections, func(a, b report.RuleCollection) int { return strings.Compare(a.Rule, b.Rule) }) {
		t.Fatalf("rules are unsorted: %+v", result.RuleCollections)
	}
	var permissions *report.RuleCollection
	for i, collection := range result.RuleCollections {
		if collection.Completed != 1 {
			t.Errorf("rule %s completed on %d documents, want 1", collection.Rule, collection.Completed)
		}
		switch collection.Rule {
		case "missing-permissions":
			permissions = &result.RuleCollections[i]
		case "shellcheck", "ruff":
			t.Errorf("disabled tool rule %s reported as run", collection.Rule)
		default:
			if collection.Findings != 0 {
				t.Errorf("rule %s collected %d findings, want 0", collection.Rule, collection.Findings)
			}
		}
	}
	if permissions == nil || permissions.Findings != 1 {
		t.Fatalf("missing-permissions collection = %+v, want 1 collected finding", permissions)
	}
}
