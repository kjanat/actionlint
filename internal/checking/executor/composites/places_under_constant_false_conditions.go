package composites

import (
	"cmp"
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/languages/yaml/codec"
	"actionlint.kjanat.dev/v2/internal/model/calls/callreferences"
	"actionlint.kjanat.dev/v2/internal/model/severity"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/conditions"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/results/finding"
)

type whenGitHubRejectsTheFinding uint8

const (
	rejectedWhereGitHubEvaluatesThePlace whenGitHubRejectsTheFinding = iota + 1
	rejectedWhenTheUsingStepLoadsTheActionManifest
)

type ruleAndCode struct{ rule, code string }

var findingsGitHubRejectsWhileTheRunGoesOn = map[ruleAndCode]whenGitHubRejectsTheFinding{
	{"executable-bit", ""}:                       rejectedWhereGitHubEvaluatesThePlace,
	{"invalid-output-file", ""}:                  rejectedWhereGitHubEvaluatesThePlace,
	{"missing-local-action", ""}:                 rejectedWhereGitHubEvaluatesThePlace,
	{"shell-name", ""}:                           rejectedWhereGitHubEvaluatesThePlace,
	{"container-runner", ""}:                     rejectedWhereGitHubEvaluatesThePlace,
	{"vendor-lock-in", ""}:                       rejectedWhereGitHubEvaluatesThePlace,
	{"expression-call", "invalid-json"}:          rejectedWhereGitHubEvaluatesThePlace,
	{"expression-call", "format-placeholder"}:    rejectedWhereGitHubEvaluatesThePlace,
	{"missing-file", ""}:                         rejectedWhenTheUsingStepLoadsTheActionManifest,
	{"invalid-dockerfile", ""}:                   rejectedWhenTheUsingStepLoadsTheActionManifest,
	{"action-runtime", "runtime-unsupported"}:    rejectedWhenTheUsingStepLoadsTheActionManifest,
	{"syntax-check", ""}:                         rejectedWhenTheUsingStepLoadsTheActionManifest,
	{"expression-syntax", ""}:                    rejectedWhenTheUsingStepLoadsTheActionManifest,
	{"expression-reference", "unknown-variable"}: rejectedWhenTheUsingStepLoadsTheActionManifest,
	{"expression-reference", "unknown-function"}: rejectedWhenTheUsingStepLoadsTheActionManifest,
	{"context-availability", ""}:                 rejectedWhenTheUsingStepLoadsTheActionManifest,
	{"expression-call", "missing-call"}:          rejectedWhenTheUsingStepLoadsTheActionManifest,
	{"expression-call", "argument-count"}:        rejectedWhenTheUsingStepLoadsTheActionManifest,
	{"id", "invalid-step-id"}:                    rejectedWhenTheUsingStepLoadsTheActionManifest,
	{"id", "duplicate-step-id"}:                  rejectedWhenTheUsingStepLoadsTheActionManifest,
}

func whenGitHubRejects(item *finding.Finding) (whenGitHubRejectsTheFinding, bool) {
	if when, listed := findingsGitHubRejectsWhileTheRunGoesOn[ruleAndCode{item.Rule, item.Code}]; listed {
		return when, true
	}
	when, listed := findingsGitHubRejectsWhileTheRunGoesOn[ruleAndCode{item.Rule, ""}]
	return when, listed
}

// The runner reads the job `if`, `name`, `env`, `defaults`, `container`, `services`, `outputs`,
// `snapshot` and `environment.url` when it sets up the job, and downloads the actions of the job before the first
// step. It evaluates the `env` of a step before its `if`.
//
// - [`StepsRunner.cs`, lines 113 to 135][steps-runner]
// - [`JobExtension.cs`, line 301][prepare-actions]
// - [`JobExtension.cs`, lines 556 to 569][snapshot]
//
// [steps-runner]: https://github.com/actions/runner/blob/f9900d85bf95e738c59bb801af4757eac7c1cc26/src/Runner.Worker/StepsRunner.cs#L113-L135
// [prepare-actions]: https://github.com/actions/runner/blob/f9900d85bf95e738c59bb801af4757eac7c1cc26/src/Runner.Worker/JobExtension.cs#L301
// [snapshot]: https://github.com/actions/runner/blob/f9900d85bf95e738c59bb801af4757eac7c1cc26/src/Runner.Worker/JobExtension.cs#L556-L569
type conditionsGuardingThePlace uint8

