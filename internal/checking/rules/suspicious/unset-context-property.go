package suspicious

import (
	"fmt"
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/typecheck"
	"actionlint.kjanat.dev/v2/internal/model/contexts"
	"actionlint.kjanat.dev/v2/internal/model/rule"
)

const (
	EmptyContextProperty   = "empty-context-property"
	ForeignContextProperty = "context-property-of-another-step"
	OwnStepEnvironment     = "env-of-the-same-step"
	ActionStepEnvironment  = "env-of-action-steps"
)

var UnsetContextPropertyRule = &define.Rule{
	Name:         "unset-context-property",
	Description:  "Detect context properties that are empty or belong to another step where GitHub evaluates them",
	Category:     "suspicious",
	Subcategory:  "contexts",
	Recommended:  true,
	DefaultLevel: "warn",
	Explanation: "GitHub accepts a context wherever the context availability table allows it. The runner sets some properties of these contexts only during a step, " +
		"so the same property has different values in different fields. For example, github.action_path holds the directory of a composite action in the steps of that action. " +
		"In the outputs of the action it is empty when a workflow calls the action, and it holds the directory of the calling action when a composite action calls it. " +
		"This rule reports properties of the github, job and env contexts that are empty in the field that reads them, or that hold the value of another step.",
	Help: "Read the property in a step where the runner sets it. Pass the value through a step output to fields that the runner evaluates after that step. " +
		"In a field that GitHub evaluates before the job starts, such as concurrency, write the job ID.",
	Examples: []rule.Example{rule.WorkflowExample("",
		"    concurrency:\n      group: ${{ github.workflow }}-${{ github.job }}\n    steps:\n      - run: make\n",
		"    concurrency:\n      group: ${{ github.workflow }}-build\n    steps:\n      - run: make\n")},
	SupportsActions: true,
	DeclaredBy:      "expression",
}

func contextPropertyFinding(node syntax.Node, code, message string) *typecheck.Error {
	finding := expressionFinding(node, "unset-context-property", message)
	finding.Code = code
	return finding
}

func visitEvaluatedReferences(root syntax.Node, evaluation typecheck.EvaluationResults, visit func(node syntax.Node, path []string)) {
	syntax.Visit(root, func(node, _ syntax.Node, entering bool) {
		if !entering {
			return
		}
		path, static := syntax.ReferencePath(node)
		if !static || len(path) < 2 {
			return
		}
		if _, reachable := evaluation.Result(node); reachable {
			visit(node, path)
		}
	})
}

// UnsetContextProperties takes the env variable that the expression sets, or an empty name outside env.
func UnsetContextProperties(root syntax.Node, evaluation typecheck.EvaluationResults, moment contexts.EvaluationMoment, variable string) []*typecheck.Error {
	var findings []*typecheck.Error
	visitEvaluatedReferences(root, evaluation, func(node syntax.Node, path []string) {
		if len(path) != 2 {
			return
		}
		property := strings.Join(path, ".")
		value := contexts.PropertyValueAt(property, moment)
		if value == contexts.SetProperty || contexts.RunnerReplacesVariable(variable, property) {
			return
		}
		code := ForeignContextProperty
		if value == contexts.EmptyProperty {
			code = EmptyContextProperty
		}
		findings = append(findings, contextPropertyFinding(node, code, unsetPropertyMessage(property, value, moment)))
	})
	return findings
}

func unsetPropertyMessage(property string, value contexts.PropertyValue, moment contexts.EvaluationMoment) string {
	switch value {
	case contexts.EmptyProperty:
		return property + " is empty here. " + emptyPropertyReason(property, moment)
	case contexts.PropertyOfPreviousStep:
		return fmt.Sprintf("%s belongs to the previous step here, and it is empty in the first step. The runner evaluates this field before it sets %s for this step", property, property)
	case contexts.PropertyOfLastStep:
		return property + " belongs to the last step of the job here. The runner evaluates this field after all steps"
	case contexts.PropertyOfCallingStep:
		return fmt.Sprintf("%s belongs to the step that calls this action here. The runner evaluates this field before it sets %s for this step", property, property)
	case contexts.PropertyOfCallingAction:
		message := fmt.Sprintf("%s does not belong to this action here. It is empty when a workflow calls the action, and it belongs to the calling action when a composite action calls it. "+
			"The runner sets %s only for the steps of a composite action", property, property)
		if moment == contexts.CompositeOutput {
			message += ". Write the value to GITHUB_OUTPUT in a step, and return steps.<step_id>.outputs.<name>"
		}
		return message
	default:
		return ""
	}
}

