package report

import (
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/model/calls/invocation"
)

type EntryFileAnalysisStatus string

const (
	EntryFileAnalysisComplete   EntryFileAnalysisStatus = "complete"
	EntryFileAnalysisIncomplete EntryFileAnalysisStatus = "incomplete"
	EntryFileAnalysisFailed     EntryFileAnalysisStatus = "failed"
)

type EntryFileAnalysis struct {
	Path                 string                  `json:"path"`
	Status               EntryFileAnalysisStatus `json:"analysis"`
	ConfigurationSources []string                `json:"configuration,omitempty"`
}

type SourceLocation struct {
	Path    string               `json:"path"`
	Address string               `json:"address"`
	Start   *sourcetext.Position `json:"start,omitempty"`
}

type ActionInvocation struct {
	Entry   string          `json:"entry"`
	ID      invocation.ID   `json:"id"`
	Parent  invocation.ID   `json:"parent,omitempty"`
	Site    SourceLocation  `json:"site"`
	Uses    string          `json:"uses,omitempty"`
	Outcome string          `json:"outcome"`
	Reason  string          `json:"reason,omitempty"`
	Target  *SourceLocation `json:"target,omitempty"`
}

type RunStepExecution struct {
	Entry            string         `json:"entry"`
	Invocation       invocation.ID  `json:"invocation,omitempty"`
	Step             SourceLocation `json:"step"`
	Shell            string         `json:"shell,omitempty"`
	ImplicitShell    bool           `json:"implicit_shell,omitempty"`
	WorkingDirectory string         `json:"working_directory,omitempty"`
}

func (a *Analysis) EntryFileAnalysesSortedByPath() []EntryFileAnalysis {
	files := slices.Clone(a.EntryFileAnalyses)
	slices.SortStableFunc(files, func(x, y EntryFileAnalysis) int { return strings.Compare(x.Path, y.Path) })
	return files
}

func (a *Analysis) ActionInvocationsSortedByEntry() []ActionInvocation {
	invocations := slices.Clone(a.ActionInvocations)
	slices.SortStableFunc(invocations, func(x, y ActionInvocation) int { return strings.Compare(x.Entry, y.Entry) })
	return invocations
}

func (a *Analysis) RunStepExecutionsSortedByEntry() []RunStepExecution {
	executions := slices.Clone(a.RunStepExecutions)
	slices.SortStableFunc(executions, func(x, y RunStepExecution) int { return strings.Compare(x.Entry, y.Entry) })
	return executions
}