const (
	readWhenGitHubLoadsTheFileOrStartsTheRun conditionsGuardingThePlace = iota
	guardedByTheStepAndTheJobConditions
	guardedByTheJobCondition
	guardedByTheConditionOfEveryStepRunningJob
	guardedByEveryCallOfTheActionManifest
)

type placeUnderConditions struct {
	start sourcetext.Position
	// end is the zero Position for a place that holds only its start, such as a mapping.
	end                                    sourcetext.Position
	guards                                 conditionsGuardingThePlace
	skippedByTheConditionOfItsStep         bool
	skippedByTheConditionOfItsJobOrACaller bool
}

func (place placeUnderConditions) skipped(document *documentPlacesUnderConditions) bool {
	switch place.guards {
	case guardedByTheStepAndTheJobConditions:
		return place.skippedByTheConditionOfItsStep || place.skippedByTheConditionOfItsJobOrACaller
	case guardedByTheJobCondition:
		return place.skippedByTheConditionOfItsJobOrACaller
	case guardedByTheConditionOfEveryStepRunningJob:
		return !slices.Contains(document.stepRunningJobsSkipped, false)
	case guardedByEveryCallOfTheActionManifest:
		return everyCallChainSkipped(document.callChainsSkippingTheSteps)
	default:
		return false
	}
}

type documentPlacesUnderConditions struct {
	places                          []placeUnderConditions
	manifestOutsideTheStepsRecorded bool
	scalarSources                   map[sourcetext.Position]*definition.ScriptSource
	// callChainsSkippingTheManifestLoad holds, for each call of an action manifest, whether a job or
	// a ./ step condition keeps GitHub from loading it. callChainsSkippingTheSteps holds whether a
	// job or step condition keeps GitHub from running it.
	callChainsSkippingTheManifestLoad []bool
	callChainsSkippingTheSteps        []bool
	stepRunningJobsSkipped            []bool
}

type placesUnderConditionsByDocument map[string]*documentPlacesUnderConditions

func (session *compositionSession) placesUnderConditionsOf(path string) *documentPlacesUnderConditions {
	if session.placesUnderConditions == nil {
		session.placesUnderConditions = placesUnderConditionsByDocument{}
	}
	document := session.placesUnderConditions[path]
	if document == nil {
		document = &documentPlacesUnderConditions{}
		session.placesUnderConditions[path] = document
	}
	return document
}

func skippedByAConstantFalseCondition(condition *definition.String) bool {
	enabled, known := conditions.Condition(workflows.Condition(condition))
	return known && !enabled
}

func jobSkippedByAConstantFalseCondition(job workflows.BoundJob) bool {
	enabled, known := conditions.JobCondition(workflows.Condition(job.If), len(job.Needs) != 0)
	return known && !enabled
}

func (document *documentPlacesUnderConditions) add(position *sourcetext.Position, place placeUnderConditions) {
	if position == nil {
		return
	}
	place.start = *position
	document.places = append(document.places, place)
}

func (document *documentPlacesUnderConditions) addString(value *definition.String, place placeUnderConditions) {
	if value == nil || value.Pos == nil {
		return
	}
	switch source := document.scalarSources[*value.Pos]; {
	case source != nil:
		place.end = source.ScalarEnd
	case value.SourceScalar.End.Line != 0:
		place.end = value.SourceScalar.End
	case !strings.Contains(value.Value, "\n"):
		width := len(value.Value)
		if value.Quoted {
			width += 2
		}
		place.end = sourcetext.Position{Line: value.Pos.Line, Column: value.Pos.Column + max(width, 1)}
	}
	document.add(value.Pos, place)
}

