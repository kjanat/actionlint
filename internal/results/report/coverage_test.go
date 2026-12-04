package report_test

import (
	"encoding/json"
	"testing"

	"actionlint.kjanat.dev/v2/internal/results/report"
)

func TestCheckResultReportsProvidersAndRuleCollectionsFromEveryProject(t *testing.T) {
	t.Parallel()
	shellcheck := report.ProviderStatus{Kind: report.ToolProvider, Name: "shellcheck"}
	plugin := report.ProviderStatus{Kind: report.PluginProvider, Name: "github.com/kjanat/actionlint-plugin-ruff", Version: "v0.4.0", Digest: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", OnDemand: true}
	ruff := report.ProviderStatus{Kind: report.ToolProvider, Name: "ruff", Inactive: "disabled in configuration", Incomplete: []string{"tool unavailable"}}
	analysis := report.Analysis{
		Providers: []report.ProviderStatus{shellcheck, ruff, plugin, shellcheck},
		CollectedByRule: []report.RuleCollection{
			{Rule: "shellcheck", Findings: 2, Completed: 1},
			{Rule: "missing-permissions", Findings: 1, Completed: 1},
			{Rule: "shellcheck", Findings: 0, Completed: 3},
		},
	}
	result := report.FromAnalysis(analysis)
	got, err := json.Marshal(struct {
		Providers []report.ProviderStatus `json:"providers"`
		Rules     []report.RuleCollection `json:"rules"`
	}{result.Providers, result.RuleCollections})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"providers":[` +
		`{"kind":"plugin","name":"github.com/kjanat/actionlint-plugin-ruff","version":"v0.4.0","digest":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","on_demand":true},` +
		`{"kind":"tool","name":"ruff","inactive":"disabled in configuration","incomplete":["tool unavailable"]},` +
		`{"kind":"tool","name":"shellcheck"}],` +
		`"rules":[{"rule":"missing-permissions","collected":1,"completed":1},{"rule":"shellcheck","collected":2,"completed":4}]}`
	if string(got) != want {
		t.Fatalf("coverage JSON = %s\nwant %s", got, want)
	}
}

func TestCheckResultOmitsCoverageWhenAnalysisRecordedNone(t *testing.T) {
	t.Parallel()
	got, err := json.Marshal(report.FromAnalysis(report.Analysis{}))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(got, &fields); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"providers", "rules"} {
		if value, present := fields[name]; present {
			t.Errorf("%s = %s, want field omitted", name, value)
		}
	}
}
