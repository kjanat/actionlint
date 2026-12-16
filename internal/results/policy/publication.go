package policy

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/model/workflows/facts"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/finding"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

// Batch Sources and References must contain only sources accepted by final
// capture validation.
type Batch struct {
	Processor              Processor
	Policy                 DocumentInputs
	Project, InputPath     string
	Source                 sourcetext.Revision
	Action                 bool
	Findings               []*finding.Finding
	Sources                map[string][]byte
	References             map[string]facts.SourceIndex
	EntryAliases           []string
	ConfiguredIgnoreFiles  ConfiguredIgnoreInventory
	ConfiguredIgnoreConfig *configuration.Config
	RulesRun               []rule.Descriptor
}

// Publication lists each rule named in an inline directive once in
// InlineSuppressions, in path, line and rule order.
type Publication struct {
	Diagnostics        []results.PublishedDiagnostic
	Findings           [][]*finding.Finding
	IncompleteChecks   []report.IncompleteCheck
	InlineSuppressions []report.InlineSuppression
	ConfiguredIgnores  []report.ConfiguredIgnoreEvidence

	AddedDuringSuppressionEvaluationByRule map[string]int
}

type obligation struct{ domain, identity string }

type evaluatedBatch struct{ Batch }

// Publish does not change the input findings.
func Publish(batches []Batch, incomplete []report.IncompleteCheck) (Publication, error) {
	incomplete = slices.Clone(incomplete)
	files := make([]evaluatedBatch, len(batches))
	authority := make(map[*finding.Finding]obligation)
	usage := suppressionUses{}
	configuredUses := make(map[report.ConfiguredIgnoreLocation]struct{})
	sourceCopies := sourceCopies{}
	records := finding.NewCopier()
	declared := make(map[report.InlineSuppression]struct{})
	suppressedAtSomeCallingSite := findingsSuppressedAtSomeCallingSite{manifestFindings: make(map[manifestFindingLocation]bool)}
	failedSources := make(map[checkRevision]bool)
	for _, check := range incomplete {
		if check.Rule == "" {
			failedSources[checkRevision{check.Source.Document, check.Source.Revision}] = true
		}
	}
	markIncomplete := func(batch Batch) {
		observe := func(ref sourcetext.Reference) {
			key := checkRevision{ref.Document, ref.Revision}
			if ref.Document != "" && ref.Revision != "" && !failedSources[key] {
				failedSources[key] = true
				incomplete = append(incomplete, report.IncompleteCheck{Source: ref, Reason: "policy evaluation failed"})
			}
		}
		if batch.Source.Valid() {
			observe(sourcetext.Reference{Document: batch.Source.Document(), Revision: batch.Source.Digest()})
		}
		for _, path := range slices.Sorted(maps.Keys(batch.References)) {
			observe(batch.References[path].Document)
		}
	}
	var resultErr error
	for i, batch := range batches {
		files[i].Batch = batch
		files[i].Findings = nil
		if batch.Policy.Scope == nil || batch.Policy.Bindings == nil {
			if len(batch.Findings) != 0 {
				resultErr = errors.Join(resultErr, fmt.Errorf("analysis %q has no prepared publication policy", batch.InputPath))
				markIncomplete(batch)
			}
			continue
		}
		input := make([]*finding.Finding, len(batch.Findings))
		for j, finding := range batch.Findings {
			input[j] = records.Clone(finding)
		}
		p := batch.Policy
		if p.Content != nil {
			p.Content = sourceCopies.of(p.Content)
		}
		p.usedSuppression = func(path string, position sourcetext.Position, rule string) {
			if index, ok := batch.References[path]; ok {
				usage.observe(index.Document, position, rule)
			}
		}
		p.declaredSuppression = func(path string, position sourcetext.Position, rule string) {
			declared[report.InlineSuppression{Path: path, Line: position.Line, Rule: rule}] = struct{}{}
		}
		p.configuredUses = configuredUses
		sources := maps.Clone(batch.Sources)
		if sources == nil {
			sources = make(map[string][]byte)
		}
		for path, content := range sources {
			if content != nil {
				sources[path] = sourceCopies.of(content)
			}
		}
		findings, err := batch.Processor.evaluate(p, input, sources, authority)
		if err != nil {
			resultErr = errors.Join(resultErr, err)
			markIncomplete(batch)
			continue
		}
		for _, evaluated := range input {
			if identity := evaluated.MetadataIdentity; identity != nil && identity.Suppressed {
				suppressedAtSomeCallingSite.manifestFindings[manifestFindingLocation{batch.Project, evaluated.Rule, identity.Key}] = true
			}
		}
		InferReferences(findings, p.ConfigPath, batch.References, batch.EntryAliases...)
		files[i].Policy = p
		files[i].Findings = findings
	}
	incomplete = append(incomplete, configuredInventoryFailures(files)...)
	usage.discardUnproven(files, incomplete)
	addUnusedSuppressionFixes(files)
	result := Publication{Diagnostics: retain(files, authority, suppressedAtSomeCallingSite), Findings: make([][]*finding.Finding, len(files)), IncompleteChecks: incomplete, InlineSuppressions: slices.SortedFunc(maps.Keys(declared), compareInlineSuppressions), AddedDuringSuppressionEvaluationByRule: map[string]int{}}
	result.ConfiguredIgnores = configuredIgnoreEvidence(files, incomplete, configuredUses)
	for i, file := range files {
		result.Findings[i] = file.Findings
		for _, item := range file.Findings {
			if item.AddedDuringSuppressionEvaluation {
				result.AddedDuringSuppressionEvaluationByRule[item.Rule]++
			}
		}
	}
	return result, resultErr
}

func compareInlineSuppressions(a, b report.InlineSuppression) int {
	return cmp.Or(strings.Compare(a.Path, b.Path), cmp.Compare(a.Line, b.Line), strings.Compare(a.Rule, b.Rule))
}
