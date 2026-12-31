package expressions

import (
	"maps"
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/checking/rules/suspicious"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/typecheck"
	"actionlint.kjanat.dev/v2/internal/model/calls/callreferences"
	"actionlint.kjanat.dev/v2/internal/model/contexts"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
)

func (rule *Visitor) unsetContextProperties(root syntax.Node, evaluation typecheck.EvaluationResults, workflowKey string) []*typecheck.Error {
	variable := rule.envVariable
	if strings.HasPrefix(workflowKey, "jobs.<job_id>.services.") {
		// The runner sets GITHUB_* variables for steps, and no step runs in a service container.
		variable = ""
	}
	findings := suspicious.UnsetContextProperties(root, evaluation, rule.evaluationMoment(workflowKey), variable)
	if job := rule.scriptJob.Job; job != nil && readsJobContainers(workflowKey) {
		findings = append(findings, suspicious.UndeclaredJobContainers(root, evaluation, rule.jobContainers(job))...)
	}
	if rule.ownStepEnv != nil {
		findings = append(findings, suspicious.OwnStepEnvironmentReferences(root, evaluation, func(name string) bool {
			return rule.ownStepEnv(rule.envVariable, name)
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

func (rule *Visitor) jobContainers(job *definition.Job) suspicious.JobContainers {
	dynamic := false
	states := make(map[string]suspicious.ContainerState)
	if job.Services != nil {
		dynamic = job.Services.Expression != nil
		for id, service := range job.Services.Value {
			dynamic = dynamic || strings.Contains(id, "${{")
			states[id] = suspicious.PossibleContainer
			if service != nil {
				states[id] = containerState(service.Container)
			}
		}
	}
	return suspicious.JobContainers{
		Container: containerState(job.Container),
		Services:  dynamic || slices.Contains(slices.Collect(maps.Values(states)), suspicious.PossibleContainer),
		Service: func(id string) suspicious.ContainerState {
			if state, declared := states[id]; declared {
				return state
			}
			if dynamic {
				return suspicious.PossibleContainer
			}
			return suspicious.MissingContainer
		},
	}
}

// The runner drops a container with an empty image:
// https://github.com/actions/runner/blob/55f52e57985ab40b2bce0e5747564787525abaae/src/Sdk/DTPipelines/Pipelines/ObjectTemplating/PipelineTemplateConverter.cs#L341-L349
func containerState(container *definition.Container) suspicious.ContainerState {
	switch {
	case container == nil:
		return suspicious.MissingContainer
	case container.Expression == nil && container.Image != nil && strings.TrimPrefix(container.Image.Value, "docker://") == "":
		return suspicious.EmptyImageContainer
	default:
		return suspicious.PossibleContainer
	}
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
	complete := syntax.VisitEmbedded(name, func(node syntax.Node) {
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
