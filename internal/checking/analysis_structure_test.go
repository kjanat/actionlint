package checking

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/capture"
	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/capturefixture"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
	"actionlint.kjanat.dev/v2/internal/model/calls/invocation"
	"actionlint.kjanat.dev/v2/internal/results/outline"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

func TestEntryFileAnalysisStatusReflectsFailuresAndIncompleteChecks(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	paths := map[string]string{}
	var overlays []capture.Overlay
	for _, name := range []string{"complete.yml", "incomplete-source.yml", "incomplete-entry.yml", "failed.yml", "withheld.yml"} {
		paths[name] = filepath.Join(directory, name)
		overlays = append(overlays, capture.Overlay{Path: paths[name], Content: []byte("on: push\njobs: {}\n# " + name + "\n"), Coordinates: sourcetext.YAML})
	}
	store, err := capture.New(t.Context(), overlays, func(context.Context, string) ([]byte, error) { return nil, os.ErrNotExist })
	if err != nil {
		t.Fatal(err)
	}
	capturefixture.CloseCaptures(t, store)
	file := func(name string, failed, withOutline bool) analyzedFile {
		captured, err := store.Read(t.Context(), paths[name], sourcetext.YAML)
		if err != nil {
			t.Fatal(err)
		}
		analyzed := analyzedFile{captured: captured, source: workspace.InputFile{Path: name}, failed: failed}
		if withOutline {
			analyzed.outline = outline.WorkflowOutline{Path: name}
		}
		return analyzed
	}
	reference := func(analyzed analyzedFile) sourcetext.Reference {
		revision := analyzed.captured.Revision()
		return sourcetext.Reference{Document: revision.Document(), Revision: revision.Digest()}
	}
	result := analysisResult{files: []analyzedFile{
		file("complete.yml", false, true),
		file("incomplete-source.yml", false, true),
		file("incomplete-entry.yml", false, true),
		file("failed.yml", true, true),
		file("withheld.yml", false, false),
	}}
	result.IncompleteChecks = []report.IncompleteCheck{
		{Source: reference(result.files[1]), Rule: "shellcheck", Reason: "tool unavailable"},
		{Source: sourcetext.Reference{Document: filepath.Join(directory, "action.yml")}, Invocation: report.CheckInvocation{Entry: reference(result.files[2]), ID: invocation.ID("a")}, Reason: "source analysis did not complete"},
	}
	structures := &entryDocumentStructuresByPath{}
	call := report.ActionInvocation{Entry: "complete.yml", Outcome: "expanded"}
	structures.record("complete.yml", entryDocumentStructure{actionInvocations: []report.ActionInvocation{call}})
	structures.record("withheld.yml", entryDocumentStructure{actionInvocations: []report.ActionInvocation{{Entry: "withheld.yml", Outcome: "expanded"}}})
	result.recordEntryDocumentStructure(structures)
	want := []report.EntryFileAnalysis{
		{Path: "complete.yml", Status: report.EntryFileAnalysisComplete},
		{Path: "incomplete-source.yml", Status: report.EntryFileAnalysisIncomplete},
		{Path: "incomplete-entry.yml", Status: report.EntryFileAnalysisIncomplete},
		{Path: "failed.yml", Status: report.EntryFileAnalysisFailed},
		{Path: "withheld.yml", Status: report.EntryFileAnalysisFailed},
	}
	if !reflect.DeepEqual(result.EntryFileAnalyses, want) {
		t.Errorf("entry file analyses = %+v, want %+v", result.EntryFileAnalyses, want)
	}
	if !reflect.DeepEqual(result.ActionInvocations, []report.ActionInvocation{call}) {
		t.Errorf("invocations = %+v, want only the call of the published entry", result.ActionInvocations)
	}
}
