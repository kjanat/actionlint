package contexts

import "strings"

// EvaluationMoment names the point of a run at which GitHub or the runner evaluates a field.
type EvaluationMoment uint8

const (
	UnknownMoment EvaluationMoment = iota
	WorkflowWithoutRunner
	JobWithoutRunner
	StepNameAtJobSetup
	JobSetup
	ContainerEnvironment
	StepStart
	RunStepInputs
	RepositoryActionInputs
	// LocalActionInputs covers "./path" and docker:// actions.
	LocalActionInputs
	JobEnd
	ActionCondition
	ActionInputDefault
	CompositeStepStart
	CompositeRunStepInputs
	CompositeRepositoryActionInputs
	CompositeLocalActionInputs
	CompositeOutput
)

// WorkflowFieldMoment returns UnknownMoment for fields whose moment depends on the step.
func WorkflowFieldMoment(key string) EvaluationMoment {
	switch key {
	case "run-name", "concurrency", "on.workflow_call.inputs.<inputs_id>.default", "on.workflow_call.outputs.<output_id>.value":
		return WorkflowWithoutRunner
	case "jobs.<job_id>.concurrency", "jobs.<job_id>.continue-on-error", "jobs.<job_id>.environment", "jobs.<job_id>.if", "jobs.<job_id>.name",
		"jobs.<job_id>.runs-on", "jobs.<job_id>.secrets.<secret_id>", "jobs.<job_id>.strategy", "jobs.<job_id>.timeout-minutes", "jobs.<job_id>.with.<input_id>":
		return JobWithoutRunner
	case "env", "jobs.<job_id>.env", "jobs.<job_id>.defaults.run", "jobs.<job_id>.container", "jobs.<job_id>.container.credentials", "jobs.<job_id>.container.image",
		"jobs.<job_id>.services", "jobs.<job_id>.services.<service_id>.credentials":
		return JobSetup
	case "jobs.<job_id>.container.env.<env_id>", "jobs.<job_id>.services.<service_id>.env.<env_id>":
		return ContainerEnvironment
	case "jobs.<job_id>.steps.env", "jobs.<job_id>.steps.if", "jobs.<job_id>.steps.timeout-minutes":
		return StepStart
	case "jobs.<job_id>.steps.run", "jobs.<job_id>.steps.working-directory":
		return RunStepInputs
	case "jobs.<job_id>.outputs.<output_id>", "jobs.<job_id>.environment.url":
		return JobEnd
	default:
		return UnknownMoment
	}
}

type PropertyValue uint8

const (
	// SetProperty also covers properties and moments without a known answer.
	SetProperty PropertyValue = iota
	EmptyProperty
	PropertyOfPreviousStep
	PropertyOfLastStep
	PropertyOfCallingStep
	PropertyOfCallingAction
)

type runnerProperty uint8

const (
	compositeStepProperty runnerProperty = iota
	usedActionProperty
	stepFileProperty
	eventFileProperty
	stepIDProperty
	jobProperty
	containerProperty
)

// https://github.com/actions/runner/blob/55f52e57985ab40b2bce0e5747564787525abaae/src/Runner.Worker/FileCommandManager.cs#L43-L73
// https://github.com/actions/runner/blob/55f52e57985ab40b2bce0e5747564787525abaae/src/Runner.Worker/ActionRunner.cs#L141-L185
var runnerProperties = map[string]runnerProperty{
	"github.action":            stepIDProperty,
	"github.action_path":       compositeStepProperty,
	"github.action_ref":        usedActionProperty,
	"github.action_repository": usedActionProperty,
	"github.action_status":     compositeStepProperty,
	"github.artifacts":         stepFileProperty,
	"github.artifacts_list":    stepFileProperty,
	"github.env":               stepFileProperty,
	"github.event_path":        eventFileProperty,
	"github.job":               jobProperty,
	"github.output":            stepFileProperty,
	"github.path":              stepFileProperty,
	"github.state":             stepFileProperty,
	"github.step_summary":      stepFileProperty,
	"github.token":             jobProperty,
	"github.workspace":         jobProperty,
	"job.container":            containerProperty,
	"job.services":             containerProperty,
	"job.status":               containerProperty,
}

// PropertyValueAt takes a lowercase property such as "github.action_path".
func PropertyValueAt(property string, moment EvaluationMoment) PropertyValue {
	kind, known := runnerProperties[property]
	if !known || moment == UnknownMoment {
		return SetProperty
	}
	if kind == compositeStepProperty {
		return compositeStepValue(moment)
	}
	switch moment {
	case WorkflowWithoutRunner, JobWithoutRunner, StepNameAtJobSetup:
		return EmptyProperty
	case JobSetup, ContainerEnvironment:
		if kind != jobProperty {
			return EmptyProperty
		}
	case StepStart:
		if kind == usedActionProperty || kind == stepFileProperty {
			return PropertyOfPreviousStep
		}
	case JobEnd:
		if kind == usedActionProperty || kind == stepFileProperty || kind == stepIDProperty {
			return PropertyOfLastStep
		}
	case CompositeStepStart:
		if kind == stepFileProperty {
			return PropertyOfCallingStep
		}
	case RunStepInputs, LocalActionInputs, CompositeRunStepInputs, CompositeLocalActionInputs:
		if kind == usedActionProperty {
			return EmptyProperty
		}
	case UnknownMoment, RepositoryActionInputs, ActionCondition, ActionInputDefault, CompositeRepositoryActionInputs, CompositeOutput:
	}
	return SetProperty
}

// RunnerReplacesVariable reports whether the runner overwrites an env variable with the property when the step starts:
// https://github.com/actions/runner/blob/55f52e57985ab40b2bce0e5747564787525abaae/src/Runner.Worker/Handlers/ScriptHandler.cs#L290-L300
func RunnerReplacesVariable(variable, property string) bool {
	kind, known := runnerProperties[property]
	name, github := strings.CutPrefix(property, "github.")
	return known && github && kind != compositeStepProperty && property != "github.token" && variable == "GITHUB_"+strings.ToUpper(name)
}

// https://github.com/actions/runner/blob/55f52e57985ab40b2bce0e5747564787525abaae/src/Runner.Worker/Handlers/CompositeActionHandler.cs#L163-L175
func compositeStepValue(moment EvaluationMoment) PropertyValue {
	switch moment {
	case CompositeStepStart, CompositeRunStepInputs, CompositeRepositoryActionInputs, CompositeLocalActionInputs:
		return SetProperty
	case ActionCondition, ActionInputDefault, CompositeOutput:
		return PropertyOfCallingAction
	default:
		return EmptyProperty
	}
}
