package expressions

import (
	"cmp"
	"fmt"
	"slices"

	"actionlint.kjanat.dev/v2/internal/checking/workflowvisit"
	"actionlint.kjanat.dev/v2/internal/input/references/reusableworkflows"
	"actionlint.kjanat.dev/v2/internal/model/contexts/events"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"
)

type findingIdentity struct{ rule, code string }

// GitHub checks the syntax, the length, the named values and the function calls of each expression
// when it loads a workflow file. A workflow that calls the file fails to load too (run 49750411848).
var findingsGitHubRejectsAtLoad = map[findingIdentity]bool{
	{"expression-syntax", "invalid-syntax"}:                    true,
	{"expression-syntax", "expression-exceeds-maximum-length"}: true,
	{"expression-reference", "unknown-variable"}:               true,
	{"expression-reference", "unknown-function"}:               true,
	{"context-availability", "unavailable-context"}:            true,
	{"context-availability", "unavailable-function"}:           true,
	{"expression-call", "missing-call"}:                        true,
	{"expression-call", "argument-count"}:                      true,
}

// FirstLoadRejection is the [reusableworkflows.LoadCheck] of the syntax, the event names and the
// expressions of a workflow file.
func FirstLoadRejection(content []byte) (reusableworkflows.LoadRejection, bool, error) {
	workflow, syntaxFindings := parser.ParseWorkflow(content)
	if workflow == nil {
		return reusableworkflows.LoadRejection{}, false, nil
	}
	var rejections []reusableworkflows.LoadRejection
	for _, f := range syntaxFindings {
		if f.LoadVerdict == parser.GitHubRejectsTheFile {
			rejections = append(rejections, reusableworkflows.LoadRejection{Line: f.Position.Line, Column: f.Position.Column, Message: f.Message})
		}
	}
	for _, event := range workflow.On {
		webhook, isWebhook := event.(*definition.WebhookEvent)
		if !isWebhook || webhook.Hook == nil || webhook.Pos == nil {
			continue
		}
		if _, known := events.AllWebhookTypes[webhook.Hook.Value]; !known {
			rejections = append(rejections, reusableworkflows.LoadRejection{Line: webhook.Pos.Line, Column: webhook.Pos.Column, Message: fmt.Sprintf("unknown Webhook event %q", webhook.Hook.Value)})
		}
	}
	visitor := NewVisitor(Dependencies{}, Options{})
	bound := workflows.Bind("called-workflow", string(content), workflow, false, "").Workflow()
	err := workflowvisit.Visit(bound, workflowvisit.Options{Passes: []workflowvisit.Pass{visitor}})
	for _, f := range visitor.Findings() {
		if findingsGitHubRejectsAtLoad[findingIdentity{f.Rule, f.Code}] {
			rejections = append(rejections, reusableworkflows.LoadRejection{Line: f.Start.Line, Column: f.Start.Column, Message: f.Message})
		}
	}
	if len(rejections) == 0 {
		return reusableworkflows.LoadRejection{}, false, err
	}
	return slices.MinFunc(rejections, func(a, b reusableworkflows.LoadRejection) int {
		return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column))
	}), true, err
}
