package contexts

import (
	"slices"
	"strings"
	"testing"
)

// Runner 2.338.2 printed these values on 2026-12-31. The values for ActionCondition and CompositeLocalActionInputs follow the runner source:
// https://github.com/kjanat/action-ref-lab/actions/runs/53009979372
// https://github.com/kjanat/action-ref-lab/actions/runs/53010412708
// https://github.com/kjanat/action-ref-lab/actions/runs/53010412820
func TestPropertyValuesMatchRecordedRuns(t *testing.T) {
	t.Parallel()
	const (
		stepFiles  = "github.artifacts github.artifacts_list github.env github.output github.path github.state github.step_summary"
		usedAction = "github.action_ref github.action_repository"
		composite  = "github.action_path github.action_status"
		everything = "github.action github.event_path github.job github.token github.workspace " + stepFiles + " " + usedAction + " " + composite
	)
	for _, tc := range []struct {
		name    string
		moments []EvaluationMoment
		want    map[PropertyValue]string
	}{
		{
			"fields that GitHub evaluates",
			[]EvaluationMoment{WorkflowWithoutRunner, JobWithoutRunner, StepNameAtJobSetup},
			map[PropertyValue]string{EmptyProperty: everything},
		},
		{
			"job setup",
			[]EvaluationMoment{JobSetup},
			map[PropertyValue]string{EmptyProperty: "github.action github.event_path " + stepFiles + " " + usedAction + " " + composite},
		},
		{
			"container env",
			[]EvaluationMoment{ContainerEnvironment},
			map[PropertyValue]string{EmptyProperty: "job.container job.services job.status github.action github.event_path " + stepFiles + " " + usedAction + " " + composite},
		},
		{
			"step env in a workflow",
			[]EvaluationMoment{StepStart},
			map[PropertyValue]string{EmptyProperty: composite, PropertyOfPreviousStep: stepFiles + " " + usedAction},
		},
		{
			"script in a workflow and inputs of a local action",
			[]EvaluationMoment{RunStepInputs, LocalActionInputs},
			map[PropertyValue]string{EmptyProperty: composite + " " + usedAction},
		},
		{
			"inputs of an action from a repository",
			[]EvaluationMoment{RepositoryActionInputs},
			map[PropertyValue]string{EmptyProperty: composite},
		},
		{
			"job outputs",
			[]EvaluationMoment{JobEnd},
			map[PropertyValue]string{EmptyProperty: composite, PropertyOfLastStep: "github.action " + stepFiles + " " + usedAction},
		},
		{
			"input defaults, conditions and outputs of an action",
			[]EvaluationMoment{ActionInputDefault, ActionCondition, CompositeOutput},
			map[PropertyValue]string{PropertyOfCallingAction: composite},
		},
		{
			"step env in a composite action",
			[]EvaluationMoment{CompositeStepStart},
			map[PropertyValue]string{PropertyOfCallingStep: stepFiles},
		},
		{
			"script in a composite action and inputs of a local action",
			[]EvaluationMoment{CompositeRunStepInputs, CompositeLocalActionInputs},
			map[PropertyValue]string{EmptyProperty: usedAction},
		},
		{
			"inputs of an action from a repository in a composite action",
			[]EvaluationMoment{CompositeRepositoryActionInputs},
			nil,
		},
		{"unknown", []EvaluationMoment{UnknownMoment}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for _, moment := range tc.moments {
				for property := range runnerProperties {
					if moment != ContainerEnvironment && strings.HasPrefix(property, "job.") {
						continue
					}
					want := SetProperty
					for value, properties := range tc.want {
						if slices.Contains(strings.Fields(properties), property) {
							want = value
						}
					}
					if got := PropertyValueAt(property, moment); got != want {
						t.Errorf("moment %d: %s = %d, want %d", moment, property, got, want)
					}
				}
				for _, property := range []string{"github.sha", "github.ref", "runner.temp", "runner.debug", "job.check_run_id", "strategy.job-index"} {
					if got := PropertyValueAt(property, moment); got != SetProperty {
						t.Errorf("moment %d: %s = %d, want a set property", moment, property, got)
					}
				}
			}
		})
	}
}

func TestWorkflowFieldMomentCoversTheAvailabilityTable(t *testing.T) {
	t.Parallel()
	unknown := []string{
		"jobs.<job_id>.cancel-timeout-minutes",
		"jobs.<job_id>.snapshot",
		"jobs.<job_id>.snapshot.if",
		"jobs.<job_id>.steps.continue-on-error",
		"jobs.<job_id>.steps.name",
		"jobs.<job_id>.steps.with",
	}
	for _, key := range AllWorkflowKeys {
		if got := WorkflowFieldMoment(key); (got == UnknownMoment) != slices.Contains(unknown, key) {
			t.Errorf("%s has moment %d", key, got)
		}
	}
}

func TestRunnerReplacesVariable(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		variable, property string
		want               bool
	}{
		{"GITHUB_OUTPUT", "github.output", true},
		{"GITHUB_ACTION_REF", "github.action_ref", true},
		{"github_output", "github.output", false},
		{"OUTPUT", "github.output", false},
		{"", "github.output", false},
		{"GITHUB_ACTION_PATH", "github.action_path", false},
		{"GITHUB_TOKEN", "github.token", false},
		{"GITHUB_SHA", "github.sha", false},
		{"GITHUB_STATUS", "job.status", false},
	} {
		if got := RunnerReplacesVariable(tc.variable, tc.property); got != tc.want {
			t.Errorf("RunnerReplacesVariable(%q, %q) = %t, want %t", tc.variable, tc.property, got, tc.want)
		}
	}
}