func (document *documentPlacesUnderConditions) addEnvironment(environment *definition.Env, place placeUnderConditions) {
	if environment == nil {
		return
	}
	for _, variable := range environment.Vars {
		document.addString(variable.Name, place)
		document.addString(variable.Value, place)
	}
	document.addString(environment.Expression, place)
	for _, inserted := range environment.Insertions {
		document.addEnvironment(inserted, place)
	}
}

func (document *documentPlacesUnderConditions) addContainer(container *definition.Container, place placeUnderConditions) {
	if container == nil {
		return
	}
	document.add(container.Pos, place)
	document.add(container.ValuePos, place)
	for _, value := range []*definition.String{container.Expression, container.Image, container.PortsExpression, container.VolumesExpression, container.Options, container.Command, container.Entrypoint} {
		document.addString(value, place)
	}
	for _, values := range [][]*definition.String{container.Ports, container.Volumes} {
		for _, value := range values {
			document.addString(value, place)
		}
	}
	document.addEnvironment(container.Env, place)
	if credentials := container.Credentials; credentials != nil {
		document.add(credentials.Pos, place)
		document.add(credentials.MappingPos, place)
		document.addString(credentials.Username, place)
		document.addString(credentials.Password, place)
		document.addString(credentials.Expression, place)
	}
}

func (document *documentPlacesUnderConditions) recordWorkflow(workflow workflows.BoundWorkflow) {
	if !workflow.Present() {
		return
	}
	document.scalarSources = workflow.ExpressionSources
	setUp := placeUnderConditions{guards: guardedByTheConditionOfEveryStepRunningJob}
	document.addEnvironment(workflow.Env, setUp)
	if workflow.Defaults != nil {
		document.add(workflow.Defaults.Pos, setUp)
		if run := workflow.Defaults.Run; run != nil {
			document.add(run.Pos, setUp)
			document.addString(run.Shell, setUp)
			document.addString(run.WorkingDirectory, setUp)
			document.addString(run.Expression, setUp)
		}
	}
	atLoad := placeUnderConditions{guards: readWhenGitHubLoadsTheFileOrStartsTheRun}
	document.add(workflow.Pos, atLoad)
	document.add(workflow.OnPos, atLoad)
	document.add(workflow.OnValuePos, atLoad)
	document.addString(workflow.Name, atLoad)
	document.addString(workflow.RunName, atLoad)
	if workflow.Permissions != nil {
		document.add(workflow.Permissions.Pos, atLoad)
	}
	if workflow.Concurrency != nil {
		document.add(workflow.Concurrency.Pos, atLoad)
	}
	if workflow.CacheMode != nil {
		document.add(workflow.CacheMode.Pos, atLoad)
	}
}

