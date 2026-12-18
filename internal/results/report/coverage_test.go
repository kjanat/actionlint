package report_test

import (
	"encoding/json"
	"testing"

	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

func TestCheckResultReportsProvidersAndRuleOutcomesFromEveryProject(t *testing.T) {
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
		FindingsAddedDuringSuppressionEvaluationByRule: []report.RuleFindingCount{
			{Rule: "unused-suppression", Findings: 1},
			{Rule: "unused-suppression", Findings: 2},
		},
	}
	result := report.FromAnalysis(analysis)
	got, err := json.Marshal(struct {
		Providers []report.ProviderStatus `json:"providers"`
		Rules     []report.RuleOutcome    `json:"rules"`
	}{result.Providers, result.RuleOutcomes})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"providers":[` +
		`{"kind":"plugin","name":"github.com/kjanat/actionlint-plugin-ruff","version":"v0.4.0","digest":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","on_demand":true},` +
		`{"kind":"tool","name":"ruff","inactive":"disabled in configuration","incomplete":["tool unavailable"]},` +
		`{"kind":"tool","name":"shellcheck"}],` +
		`"rules":[{"rule":"missing-permissions","collected":1,"completed":1},{"rule":"shellcheck","collected":2,"completed":4},` +
		`{"rule":"unused-suppression","collected":0,"added_during_suppression_evaluation":3}]}`
	if string(got) != want {
		t.Fatalf("coverage JSON = %s\nwant %s", got, want)
	}
}

func TestRuleOutcomesCountConfiguredIgnoreNotices(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		added []report.RuleFindingCount
		want  string
	}{
		{"notices only", nil, `[{"rule":"unused-suppression","collected":0,"added_during_suppression_evaluation":2}]`},
		{"notices and inline findings", []report.RuleFindingCount{{Rule: "unused-suppression", Findings: 1}}, `[{"rule":"unused-suppression","collected":0,"added_during_suppression_evaluation":3}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			notice := results.PublishedDiagnostic{Rule: "unused-suppression", ConfiguredIgnoreNotice: true}
			analysis := report.Analysis{
				FindingsAddedDuringSuppressionEvaluationByRule: tc.added,
				Diagnostics: []results.PublishedDiagnostic{notice, {Rule: "unused-suppression"}, notice},
			}
			got, err := json.Marshal(report.FromAnalysis(analysis).RuleOutcomes)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Fatalf("rules = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestProviderStatusesMergeIndependentlyOfBatchOrder(t *testing.T) {
	t.Parallel()
	older := report.ProviderStatus{Kind: report.PluginProvider, Name: "github.com/kjanat/actionlint-plugin-shellcheck", Version: "v0.3.0", Digest: "1111111111111111111111111111111111111111111111111111111111111111"}
	newer := report.ProviderStatus{Kind: report.PluginProvider, Name: "github.com/kjanat/actionlint-plugin-shellcheck", Version: "v0.3.1", Digest: "2222222222222222222222222222222222222222222222222222222222222222"}
	lazy := older
	lazy.OnDemand = true
	unfinished := report.ProviderStatus{Kind: report.ToolProvider, Name: "shellcheck", Incomplete: []string{"tool unavailable"}}
	finished := report.ProviderStatus{Kind: report.ToolProvider, Name: "shellcheck"}
	var want []byte
	for _, order := range [][]report.ProviderStatus{
		{older, newer, older, unfinished, finished, lazy},
		{newer, older, lazy, finished, unfinished, older},
		{lazy, finished, older, newer, unfinished, newer},
	} {
		got, err := json.Marshal((&report.Analysis{Providers: order}).ProviderStatusesMergedAcrossBatches())
		if err != nil {
			t.Fatal(err)
		}
		if want == nil {
			want = got
			continue
		}
		if string(got) != string(want) {
			t.Fatalf("providers depend on batch order:\n%s\n%s", got, want)
		}
	}
	var statuses []report.ProviderStatus
	if err := json.Unmarshal(want, &statuses); err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 5 {
		t.Fatalf("providers = %s, want 5 distinct states", want)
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