func emptyPropertyReason(property string, moment contexts.EvaluationMoment) string {
	switch property {
	case "github.action_path", "github.action_status":
		return "The runner sets it only for the steps of a composite action"
	case "github.action_ref", "github.action_repository":
		switch moment {
		case contexts.CompositeRunStepInputs, contexts.CompositeLocalActionInputs:
			return "The runner clears it before it evaluates this field. Read it in the env of the step"
		case contexts.RunStepInputs, contexts.LocalActionInputs:
			return "The runner sets it only for a step that uses an action from a repository"
		default:
		}
	}
	switch moment {
	case contexts.WorkflowWithoutRunner, contexts.JobWithoutRunner:
		reason := "GitHub evaluates this field without a runner, and only the runner sets " + property
		switch {
		case property == "github.job" && moment == contexts.JobWithoutRunner:
			reason += ". Write the job ID instead"
		case property == "github.token" && moment == contexts.JobWithoutRunner:
			reason += ". In the secrets of a called workflow, write secrets.GITHUB_TOKEN instead"
		}
		return reason
	case contexts.StepNameAtJobSetup:
		return fmt.Sprintf("The runner evaluates this name before the first step, with only the values that GitHub sent with the job, and %s is not one of them", property)
	default:
		return fmt.Sprintf("The runner evaluates this field before the first step and sets %s later", property)
	}
}

type ContainerState uint8

const (
	// PossibleContainer also covers an image or a service that an expression sets.
	PossibleContainer ContainerState = iota
	MissingContainer
	EmptyImageContainer
)

type JobContainers struct {
	Container ContainerState
	// Services is false for a job that starts no service.
	Services bool
	Service  func(id string) ContainerState
}

// UndeclaredJobContainers skips expressions that handle an empty value.
// The runner sets job.container.network for a job with only services:
// https://github.com/actions/runner/blob/55f52e57985ab40b2bce0e5747564787525abaae/src/Runner.Worker/ContainerOperationProvider.cs#L96-L98
func UndeclaredJobContainers(root syntax.Node, evaluation typecheck.EvaluationResults, job JobContainers) []*typecheck.Error {
	var findings []*typecheck.Error
	handled := handledEmptyValues(root)
	visitEvaluatedReferences(root, evaluation, func(node syntax.Node, path []string) {
		if len(path) != 3 || path[0] != "job" || handled[node] {
			return
		}
		reason := ""
		switch {
		case path[1] == "container" && path[2] == "id":
			reason = absentContainerReason(job.Container, "container")
		case path[1] == "container" && path[2] == "network" && job.Container != PossibleContainer && !job.Services:
			reason = "This job starts no container and no services"
		case path[1] == "services":
			reason = absentContainerReason(job.Service(path[2]), fmt.Sprintf("service %q", path[2]))
		}
		if reason != "" {
			findings = append(findings, contextPropertyFinding(node, EmptyContextProperty, fmt.Sprintf("%s is empty. %s", syntax.DisplayReference(node), reason)))
		}
	})
	return findings
}

func absentContainerReason(state ContainerState, name string) string {
	switch state {
	case MissingContainer:
		return "This job has no " + name
	case EmptyImageContainer:
		return fmt.Sprintf("The %s of this job has an empty image, and GitHub does not start it", name)
	default:
		return ""
	}
}