func (document *documentPlacesUnderConditions) recordJob(job workflows.BoundJob) bool {
	skipped := jobSkippedByAConstantFalseCondition(job)
	if job.WorkflowCall == nil {
		document.stepRunningJobsSkipped = append(document.stepRunningJobsSkipped, skipped)
	}
	setUp := placeUnderConditions{guards: guardedByTheJobCondition, skippedByTheConditionOfItsJobOrACaller: skipped}
	// The runner evaluates the job if itself whatever its result.
	document.addString(job.If, placeUnderConditions{guards: readWhenGitHubLoadsTheFileOrStartsTheRun})
	document.addString(job.Name, setUp)
	document.addEnvironment(job.Env, setUp)
	if job.Defaults != nil {
		document.add(job.Defaults.Pos, setUp)
		if run := job.Defaults.Run; run != nil {
			document.add(run.Pos, setUp)
			document.addString(run.Shell, setUp)
			document.addString(run.WorkingDirectory, setUp)
			document.addString(run.Expression, setUp)
		}
	}
	// The runner evaluates the job container and the service containers only for a job that runs.
	// https://github.com/actions/runner/blob/f9900d85bf95e738c59bb801af4757eac7c1cc26/src/Runner.Worker/JobExtension.cs#L250-L273
	document.addContainer(job.Container, setUp)
	if job.Services != nil {
		document.add(job.Services.Pos, setUp)
		document.addString(job.Services.Expression, setUp)
		for _, service := range job.Services.Value {
			if service != nil {
				document.addString(service.Name, setUp)
				document.addContainer(service.Container, setUp)
			}
		}
	}
	for _, output := range job.Outputs {
		document.addString(output.Name, setUp)
		document.addString(output.Value, setUp)
	}
	if snapshot := job.Snapshot; snapshot != nil {
		document.addString(snapshot.Expression, setUp)
		document.addString(snapshot.ImageName, setUp)
		document.addString(snapshot.Version, setUp)
		document.addString(snapshot.If, setUp)
	}
	atStartup := placeUnderConditions{guards: readWhenGitHubLoadsTheFileOrStartsTheRun}
	document.add(job.Pos, atStartup)
	document.addString(job.ID, atStartup)
	for _, need := range job.Needs {
		document.addString(need, atStartup)
	}
	if job.RunsOn != nil {
		document.add(job.RunsOn.ValuePos, atStartup)
	}
	if job.Permissions != nil {
		document.add(job.Permissions.Pos, atStartup)
	}
	if job.CacheMode != nil {
		document.add(job.CacheMode.Pos, atStartup)
	}
	if job.Environment != nil {
		document.add(job.Environment.Pos, atStartup)
		document.addString(job.Environment.Name, atStartup)
		document.addString(job.Environment.URL, setUp)
	}
	if job.Concurrency != nil {
		document.add(job.Concurrency.Pos, atStartup)
	}
	if job.TimeoutMinutes != nil {
		document.add(job.TimeoutMinutes.Pos, atStartup)
	}
	if job.CancelTimeoutMinutes != nil {
		document.add(job.CancelTimeoutMinutes.Pos, atStartup)
	}
	if job.Strategy != nil {
		document.add(job.Strategy.Pos, atStartup)
	}
	if job.ContinueOnError != nil {
		document.add(job.ContinueOnError.Pos, atStartup)
	}
	if call := job.WorkflowCall; call != nil {
		document.addString(call.Uses, atStartup)
		for _, input := range call.Inputs {
			document.addString(input.Name, atStartup)
			document.addString(input.Value, atStartup)
		}
		for _, secret := range call.Secrets {
			document.addString(secret.Name, atStartup)
			document.addString(secret.Value, atStartup)
		}
	}
	return skipped
}

func (document *documentPlacesUnderConditions) recordStep(step workflows.BoundStep, skippedByTheConditionOfItsJobOrACaller bool) {
	if !step.Present() {
		return
	}
	if document.scalarSources == nil {
		document.scalarSources = step.Workflow().ExpressionSources
	}
	skipped := skippedByAConstantFalseCondition(step.If)
	run := placeUnderConditions{guards: guardedByTheStepAndTheJobConditions, skippedByTheConditionOfItsStep: skipped, skippedByTheConditionOfItsJobOrACaller: skippedByTheConditionOfItsJobOrACaller}
	beforeTheStepCondition := run
	beforeTheStepCondition.guards = guardedByTheJobCondition
	document.add(step.Pos, run)
	document.addString(step.ID, run)
	document.addString(step.Name, run)
	document.addString(step.If, beforeTheStepCondition)
	document.addEnvironment(step.Env, beforeTheStepCondition)
	if step.ContinueOnError != nil {
		document.add(step.ContinueOnError.Pos, run)
	}
	if step.TimeoutMinutes != nil {
		document.add(step.TimeoutMinutes.Pos, run)
	}
	if step.Background != nil {
		document.add(step.Background.Pos, run)
	}
	if script, isScript := step.Run(); isScript {
		document.addString(script.Run, run)
		document.add(script.RunPos, run)
		document.addString(script.Shell, run)
		document.addString(script.WorkingDirectory, run)
	}
	if action, isAction := step.Action(); isAction {
		downloaded := beforeTheStepCondition
		if action.Uses != nil && !action.Uses.ContainsExpression() {
			if callreferences.FormOf(action.Uses.Value) == callreferences.FormWorkspace {
				downloaded = run
			}
		}
		document.addString(action.Uses, downloaded)
		for _, input := range action.Inputs {
			document.addString(input.Name, run)
			document.addString(input.Value, run)
		}
		document.addString(action.InputsExpression, run)
		document.addString(action.Entrypoint, run)
		document.addString(action.Args, run)
	}
}

