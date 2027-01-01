package conventions

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/checking/rules/reporting"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/evaluate"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/model/contexts/events"
	"actionlint.kjanat.dev/v2/internal/model/contexts/value"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/model/runners"
	"actionlint.kjanat.dev/v2/internal/model/runners/runnerapi"
	"actionlint.kjanat.dev/v2/internal/model/severity"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/conditions"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/model/workflows/matrix"
)

const (
	excessiveMacOSRunnerUsage      = "excessive-macos-runner-usage"
	supersededPullRequestRunsCode  = "superseded-pull-request-runs"
	matrixAboveMacOSJobLimitCode   = "matrix-above-macos-job-limit"
	pullRequestConcurrencyGroup    = "${{ github.workflow }}-${{ github.event.pull_request.number || github.ref }}"
	excessiveMacOSRunnerUsageAfter = "concurrency:\n  group: " + pullRequestConcurrencyGroup + "\n  cancel-in-progress: true\n"
	excessiveMacOSRunnerUsageJobs  = "jobs:\n  test:\n    strategy:\n      matrix:\n        os: [macos-15, macos-26]\n    runs-on: ${{ matrix.os }}\n    steps:\n      - run: echo ok\n"
)

var ExcessiveMacOSRunnerUsageRule = &define.Rule{
	Name:         "excessive-macos-runner-usage",
	Description:  "Report workflows that can occupy more macOS runners than their results need",
	Category:     "conventions",
	Subcategory:  "runners",
	Maturity:     rule.NurseryMaturity,
	DefaultLevel: "on",
	Explanation: "Warn when a pull request workflow starts two or more GitHub-hosted macOS jobs per run and no concurrency group cancels the run that a new commit supersedes. " +
		"A job-level cancellation group shared by macOS matrix siblings does not suppress the warning. " +
		"Report an error when one job matrix starts more GitHub-hosted macOS jobs than max-macos-jobs-per-matrix.",
	Help: "Add workflow concurrency with group " + pullRequestConcurrencyGroup + " and cancel-in-progress: true. " +
		"Remove macOS matrix combinations, or raise max-macos-jobs-per-matrix for intended coverage.",
	Options: define.Options[configuration.ExcessiveMacOSRunnerUsageOptions](),
	Examples: []rule.Example{{
		Description: "Cancel superseded pull request runs",
		Before:      "on: pull_request\npermissions: {}\n" + excessiveMacOSRunnerUsageJobs,
		After:       "on: pull_request\npermissions: {}\n" + excessiveMacOSRunnerUsageAfter + excessiveMacOSRunnerUsageJobs,
	}},
	Prepare: prepareMaxMacOSJobsPerMatrix,
	Checks: func(c define.RuleInputs) define.Checks {
		return ExcessiveMacOSRunnerUsageChecks(c.Runners, c.MaxMacOSJobsPerMatrix)
	},
}

func prepareMaxMacOSJobsPerMatrix(c define.RuleInputs) (define.InputPreparation, error) {
	limit, err := c.Config.MaxMacOSJobsPerMatrix()
	if err != nil {
		return nil, err
	}
	c.MaxMacOSJobsPerMatrix = limit
	return define.PreparedInputs{RuleInputs: c}, nil
}

func ExcessiveMacOSRunnerUsageChecks(knowledge *runners.Knowledge, maxMacOSJobsPerMatrix int) define.Checks {
	return define.Checks{Workflow: func(workflow workflows.BoundWorkflow) []reporting.StepFinding {
		return ExcessiveMacOSRunnerUsage(workflow, knowledge, maxMacOSJobsPerMatrix)
	}}
}

type macOSJob struct {
	job     workflows.BoundJob
	runners []runners.ScheduledJobRunner
}

func ExcessiveMacOSRunnerUsage(workflow workflows.BoundWorkflow, knowledge *runners.Knowledge, maxMacOSJobsPerMatrix int) []reporting.StepFinding {
	if !workflow.Present() {
		return nil
	}
	jobs := macOSJobs(workflow, knowledge)
	triggers := triggerNames(workflow)
	var findings []reporting.StepFinding
	for _, event := range pullRequestUpdateEvents(workflow) {
		if finding, found := supersededPullRequestRuns(workflow, event, jobs); found {
			findings = append(findings, finding)
		}
	}
	for _, candidate := range jobs {
		if finding, found := matrixAboveMacOSJobLimit(candidate, triggers, maxMacOSJobsPerMatrix); found {
			findings = append(findings, finding)
		}
	}
	return findings
}