// handledEmptyValues returns the nodes for which the expression handles an empty value.
func handledEmptyValues(root syntax.Node) map[syntax.Node]bool {
	handled := make(map[syntax.Node]bool)
	syntax.Visit(root, func(node, parent syntax.Node, entering bool) {
		if !entering {
			return
		}
		if testsValue(parent, node) || handled[parent] && belongsToTest(parent, node) {
			handled[node] = true
		}
		if operation, ok := node.(*syntax.LogicalOpNode); ok {
			present := presentReferences(operation.Left, operation.Kind == syntax.LogicalOpNodeKindAnd)
			syntax.Visit(operation.Right, func(right, _ syntax.Node, _ bool) {
				if reference := containerReference(right); reference != "" && slices.Contains(present, reference) {
					handled[right] = true
				}
			})
		}
	})
	return handled
}

// presentReferences returns the container references that have a value when the node evaluates to result.
func presentReferences(node syntax.Node, result bool) []string {
	switch node := node.(type) {
	case *syntax.NotOpNode:
		return presentReferences(node.Operand, !result)
	case *syntax.LogicalOpNode:
		if (node.Kind == syntax.LogicalOpNodeKindAnd) == result {
			return append(presentReferences(node.Left, result), presentReferences(node.Right, result)...)
		}
	case *syntax.CompareOpNode:
		if !node.Kind.IsEqualityOp() || (node.Kind == syntax.CompareOpNodeKindNotEq) != result {
			return nil
		}
		if emptyLiteral(node.Right) {
			return presentReferences(node.Left, true)
		}
		if emptyLiteral(node.Left) {
			return presentReferences(node.Right, true)
		}
	default:
		if reference := containerReference(node); result && reference != "" {
			return []string{reference}
		}
	}
	return nil
}

// containerReference returns "job.services.db" for job.services.db and for each property of that service.
func containerReference(node syntax.Node) string {
	path, _ := syntax.ReferencePath(node)
	if len(path) < 3 || path[0] != "job" {
		return ""
	}
	return strings.Join(path[:3], ".")
}

func testsValue(parent, node syntax.Node) bool {
	switch parent := parent.(type) {
	case *syntax.CompareOpNode:
		return emptyLiteral(parent.Left) || emptyLiteral(parent.Right)
	case *syntax.LogicalOpNode:
		return parent.Left == node
	case *syntax.NotOpNode:
		return true
	default:
		return false
	}
}

func belongsToTest(parent, node syntax.Node) bool {
	switch parent := parent.(type) {
	case *syntax.ObjectDerefNode, *syntax.LogicalOpNode:
		return true
	case *syntax.IndexAccessNode:
		return parent.Operand == node
	default:
		return false
	}
}

func emptyLiteral(node syntax.Node) bool {
	if text, ok := node.(*syntax.StringNode); ok {
		return text.Value == ""
	}
	_, null := node.(*syntax.NullNode)
	return null
}

func OwnStepEnvironmentReferences(root syntax.Node, evaluation typecheck.EvaluationResults, declares func(name string) bool) []*typecheck.Error {
	return environmentFindings(root, evaluation, declares, OwnStepEnvironment, func(name string) string {
		return fmt.Sprintf("env.%s does not have the value from this step's env here. The runner evaluates all values of a step's env before it adds them to the env context. Repeat the value", name)
	})
}

func ActionStepEnvironmentReferences(root syntax.Node, evaluation typecheck.EvaluationResults, sets func(name string) bool) []*typecheck.Error {
	return environmentFindings(root, evaluation, sets, ActionStepEnvironment, func(name string) string {
		return fmt.Sprintf("env.%s does not have the value from the steps of this action here. The runner evaluates outputs with the env context from before the first step. Write the value to GITHUB_OUTPUT in a step, and return steps.<step_id>.outputs.<name>", name)
	})
}

func environmentFindings(root syntax.Node, evaluation typecheck.EvaluationResults, matches func(string) bool, code string, message func(string) string) []*typecheck.Error {
	var findings []*typecheck.Error
	visitEvaluatedReferences(root, evaluation, func(node syntax.Node, path []string) {
		spelled, _ := syntax.SpelledReferencePath(node)
		if len(path) == 2 && path[0] == "env" && matches(spelled[1]) {
			findings = append(findings, contextPropertyFinding(node, code, message(spelled[1])))
		}
	})
	return findings
}
