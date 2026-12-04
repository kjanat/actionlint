package report

import (
	"cmp"
	"slices"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/results"
)

type ConfiguredIgnoreLocation struct {
	File     string
	Position sourcetext.Position
}

type ConfiguredIgnoreEvidence interface {
	configuredIgnoreEvidence()
}

// ConfiguredIgnoreCheckFailureError carries audit evidence when a check has no analysis.
type ConfiguredIgnoreCheckFailureError struct {
	Err      error
	Evidence []ConfiguredIgnoreEvidence
}

func (e *ConfiguredIgnoreCheckFailureError) Error() string { return e.Err.Error() }
func (e *ConfiguredIgnoreCheckFailureError) Unwrap() error { return e.Err }

type (
	UsedConfiguredIgnore         ConfiguredIgnoreLocation
	UncheckedConfiguredIgnore    ConfiguredIgnoreLocation
	UnknownConfiguredIgnoreScope struct{}
)

type UnusedConfiguredIgnore struct {
	Location   ConfiguredIgnoreLocation
	Diagnostic results.PublishedDiagnostic
}

func (UsedConfiguredIgnore) configuredIgnoreEvidence()         {}
func (UncheckedConfiguredIgnore) configuredIgnoreEvidence()    {}
func (UnusedConfiguredIgnore) configuredIgnoreEvidence()       {}
func (UnknownConfiguredIgnoreScope) configuredIgnoreEvidence() {}

func (a *Analysis) RecordConfiguredIgnores(evidence []ConfiguredIgnoreEvidence) {
	if len(evidence) == 0 {
		return
	}
	a.configuredIgnores = append(a.configuredIgnores, evidence...)
	a.projectConfiguredIgnores()
}

// RecordUnmergedConfiguredIgnores retains blockers from an analysis that could
// not be merged. Its unused candidates cannot establish coverage.
func (a *Analysis) RecordUnmergedConfiguredIgnores(part Analysis) {
	evidence := make([]ConfiguredIgnoreEvidence, 0, len(part.configuredIgnores))
	for _, item := range part.configuredIgnores {
		if candidate, ok := item.(UnusedConfiguredIgnore); ok {
			item = UncheckedConfiguredIgnore(candidate.Location)
		}
		evidence = append(evidence, item)
	}
	a.RecordConfiguredIgnores(evidence)
}

func (a *Analysis) projectConfiguredIgnores() {
	if len(a.configuredIgnores) == 0 {
		return
	}
	blocked := make(map[ConfiguredIgnoreLocation]bool)
	candidates := make(map[ConfiguredIgnoreLocation]results.PublishedDiagnostic)
	for _, evidence := range a.configuredIgnores {
		switch evidence := evidence.(type) {
		case UnknownConfiguredIgnoreScope:
			a.Diagnostics = slices.DeleteFunc(a.Diagnostics, func(d results.PublishedDiagnostic) bool { return d.ConfiguredIgnoreNotice })
			return
		case UsedConfiguredIgnore:
			blocked[ConfiguredIgnoreLocation(evidence)] = true
		case UncheckedConfiguredIgnore:
			blocked[ConfiguredIgnoreLocation(evidence)] = true
		case UnusedConfiguredIgnore:
			previous, exists := candidates[evidence.Location]
			if !exists || evidence.Diagnostic.Severity.Rank() > previous.Severity.Rank() {
				candidates[evidence.Location] = evidence.Diagnostic
			}
		}
	}
	var diagnostics []results.PublishedDiagnostic
	for location, diagnostic := range candidates {
		if !blocked[location] {
			diagnostic.ConfiguredIgnoreNotice = true
			diagnostics = append(diagnostics, diagnostic)
		}
	}
	slices.SortFunc(diagnostics, func(a, b results.PublishedDiagnostic) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Start.Line, b.Start.Line), cmp.Compare(a.Start.Column, b.Start.Column))
	})
	a.Diagnostics = slices.DeleteFunc(a.Diagnostics, func(d results.PublishedDiagnostic) bool { return d.ConfiguredIgnoreNotice })
	a.Diagnostics = append(a.Diagnostics, diagnostics...)
}
