package checking

import (
	"sync"

	"actionlint.kjanat.dev/v2/internal/base/displaypath"
	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/executor/composites"
	"actionlint.kjanat.dev/v2/internal/model/calls/invocation"
	"actionlint.kjanat.dev/v2/internal/model/scripts"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

type entryDocumentStructure struct {
	actionInvocations []report.ActionInvocation
	runStepExecutions []report.RunStepExecution
}

type entryDocumentStructuresByPath struct {
	mu     sync.Mutex
	byPath map[string]entryDocumentStructure
}

func (s *entryDocumentStructuresByPath) record(path string, structure entryDocumentStructure) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byPath == nil {
		s.byPath = make(map[string]entryDocumentStructure)
	}
	s.byPath[path] = structure
}

func (s *entryDocumentStructuresByPath) lookup(path string) entryDocumentStructure {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byPath[path]
}

func entryDocumentStructureFromComposition(entry, canonicalWorkingDir, workspaceRoot string, composition composites.Composition) entryDocumentStructure {
	graph := composition.Invocations
	if !graph.Has(graph.RootID()) {
		return entryDocumentStructure{}
	}
	location := func(reference sourcetext.Reference, start *sourcetext.Position) report.SourceLocation {
		path := displaypath.FromDirectory(canonicalWorkingDir, reference.Document)
		if reference.Document == graph.Entry().Reference.Document {
			path = entry
		}
		return report.SourceLocation{Path: path, Address: reference.Address, Start: start}
	}
	var structure entryDocumentStructure
	for _, call := range graph.Calls() {
		var start *sourcetext.Position
		if facts, present := call.Facts(); present && facts.Step.Line > 0 {
			start = new(facts.Step)
		}
		record := report.ActionInvocation{
			Entry: entry, ID: call.ID(), Site: location(call.Site(), start), Uses: call.Uses(),
			Outcome: call.Outcome.Kind().String(), Reason: string(call.Outcome.Reason()),
		}
		if parent := call.Parent(); parent != graph.RootID() {
			record.Parent = parent
		}
		if target, expanded := call.Outcome.Target(); expanded {
			record.Target = new(location(target, nil))
		}
		structure.actionInvocations = append(structure.actionInvocations, record)
	}
	type resolvedRunStep struct {
		execution *scripts.Execution
		start     *sourcetext.Position
	}
	resolved := make(map[invocation.ID]resolvedRunStep)
	for _, unit := range composition.Batch.Scripts {
		if unit.Execution == nil {
			continue
		}
		step := resolvedRunStep{execution: unit.Execution}
		if unit.Site != nil && unit.Site.Step != nil {
			step.start = new(*unit.Site.Step)
		}
		resolved[unit.Occurrence] = step
	}
	for _, script := range graph.Scripts() {
		step, present := resolved[script.ID]
		if script.Kind != invocation.ScriptRun || !present {
			continue
		}
		record := report.RunStepExecution{
			Entry: entry, Step: location(script.Declaration, step.start),
			Shell: step.execution.Shell.Name, ImplicitShell: step.execution.Shell.Implicit,
		}
		if script.Owner != graph.RootID() {
			record.Invocation = script.Owner
		}
		if step.execution.DirectoryKnown {
			record.WorkingDirectory = displaypath.FromDirectory(workspaceRoot, step.execution.Directory)
		}
		structure.runStepExecutions = append(structure.runStepExecutions, record)
	}
	return structure
}

func (r *analysisResult) recordEntryDocumentStructure(structures *entryDocumentStructuresByPath) {
	type sourceRevision struct{ document, revision string }
	incomplete := map[sourceRevision]bool{}
	for _, check := range r.IncompleteChecks {
		for _, source := range []sourcetext.Reference{check.Source, check.Invocation.Entry} {
			if source.Document != "" {
				incomplete[sourceRevision{source.Document, source.Revision}] = true
			}
		}
	}
	for _, file := range r.files {
		analysis := report.EntryFileAnalysis{Path: file.source.Path, Status: report.EntryFileAnalysisComplete}
		revision := file.captured.Revision()
		switch {
		case file.failed || file.outline == nil || !revision.Valid():
			analysis.Status = report.EntryFileAnalysisFailed
		case incomplete[sourceRevision{revision.Document(), revision.Digest()}]:
			analysis.Status = report.EntryFileAnalysisIncomplete
		}
		provenance := file.source.ConfigProvenance
		sources := provenance.Sources()
		if len(sources) == 0 && provenance.Path() != "" {
			sources = []string{provenance.Path()}
		}
		for _, source := range sources {
			analysis.ConfigurationSources = append(analysis.ConfigurationSources, source)
		}
		r.EntryFileAnalyses = append(r.EntryFileAnalyses, analysis)
		if file.outline == nil {
			continue
		}
		structure := structures.lookup(file.source.Path)
		r.ActionInvocations = append(r.ActionInvocations, structure.actionInvocations...)
		r.RunStepExecutions = append(r.RunStepExecutions, structure.runStepExecutions...)
	}
}