func (document *documentPlacesUnderConditions) recordActionManifestOutsideTheSteps(root *codec.Node) {
	if document.manifestOutsideTheStepsRecorded {
		return
	}
	document.manifestOutsideTheStepsRecorded = true
	byTheCalls := placeUnderConditions{guards: guardedByEveryCallOfTheActionManifest}
	var visit func(node *codec.Node, underRuns bool)
	visit = func(node *codec.Node, underRuns bool) {
		if node == nil || node.Alias != nil {
			return
		}
		place := byTheCalls
		if node.Kind == codec.ScalarNode && node.Style&(codec.LiteralStyle|codec.FoldedStyle) == 0 && !strings.Contains(node.Value, "\n") {
			width := len(node.Value)
			if node.Style&(codec.DoubleQuotedStyle|codec.SingleQuotedStyle) != 0 {
				width += 2
			}
			place.end = sourcetext.Position{Line: node.Line, Column: node.Column + max(width, 1)}
		}
		document.add(&sourcetext.Position{Line: node.Line, Column: node.Column}, place)
		if node.Kind != codec.MappingNode {
			for _, child := range node.Content {
				visit(child, false)
			}
			return
		}
		for index := 0; index+1 < len(node.Content); index += 2 {
			key, value := node.Content[index], node.Content[index+1]
			visit(key, false)
			if underRuns && key.Value == "steps" {
				document.add(&sourcetext.Position{Line: value.Line, Column: value.Column}, byTheCalls)
				continue
			}
			visit(value, !underRuns && node == root && key.Value == "runs")
		}
	}
	if root != nil && root.Kind == codec.DocumentNode && len(root.Content) == 1 {
		root = root.Content[0]
	}
	visit(root, false)
}

func comparePositions(left, right sourcetext.Position) int {
	return cmp.Or(cmp.Compare(left.Line, right.Line), cmp.Compare(left.Column, right.Column))
}

func (place placeUnderConditions) holds(position sourcetext.Position) bool {
	if place.end.Line == 0 {
		return place.start == position
	}
	return comparePositions(place.start, position) <= 0 && comparePositions(position, place.end) < 0
}

// placesHolding returns the innermost recorded places whose range holds the position.
func (document *documentPlacesUnderConditions) placesHolding(position sourcetext.Position) []placeUnderConditions {
	var holding []placeUnderConditions
	for _, place := range document.places {
		if !place.holds(position) {
			continue
		}
		if len(holding) != 0 {
			switch order := comparePositions(place.start, holding[0].start); {
			case order < 0:
				continue
			case order > 0:
				holding = holding[:0]
			}
		}
		holding = append(holding, place)
	}
	return holding
}

// skips keeps every finding at a position that no recorded place holds, since its field or the
// time GitHub evaluates it is unknown.
func (document *documentPlacesUnderConditions) skips(item *finding.Finding, when whenGitHubRejectsTheFinding, isActionManifest bool) bool {
	if when == rejectedWhenTheUsingStepLoadsTheActionManifest {
		return isActionManifest && everyCallChainSkipped(document.callChainsSkippingTheManifestLoad)
	}
	holding := document.placesHolding(item.Start)
	if len(holding) == 0 {
		return false
	}
	for _, place := range holding {
		if !place.skipped(document) {
			return false
		}
	}
	return true
}

func everyCallChainSkipped(chains []bool) bool {
	return len(chains) != 0 && !slices.Contains(chains, false)
}

func (documents placesUnderConditionsByDocument) withoutFindingsOfSkippedPlaces(findings []*finding.Finding) []*finding.Finding {
	return slices.DeleteFunc(findings, func(item *finding.Finding) bool {
		when, listed := whenGitHubRejects(item)
		if !listed {
			return false
		}
		if item.Rule == "syntax-check" && item.Severity.Effective() != severity.Error {
			return false
		}
		document := documents[item.Path]
		return document != nil && document.skips(item, when, item.Path != "")
	})
}
