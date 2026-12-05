// Package report carries completed analysis values for application consumers.
package report

//go:generate go run ../../development/generators/analysis-merge -root ../../..

import (
	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/input/configuration/configreport"
	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/model/calls/invocation"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/model/runners/runnerapi"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/outline"
)

// Analysis is the completed or partial result of an analysis session.
type Analysis struct {
	IncompleteChecks []IncompleteCheck             `merge:"append"`
	ActionMetadata   []actions.Coverage            `merge:"append"`
	RunnerResults    []runnerapi.Report            `merge:"append"`
	FileCount        int                           `merge:"sum"`
	Diagnostics      []results.PublishedDiagnostic `merge:"append"`
	// Keys are captured aliases; values and byte slices belong to this result.
	CapturedSources map[string]CapturedSource `merge:"captured"`
	Documents       outline.Outlines          `merge:"append"`
	Configurations  []configreport.Report     `merge:"append"`
	Inputs          []string                  `merge:"append"`
	Rules           []rule.Descriptor         `merge:"rules"`
	LintedFiles     []LintedFile              `merge:"append"`
	// CollectedByRule counts, per rule that ran, the findings collected before
	// inline suppressions, rule levels and ignore settings were applied.
	CollectedByRule                                []RuleCollection   `merge:"append"`
	FindingsAddedDuringSuppressionEvaluationByRule []RuleFindingCount `merge:"append"`
	// InlineSuppressions lists the rules that inline directives in analyzed
	// sources name, whether or not a finding matched them.
	InlineSuppressions   []InlineSuppression        `merge:"append"`
	configuredIgnores    []ConfiguredIgnoreEvidence `merge:"append"`
	Providers            []ProviderStatus           `merge:"append"`
	RuleSelections       []RuleSelection            `merge:"append"`
	ExperimentalSettings []ExperimentalSetting      `merge:"append"`
	EntryFileAnalyses    []EntryFileAnalysis        `merge:"append"`
	ActionInvocations    []ActionInvocation         `merge:"append"`
	RunStepExecutions    []RunStepExecution         `merge:"append"`
}

// LintedFile identifies one entry document by its selected path and the
// lowercase hexadecimal SHA-256 digest of the content analyzed.
type LintedFile struct {
	Path   string
	Digest string
}

type RuleCollection struct {
	Rule      string
	Findings  int
	Completed int
}

type RuleFindingCount struct {
	Rule     string
	Findings int
}

// InlineSuppression is one rule named by an inline suppression directive.
type InlineSuppression struct {
	Path string
	Line int
	Rule string
}

type ProviderKind string

const (
	PluginProvider ProviderKind = "plugin"
	ToolProvider   ProviderKind = "tool"
)

// ProviderStatus records whether one plugin or tool provider took part in an
// analysis. Version and Digest identify a registry release or artifact when
// known. OnDemand marks a plugin loaded only when a script needs it.
type ProviderStatus struct {
	Kind       ProviderKind `json:"kind"`
	Name       string       `json:"name"`
	Version    string       `json:"version,omitempty"`
	Digest     string       `json:"digest,omitempty"`
	OnDemand   bool         `json:"on_demand,omitempty"`
	Inactive   string       `json:"inactive,omitempty"`
	Incomplete []string     `json:"incomplete,omitempty"`
}

// IncompleteCheck identifies work that could not finish for a captured source.
// Invocation identifies the call when known. An empty Rule means the source's
// analysis was interrupted before individual rules' completion was established.
type IncompleteCheck struct {
	Source     sourcetext.Reference `json:"source"`
	Invocation CheckInvocation      `json:"invocation,omitzero"`
	Rule       string               `json:"rule,omitempty"`
	Reason     string               `json:"reason"`
}

// CheckInvocation identifies one call within a captured entry revision.
type CheckInvocation struct {
	Entry sourcetext.Reference `json:"entry"`
	ID    invocation.ID        `json:"id"`
}

type CapturedSource struct {
	Revision             sourcetext.Revision
	Coordinates          sourcetext.Coordinates
	CoordinatesAvailable bool
	Content              []byte
}

type RuleSelection struct {
	Rule     string
	Maturity string
	Level    string
	Source   string
}

type ExperimentalSetting struct {
	Value      bool
	Configured bool
}

func CompareExperimentalSettings(a, b ExperimentalSetting) int {
	rank := func(setting ExperimentalSetting) int {
		switch {
		case !setting.Configured:
			return 0
		case !setting.Value:
			return 1
		default:
			return 2
		}
	}
	return rank(a) - rank(b)
}
