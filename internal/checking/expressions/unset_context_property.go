package expressions

import (
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/checking/rules/suspicious"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/typecheck"
	"actionlint.kjanat.dev/v2/internal/model/calls/callreferences"
	"actionlint.kjanat.dev/v2/internal/model/contexts"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
)

func (rule *Visitor) unsetContextProperties(root syntax.Node, evaluation typecheck.EvaluationResults, workflowKey string) []*typecheck.Error {
	findings := suspicious.UnsetContextProperties(root, evaluation, rule.evaluationMoment(workflowKey), rule.envVariable)
	if job := rule.scriptJob.Job; job != nil && readsJobContainers(workflowKey) {
		findings = append(findings, suspicious.UndeclaredJobContainers(root, evaluation, suspicious.JobContainers{Container: job.Container != nil, Services: job.Services != nil, Service: rule.declaresService})...)
	}
	if rule.ownStepEnv != nil {
		findings = append(findings, suspicious.OwnStepEnvironmentReferences(root, evaluation, func(name string) bool {
			return name != rule.envVariable && rule.ownStepEnv(name)
		})...)
	}
	return findings
}

func (rule *Visitor) evaluationMoment(workflowKey string) contexts.EvaluationMoment {
	switch workflowKey {
	case "jobs.<job_id>.steps.name":
		return rule.stepName
	case "jobs.<job_id>.steps.with", "jobs.<job_id>.steps.continue-on-error":
		return rule.stepInputs
	default:
		return contexts.WorkflowFieldMoment(workflowKey)
	}
}

func readsJobContainers(workflowKey string) bool {
	return strings.HasPrefix(workflowKey, "jobs.<job_id>.steps.") || contexts.WorkflowFieldMoment(workflowKey) == contexts.JobEnd
}

func (rule *Visitor) declaresService(id string) (declared, known bool) {
	services := rule.scriptJob.Services
	if services == nil {
		return false, true
	}
	if services.Expression != nil {
		return false, false
	}
	for name := range services.Value {
		if strings.Contains(name, "${{") {
			return false, false
		}
	}
	_, declared = services.Value[id]
	return declared, true
}

func stepInputsMoment(step workflows.BoundStep) contexts.EvaluationMoment {
	if _, ok := step.Run(); ok {
		return contexts.RunStepInputs
	}
	action, ok := step.Action()
	if !ok {
		return contexts.UnknownMoment
	}
	switch callreferences.Classify(action.Uses.Text()).(type) {
	case callreferences.RepositoryReference, callreferences.SelfRepositoryReference:
		return contexts.RepositoryActionInputs
	case callreferences.WorkspaceReference, callreferences.ContainerReference:
		return contexts.LocalActionInputs
	default:
		return contexts.UnknownMoment
	}
}

// The runner evaluates a step name while it sets up the job if the job message holds every context that the name reads:
// https://github.com/actions/runner/blob/55f52e57985ab40b2bce0e5747564787525abaae/src/Runner.Worker/JobExtension.cs#L345-L354
func stepNameMoment(name string) contexts.EvaluationMoment {
	sent := true
	complete := visitExpressions(name, func(node syntax.Node) {
		switch node := node.(type) {
		case *syntax.VariableNode:
			sent = sent && slices.Contains([]string{"github", "inputs", "matrix", "needs", "strategy", "vars"}, strings.ToLower(node.Name))
		case *syntax.FuncCallNode:
			sent = sent && !strings.EqualFold(node.Callee, "hashFiles")
		}
	})
	if sent && complete {
		return contexts.StepNameAtJobSetup
	}
	return contexts.StepStart
}

func visitExpressions(text string, visit func(syntax.Node)) (complete bool) {
	for {
		start := strings.Index(text, "${{")
		if start < 0 {
			return true
		}
		text = text[start+3:]
		lexer := syntax.NewLexer(text)
		expr, err := syntax.NewParser().ParseExpression(lexer)
		if err != nil {
			return false
		}
		syntax.Visit(expr, func(node, _ syntax.Node, entering bool) {
			if entering {
				visit(node)
			}
		})
		text = text[lexer.Offset():]
	}
}
