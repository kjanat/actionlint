package actioncheck

import (
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/checking/rules/suspicious"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/typecheck"
	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/calls/callreferences"
	"actionlint.kjanat.dev/v2/internal/model/contexts"
	"actionlint.kjanat.dev/v2/internal/model/scripts"
)

const unsetContextPropertyRule = "unset-context-property"

func unsetContextProperty(code actionmeta.ProblemCode) bool {
	name, _ := ProblemRule(code)
	return name == unsetContextPropertyRule
}

type expressionPlace struct {
	field  string
	moment contexts.EvaluationMoment
	// variable is the env variable that the expression sets.
	variable string
	// stepEnvironment reports a name whose value from the action's own steps is missing from the env context here.
	stepEnvironment func(name string) bool
}

func (place expressionPlace) unsetContextProperties(root syntax.Node, evaluation typecheck.EvaluationResults) []*typecheck.Error {
	findings := suspicious.UnsetContextProperties(root, evaluation, place.moment, place.variable)
	switch {
	case place.stepEnvironment == nil:
	case place.moment == contexts.CompositeOutput:
		findings = append(findings, suspicious.ActionStepEnvironmentReferences(root, evaluation, place.stepEnvironment)...)
	default:
		findings = append(findings, suspicious.OwnStepEnvironmentReferences(root, evaluation, place.stepEnvironment)...)
	}
	return findings
}

func metadataPlace(meta *actionmeta.Metadata, field string) expressionPlace {
	place := expressionPlace{field: field}
	if field == "outputs.*.value" && isCompositeAction(meta) {
		place.moment = contexts.CompositeOutput
		place.stepEnvironment = func(name string) bool {
			return slices.ContainsFunc(meta.Runs.Steps, func(step *actionmeta.CompositeStep) bool {
				return declaresEnvironment(step, name) || writesEnvironment(step, name)
			})
		}
	}
	return place
}

func compositeStepPlace(meta *actionmeta.Metadata, index int, key, field string) expressionPlace {
	step := meta.Runs.Steps[index]
	place := expressionPlace{field: "runs.steps.*." + field, moment: compositeStepMoment(step, field)}
	if field == "env.*" {
		place.variable = strings.TrimPrefix(key, "env.")
		place.stepEnvironment = func(name string) bool {
			return name != place.variable && declaresEnvironment(step, name) &&
				!slices.ContainsFunc(meta.Runs.Steps[:index], func(earlier *actionmeta.CompositeStep) bool { return mayExportEnvironment(earlier, name) })
		}
	}
	return place
}

func compositeStepMoment(step *actionmeta.CompositeStep, field string) contexts.EvaluationMoment {
	switch field {
	case "if", "name", "env", "env.*":
		return contexts.CompositeStepStart
	}
	if step.HasKey("run") {
		return contexts.CompositeRunStepInputs
	}
	if step.Uses == nil {
		return contexts.UnknownMoment
	}
	switch callreferences.Classify(*step.Uses).(type) {
	case callreferences.RepositoryReference, callreferences.SelfRepositoryReference:
		return contexts.CompositeRepositoryActionInputs
	case callreferences.WorkspaceReference, callreferences.ContainerReference:
		return contexts.CompositeLocalActionInputs
	default:
		return contexts.UnknownMoment
	}
}

func declaresEnvironment(step *actionmeta.CompositeStep, name string) bool {
	return slices.ContainsFunc(step.Env, func(variable *actionmeta.KeyValue) bool { return variable.Name == name })
}

func mayExportEnvironment(step *actionmeta.CompositeStep, name string) bool {
	mayExport := func(text *actionmeta.ExprString) bool { return text != nil && scripts.MayExportEnvironment(text.Value) }
	return step.WithExpression != nil || mayExport(step.Run) || mayExport(step.Shell) || mayExport(step.EnvExpression) ||
		slices.ContainsFunc(step.Env, func(variable *actionmeta.KeyValue) bool { return mayExport(&variable.Value) }) ||
		slices.ContainsFunc(step.With, func(input *actionmeta.KeyValue) bool {
			return strings.EqualFold(input.Name, name) || mayExport(&input.Value)
		})
}

func writesEnvironment(step *actionmeta.CompositeStep, name string) bool {
	if step.Run == nil {
		return false
	}
	shell := ""
	if step.Shell != nil {
		shell = strings.TrimSpace(step.Shell.Value)
	}
	return slices.Contains(scripts.EnvironmentFileNames(step.Run.Value, shell), name)
}
