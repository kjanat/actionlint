package expressions

import (
	"cmp"
	"slices"

	"actionlint.kjanat.dev/v2/internal/checking/workflowvisit"
	"actionlint.kjanat.dev/v2/internal/input/references/reusableworkflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"
	"actionlint.kjanat.dev/v2/internal/results/finding"
)

type findingIdentity struct{ rule, code string }

// GitHub checks the syntax, the named values and the function calls of each expression when it
// loads a workflow file. A workflow that calls the file fails to load too (run 49750411848).
var findingsGitHubRejectsAtLoad = map[findingIdentity]bool{
	{"expression-syntax", "invalid-syntax"}:          true,
	{"expression-reference", "unknown-variable"}:     true,
	{"expression-reference", "unknown-function"}:     true,
	{"context-availability", "unavailable-context"}:  true,
	{"context-availability", "unavailable-function"}: true,
	{"expression-call", "missing-call"}:              true,
	{"expression-call", "argument-count"}:            true,
}

// FirstLoadRejection is the [reusableworkflows.LoadCheck] of the expressions in a workflow file.
func FirstLoadRejection(content []byte) (reusableworkflows.LoadRejection, bool) {
	workflow, _ := parser.ParseWorkflow(content)
	if workflow == nil {
		return reusableworkflows.LoadRejection{}, false
	}
	visitor := NewVisitor(Dependencies{}, Options{})
	bound := workflows.Bind("called-workflow", string(content), workflow, false, "").Workflow()
	if err := workflowvisit.Visit(bound, workflowvisit.Options{Passes: []workflowvisit.Pass{visitor}}); err != nil {
		return reusableworkflows.LoadRejection{}, false
	}
	rejected := slices.DeleteFunc(visitor.Findings(), func(f *finding.Finding) bool {
		return !findingsGitHubRejectsAtLoad[findingIdentity{f.Rule, f.Code}]
	})
	if len(rejected) == 0 {
		return reusableworkflows.LoadRejection{}, false
	}
	first := slices.MinFunc(rejected, func(a, b *finding.Finding) int {
		return cmp.Or(cmp.Compare(a.Start.Line, b.Start.Line), cmp.Compare(a.Start.Column, b.Start.Column))
	})
	return reusableworkflows.LoadRejection{Line: first.Start.Line, Column: first.Start.Column, Message: first.Message}, true
}