func macOSJobs(workflow workflows.BoundWorkflow, knowledge *runners.Knowledge) []macOSJob {
	var jobs []macOSJob
	for _, job := range workflow.Jobs() {
		scheduled, known := knowledge.ScheduledJobRunners(job)
		if !known {
			continue
		}
		var macOS []runners.ScheduledJobRunner
		for _, runner := range scheduled {
			if runner.OperatingSystem == runnerapi.MacOS && runner.Hosting == runnerapi.Hosted {
				macOS = append(macOS, runner)
			}
		}
		if len(macOS) != 0 {
			jobs = append(jobs, macOSJob{job: job, runners: macOS})
		}
	}
	slices.SortFunc(jobs, func(a, b macOSJob) int {
		left, right := sourcetext.ZeroIfNil(a.job.Pos), sourcetext.ZeroIfNil(b.job.Pos)
		return cmp.Or(cmp.Compare(left.Line, right.Line), cmp.Compare(left.Column, right.Column), strings.Compare(a.job.Key(), b.job.Key()))
	})
	return jobs
}

func triggerNames(workflow workflows.BoundWorkflow) []string {
	var names []string
	for _, event := range workflow.On {
		if name := event.EventName(); !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

func pullRequestUpdateEvents(workflow workflows.BoundWorkflow) []*definition.WebhookEvent {
	var updates []*definition.WebhookEvent
	for _, event := range workflow.On {
		webhook, ok := event.(*definition.WebhookEvent)
		if !ok || webhook.Hook.Value != "pull_request" && webhook.Hook.Value != "pull_request_target" {
			continue
		}
		activities, _ := events.DefaultActivities(webhook.Hook.Value)
		if len(webhook.Types) != 0 {
			activities = make([]string, 0, len(webhook.Types))
			for _, activity := range webhook.Types {
				activities = append(activities, activity.Value)
			}
		}
		if slices.Contains(activities, "synchronize") {
			updates = append(updates, webhook)
		}
	}
	return updates
}

func supersededPullRequestRuns(workflow workflows.BoundWorkflow, event *definition.WebhookEvent, jobs []macOSJob) (reporting.StepFinding, bool) {
	if mayCancelInProgress(workflow.Concurrency, event.Hook.Value) {
		return reporting.StepFinding{}, false
	}
	total := 0
	var counts []string
	colliding := false
	for _, candidate := range jobs {
		if !alwaysRuns(candidate.job) {
			continue
		}
		rows := make([]matrix.Combination, 0, len(candidate.runners))
		for _, runner := range candidate.runners {
			rows = append(rows, runner.Matrix)
		}
		conflict := workflows.MatrixConcurrencyCollisionAmong(candidate.job, rows)
		if mayCancelInProgress(candidate.job.Concurrency, event.Hook.Value) && !conflict {
			continue
		}
		colliding = colliding || conflict
		total += len(candidate.runners)
		counts = append(counts, fmt.Sprintf("job %q: %d", candidate.job.ID.Text(), len(candidate.runners)))
	}
	if total < 2 {
		return reporting.StepFinding{}, false
	}
	if colliding {
		return reporting.Warning(excessiveMacOSRunnerUsage, supersededPullRequestRunsCode, event.Pos,
			"each new commit on a pull request starts another %q run with %d macOS jobs (%s); a job-level concurrency group can cancel siblings. add workflow-level concurrency with group %q and cancel-in-progress: true",
			event.Hook.Value, total, strings.Join(counts, ", "), pullRequestConcurrencyGroup), true
	}
	finding := reporting.Warning(excessiveMacOSRunnerUsage, supersededPullRequestRunsCode, event.Pos,
		"each new commit on a pull request starts another %q run while the superseded run can keep %d macOS jobs running (%s), "+
			"and no concurrency group cancels the superseded run. add workflow-level concurrency with group %q and cancel-in-progress: true",
		event.Hook.Value, total, strings.Join(counts, ", "), pullRequestConcurrencyGroup)
	return finding, true
}

func matrixAboveMacOSJobLimit(candidate macOSJob, triggers []string, limit int) (reporting.StepFinding, bool) {
	job := candidate.job
	triggers = conditions.ReachableEvents(triggers, job.If.Text())
	if len(candidate.runners) <= limit || len(triggers) == 0 || neverRuns(job) {
		return reporting.StepFinding{}, false
	}
	position := job.Pos
	if job.Strategy != nil {
		position = job.Strategy.Pos
		if job.Strategy.Matrix != nil && job.Strategy.Matrix.Pos != nil {
			position = job.Strategy.Matrix.Pos
		}
	}
	quoted := make([]string, len(triggers))
	for i, trigger := range triggers {
		quoted[i] = fmt.Sprintf("%q", trigger)
	}
	return reporting.StepFinding{
		Rule: excessiveMacOSRunnerUsage, Code: matrixAboveMacOSJobLimitCode, Severity: severity.Error, Start: sourcetext.ZeroIfNil(position),
		Message: fmt.Sprintf("job %q starts %d macOS jobs in each %s run, above the max-macos-jobs-per-matrix limit of %d. %s. "+
			"remove macOS combinations with exclude or shorter axes, or raise the limit for intended coverage. strategy.max-parallel only limits how many of them run at once",
			job.ID.Text(), len(candidate.runners), strings.Join(quoted, " or "), limit, responsibleAxes(candidate)),
	}, true
}

func responsibleAxes(candidate macOSJob) string {
	var axes []string
	for _, axis := range workflows.MatrixResolution(candidate.job.Strategy).Axes() {
		var distinct []value.Value
		for _, runner := range candidate.runners {
			item, present := runner.Matrix.Get(axis.Name)
			if present && !slices.ContainsFunc(distinct, func(seen value.Value) bool { return matrix.EqualDeclaredValues(seen, item) }) {
				distinct = append(distinct, item)
			}
		}
		if len(distinct) > 1 {
			axes = append(axes, fmt.Sprintf("%q (%d values)", axis.Name, len(distinct)))
		}
	}
	switch len(axes) {
	case 0:
		return "matrix include entries produce them"
	case 1:
		return "matrix axis " + axes[0] + " produces them"
	default:
		return "matrix axes " + strings.Join(axes[:len(axes)-1], ", ") + " and " + axes[len(axes)-1] + " produce them"
	}
}

func mayCancelInProgress(concurrency *definition.Concurrency, event string) bool {
	if concurrency == nil {
		return false
	}
	if concurrency.Expression != nil {
		expression := syntax.ParseAssignedExpression(concurrency.Expression.Value)
		if expression == nil {
			return true
		}
		resolved, known := evaluateForRun(expression, event, "")
		if known {
			mapping, object := resolved.(map[string]any)
			return object && mapping["cancel-in-progress"] == true
		}
		return !mappingHasPerRunGroup(expression, event)
	}
	cancel := concurrency.CancelInProgress
	if cancel == nil {
		return false
	}
	if cancel.Expression == nil {
		return cancel.Value && !groupIsPerRun(concurrency.Group, event)
	}
	expression := syntax.ParseAssignedExpression(cancel.Expression.Value)
	if expression == nil {
		return true
	}
	resolved, known := evaluateForRun(expression, event, "")
	if !known {
		return true
	}
	return resolved == true && !groupIsPerRun(concurrency.Group, event)
}

func groupIsPerRun(group *definition.String, event string) bool {
	if group == nil {
		return false
	}
	expressions, parsed := evaluate.TemplateExpressions(group.Value)
	if !parsed {
		return false
	}
	found := false
	for _, expression := range expressions {
		if isRunIdentifier(expression) {
			if found {
				return false
			}
			found = true
			continue
		}
		if _, known := evaluateForRun(expression, event, ""); !known && syntax.StaticReference(expression) != "github.workflow" {
			return false
		}
	}
	return found
}

func isRunIdentifier(expression syntax.Node) bool {
	path, _ := syntax.ReferencePath(expression)
	return len(path) == 2 && path[0] == "github" && (path[1] == "run_id" || path[1] == "run_number")
}

func mappingHasPerRunGroup(expression syntax.Node, event string) bool {
	decode, ok := expression.(*syntax.FuncCallNode)
	if !ok || !strings.EqualFold(decode.Callee, "fromJSON") || len(decode.Args) != 1 {
		return false
	}
	format, ok := decode.Args[0].(*syntax.FuncCallNode)
	if !ok || !strings.EqualFold(format.Callee, "format") || len(format.Args) != 2 || !isRunIdentifier(format.Args[1]) {
		return false
	}
	if _, ok := format.Args[0].(*syntax.StringNode); !ok {
		return false
	}
	// The identifier is the only substitution. Check that it survives JSON decoding in the group.
	const marker = "ACTIONLINT_RUN_IDENTIFIER"
	resolved, _ := evaluateForRun(expression, event, marker)
	mapping, _ := resolved.(map[string]any)
	group, _ := mapping["group"].(string)
	if !strings.Contains(group, marker) {
		return false
	}
	resolvedWithNumber, _ := evaluateForRun(expression, event, "1")
	mappingWithNumber, _ := resolvedWithNumber.(map[string]any)
	groupWithNumber, ok := mappingWithNumber["group"].(string)
	return ok && group != groupWithNumber
}

func evaluateForRun(expression syntax.Node, event, runIdentifier string) (any, bool) {
	return evaluate.ExpressionValueWithLookup(expression, func(name string) (any, bool) {
		switch {
		case strings.EqualFold(name, "github.event_name"):
			return event, true
		case strings.EqualFold(name, "github.run_id"), strings.EqualFold(name, "github.run_number"):
			return runIdentifier, runIdentifier != ""
		}
		return nil, false
	})
}

func alwaysRuns(job workflows.BoundJob) bool {
	if job.If == nil {
		return true
	}
	enabled, known := conditions.JobCondition(workflows.Condition(job.If), len(job.Needs) != 0)
	return known && enabled
}

func neverRuns(job workflows.BoundJob) bool {
	if job.If == nil {
		return false
	}
	enabled, known := conditions.JobCondition(workflows.Condition(job.If), len(job.Needs) != 0)
	return known && !enabled
}
