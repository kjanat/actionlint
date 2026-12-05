package outline_test

import (
	"reflect"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/outline"
)

func TestDiagnosticCountsFollowReferenceAddressOwnership(t *testing.T) {
	t.Parallel()
	diagnostic := func(path, address string) results.Diagnostic {
		return results.Diagnostic{Path: path, Reference: &sourcetext.Reference{Address: address}}
	}
	diagnostics := []results.Diagnostic{
		diagnostic("ci.yml", "$"),
		diagnostic("ci.yml", `jobs["build"]`),
		diagnostic("ci.yml", `jobs["build"].steps[1]`),
		diagnostic("ci.yml", `jobs["build"].steps[1].parallel[0]`),
		diagnostic("ci.yml", `jobs["build"].steps[10]`),
		{Path: "ci.yml"},
		diagnostic("action.yml", "runs.steps[0]"),
		diagnostic("other.yml", `jobs["build"]`),
	}
	documents := outline.Outlines{
		outline.WorkflowOutline{Path: "ci.yml", Jobs: []outline.JobOutline{
			{ID: "Build", Steps: []outline.StepOutline{
				{Kind: "run"},
				{Kind: "parallel", Steps: []outline.StepOutline{{Kind: "run"}, {Kind: "run"}}},
			}},
			{ID: "test", Steps: []outline.StepOutline{{Kind: "run"}}},
		}},
		outline.Action{Path: "action.yml", Runs: outline.CompositeRuns{Steps: []outline.StepOutline{{Kind: "run"}, {Kind: "uses"}}}},
		outline.Action{Path: "remote.yml", Runs: outline.JavaScriptRuns{Using: "node24"}},
	}
	counted := documents.WithDiagnosticCounts(diagnostics)
	want := outline.Outlines{
		outline.WorkflowOutline{Path: "ci.yml", DiagnosticCount: 6, Jobs: []outline.JobOutline{
			{ID: "Build", DiagnosticCount: 4, Steps: []outline.StepOutline{
				{Kind: "run"},
				{Kind: "parallel", DiagnosticCount: 2, Steps: []outline.StepOutline{{Kind: "run", DiagnosticCount: 1}, {Kind: "run"}}},
			}},
			{ID: "test", Steps: []outline.StepOutline{{Kind: "run"}}},
		}},
		outline.Action{Path: "action.yml", DiagnosticCount: 1, Runs: outline.CompositeRuns{Steps: []outline.StepOutline{{Kind: "run", DiagnosticCount: 1}, {Kind: "uses"}}}},
		outline.Action{Path: "remote.yml", Runs: outline.JavaScriptRuns{Using: "node24"}},
	}
	if !reflect.DeepEqual(counted, want) {
		t.Errorf("counted outlines = %+v\nwant %+v", counted, want)
	}
	if documents[0].(outline.WorkflowOutline).Jobs[0].DiagnosticCount != 0 {
		t.Error("counting changed the outlines it read")
	}
	if outline.Outlines(nil).WithDiagnosticCounts(diagnostics) != nil {
		t.Error("counting created outlines for a result without documents")
	}
}
