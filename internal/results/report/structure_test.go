package report_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"actionlint.kjanat.dev/v2/internal/results/report"
)

func TestCheckResultOrdersEntryStructureFromEveryProject(t *testing.T) {
	t.Parallel()
	first, err := report.Merge(
		report.Analysis{
			EntryFileAnalyses: []report.EntryFileAnalysis{{Path: "z/ci.yml", Status: report.EntryFileAnalysisFailed}},
			ActionInvocations: []report.ActionInvocation{{Entry: "z/ci.yml", Outcome: "expanded"}, {Entry: "z/ci.yml", Outcome: "opaque"}},
			RunStepExecutions: []report.RunStepExecution{{Entry: "z/ci.yml", Shell: "pwsh"}, {Entry: "z/ci.yml", Shell: "bash"}},
		},
		report.Analysis{
			EntryFileAnalyses: []report.EntryFileAnalysis{{Path: "a/ci.yml", Status: report.EntryFileAnalysisComplete, ConfigurationSources: []string{"a/.github/actionlint.yaml"}}},
			ActionInvocations: []report.ActionInvocation{{Entry: "a/ci.yml", Outcome: "unavailable", Reason: "not-fetched"}},
			RunStepExecutions: []report.RunStepExecution{{Entry: "a/ci.yml", Shell: "sh"}},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	result := report.FromAnalysis(first)
	wantFiles := []report.EntryFileAnalysis{
		{Path: "a/ci.yml", Status: report.EntryFileAnalysisComplete, ConfigurationSources: []string{"a/.github/actionlint.yaml"}},
		{Path: "z/ci.yml", Status: report.EntryFileAnalysisFailed},
	}
	wantInvocations := []report.ActionInvocation{
		{Entry: "a/ci.yml", Outcome: "unavailable", Reason: "not-fetched"},
		{Entry: "z/ci.yml", Outcome: "expanded"},
		{Entry: "z/ci.yml", Outcome: "opaque"},
	}
	wantRunSteps := []report.RunStepExecution{{Entry: "a/ci.yml", Shell: "sh"}, {Entry: "z/ci.yml", Shell: "pwsh"}, {Entry: "z/ci.yml", Shell: "bash"}}
	if !reflect.DeepEqual(result.Files, wantFiles) || !reflect.DeepEqual(result.Invocations, wantInvocations) || !reflect.DeepEqual(result.RunSteps, wantRunSteps) {
		t.Fatalf("files = %+v\ninvocations = %+v\nrun steps = %+v", result.Files, result.Invocations, result.RunSteps)
	}

	encoded, err := json.Marshal(report.FromAnalysis(report.Analysis{}))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"files", "invocations", "run_steps"} {
		if value, present := fields[name]; present {
			t.Errorf("%s = %s, want field omitted", name, value)
		}
	}
}
