package correctness

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/checking/rules/reporting"
	"actionlint.kjanat.dev/v2/internal/checking/workflowvisit"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/applicability"
	"actionlint.kjanat.dev/v2/internal/model/calls/callreferences"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/model/runners"
	"actionlint.kjanat.dev/v2/internal/model/severity"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/conditions"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/results"
)

const WorkspacePathWithoutAKnownCheckoutCode = "workspace-path-without-a-known-checkout"

var WorkspaceRelativeUsesRule = &define.Rule{
	Name:            "workspace-relative-uses",
	Description:     "Report local action references that read the workspace instead of the repository",
	Category:        "correctness",
	Subcategory:     "actions",
	Recommended:     true,
	SupportsActions: true,
	Scope:           rule.SourceConfiguration,
	Explanation:     "A step with uses: ./path runs the action from the runner workspace. In a composite action, the workspace holds what the calling job checked out. In a workflow, the workspace holds this repository only after a step checked it out there. A step with uses: $/path runs the action from the repository that declares the step, at the same revision.",
	Help:            "Write $/path to run the action from the repository that declares the step. To run the action from the workspace of a workflow job, check out this repository with actions/checkout in an earlier step.",
	Examples: []rule.Example{rule.WorkflowExample("",
		"    steps:\n      - run: make generate\n      - uses: ./.github/actions/setup\n",
		"    steps:\n      - run: make generate\n      - uses: $/.github/actions/setup\n")},
	Checks: func(inputs define.RuleInputs) define.Checks {
		var localActionSources configuration.LocalActionSources
		if inputs.Config != nil {
			localActionSources = inputs.Config.LocalActions
		}
		return WorkspaceRelativeUsesChecks(localActionSources, inputs.Runners)
	},
}

func WorkspaceRelativeUsesChecks(localActionSources configuration.LocalActionSources, runnerKnowledge *runners.Knowledge) define.Checks {
	return define.Checks{
		Job: func(job workflows.BoundJob) []reporting.StepFinding {
			if !job.Present() || job.ID == nil {
				return nil
			}
			githubHosted := runnerKnowledge.Job(job).Ephemeral
			return append(LocalActionsBeforeCheckout(job, githubHosted, localActionSources), workspacePathsWithoutAKnownCheckout(job, githubHosted, localActionSources)...)
		},
		ActionInvocation: func(call workflowvisit.ActionInvocation) []reporting.StepFinding {
			step := call.Step
			if !declaredInActionManifest(step) {
				return nil
			}
			uses, path, readsWorkspace := workspaceRelativeUses(step, localActionSources)
			if !readsWorkspace {
				return nil
			}
			// The runner resolves "./path" in a composite step against the workspace of the calling job and "$/path" against the repository of the composite action.
			// https://github.com/actions/runner/blob/4f3a1023d8715cf4e18d94a16429ba99901182ac/src/Runner.Worker/ActionManager.cs#L855-L866
			target := pathInThisRepository{path: path, known: true}
			help := "check out the repository of this action in the calling job"
			if reference, expressible := target.selfRepositoryReference(); expressible {
				help = fmt.Sprintf("write \"%s\" to run the action from the repository of this action at the same revision", reference)
			}
			return []reporting.StepFinding{workspaceRelativeUsesFinding(step, uses, target, WorkspacePathWithoutAKnownCheckoutCode, severity.Warning,
				fmt.Sprintf("\"%s\" reads the workspace of the calling job, which holds what the caller checked out", uses.Value), help)}
		},
	}
}

func declaredInActionManifest(step workflows.BoundStep) bool {
	if !step.Present() || step.DeclaringJob() != "" {
		return false
	}
	manifestSteps, found := step.Workflow().Job("")
	return found && manifestSteps.ID == nil
}

func workspaceRelativeUses(step workflows.BoundStep, localActionSources configuration.LocalActionSources) (uses *definition.String, path string, readsWorkspace bool) {
	uses, path, readsWorkspace = pathInTheRunnerWorkspace(step)
	if !readsWorkspace {
		return nil, "", false
	}
	if directory, err := actionmeta.NormalizeLocalActionDirectory("./" + path); err == nil {
		if _, mapped := localActionSources[directory]; mapped {
			return nil, "", false
		}
	}
	return uses, path, true
}

func pathInTheRunnerWorkspace(step workflows.BoundStep) (uses *definition.String, path string, namesWorkspacePath bool) {
	action, isAction := step.Action()
	if !isAction || action.Uses == nil || action.Uses.ContainsExpression() {
		return nil, "", false
	}
	path, namesWorkspacePath = strings.CutPrefix(action.Uses.Value, "./")
	if !namesWorkspacePath {
		path, namesWorkspacePath = strings.CutPrefix(action.Uses.Value, `.\`)
	}
	return action.Uses, path, namesWorkspacePath
}

func workspacePathsWithoutAKnownCheckout(job workflows.BoundJob, githubHosted bool, localActionSources configuration.LocalActionSources) []reporting.StepFinding {
	var findings []reporting.StepFinding
	workspaceRelativeUsesOfJob(job, githubHosted, localActionSources, func(step workflows.BoundStep, uses *definition.String, target pathInThisRepository, nothingCheckedOut, checkedOutByAnEarlierStep bool) {
		if nothingCheckedOut || checkedOutByAnEarlierStep {
			return
		}
		help := "check out this repository in an earlier step"
		if reference, expressible := target.selfRepositoryReference(); expressible {
			help = fmt.Sprintf("write \"%s\" to run the action from this repository at the revision of the run", reference)
		}
		findings = append(findings, workspaceRelativeUsesFinding(step, uses, target, WorkspacePathWithoutAKnownCheckoutCode, severity.Info,
			fmt.Sprintf("\"%s\" reads the runner workspace, and no earlier step is known to check out this repository there", uses.Value), help))
	})
	return findings
}

const (
	LocalActionBeforeCheckoutCode = "local-action-before-checkout"
	missingLocalActionRuleName    = "missing-local-action"
)

// LocalActionsBeforeCheckout reports a "./path" action that a job on a GitHub-hosted runner uses
// while its workspace is still empty. The runner fails the step: "Can't find 'action.yml',
// 'action.yaml' or 'Dockerfile' under".
func LocalActionsBeforeCheckout(job workflows.BoundJob, githubHosted bool, localActionSources configuration.LocalActionSources) []reporting.StepFinding {
	var findings []reporting.StepFinding
	workspaceRelativeUsesOfJob(job, githubHosted, localActionSources, func(step workflows.BoundStep, uses *definition.String, target pathInThisRepository, nothingCheckedOut, _ bool) {
		if !nothingCheckedOut {
			return
		}
		help := "check out the repository first"
		if reference, expressible := target.selfRepositoryReference(); expressible {
			help = fmt.Sprintf("check out the repository first, or write \"%s\" to run the action from this repository", reference)
		}
		finding := workspaceRelativeUsesFinding(step, uses, target, LocalActionBeforeCheckoutCode, severity.Error,
			fmt.Sprintf("\"%s\" runs from the runner workspace, and no earlier step checks out a repository, so the runner finds no action there", uses.Value), help)
		finding.Rule = missingLocalActionRuleName
		findings = append(findings, finding)
	})
	return findings
}

func workspaceRelativeUsesOfJob(job workflows.BoundJob, githubHosted bool, localActionSources configuration.LocalActionSources, visit func(step workflows.BoundStep, uses *definition.String, target pathInThisRepository, nothingCheckedOut, checkedOutByAnEarlierStep bool)) {
	nothingCheckedOut := githubHosted && job.Container == nil && job.Services == nil && !skippedByTheJobCondition(job)
	var earlier earlierSteps
	report := func(step workflows.BoundStep, nothingCheckedOut bool) {
		if uses, path, readsWorkspace := workspaceRelativeUses(step, localActionSources); readsWorkspace {
			visit(step, uses, repositoryPathAfter(path, earlier), nothingCheckedOut, anEarlierStepChecksOutThisRepository(path, earlier))
		}
	}
	for step := range job.Steps() {
		if parallelSteps, isParallelGroup := step.ParallelSteps(); isParallelGroup {
			for parallelStep := range parallelSteps {
				report(parallelStep, false)
			}
			group := len(earlier.steps)
			earlier.add(step, noParallelGroup)
			for parallelStep := range parallelSteps {
				earlier.add(parallelStep, group)
			}
			nothingCheckedOut = false
			continue
		}
		report(step, nothingCheckedOut && !skippedByItsCondition(step))
		earlier.add(step, noParallelGroup)
		nothingCheckedOut = nothingCheckedOut && (leavesWorkspaceAsItWas(step) || findsNoActionInAnEmptyWorkspace(step))
	}
}

// The runner finds no action in an empty workspace and runs no code of the step.
func findsNoActionInAnEmptyWorkspace(step workflows.BoundStep) bool {
	_, _, namesWorkspacePath := pathInTheRunnerWorkspace(step)
	return namesWorkspacePath
}

func usesBeforeAnyCheckout(job workflows.BoundJob, githubHosted bool, localActionSources configuration.LocalActionSources) map[*definition.String]struct{} {
	beforeAnyCheckout := map[*definition.String]struct{}{}
	workspaceRelativeUsesOfJob(job, githubHosted, localActionSources, func(_ workflows.BoundStep, uses *definition.String, _ pathInThisRepository, nothingCheckedOut, _ bool) {
		if nothingCheckedOut {
			beforeAnyCheckout[uses] = struct{}{}
		}
	})
	return beforeAnyCheckout
}

func leavesWorkspaceAsItWas(step workflows.BoundStep) bool {
	if _, isWait := step.Wait(); isWait {
		return true
	}
	if _, isCancel := step.Cancel(); isCancel {
		return true
	}
	return step.Exec != nil && skippedByItsCondition(step)
}

func skippedByTheJobCondition(job workflows.BoundJob) bool {
	enabled, known := conditions.JobCondition(workflows.Condition(job.If), len(job.Needs) != 0)
	return known && !enabled
}

func skippedByItsCondition(step workflows.BoundStep) bool {
	enabled, known := conditions.Condition(step.Condition())
	return known && !enabled
}

const noParallelGroup = -1

type earlierSteps struct {
	steps         []workflows.BoundStep
	parallelGroup []int
}

func (earlier *earlierSteps) add(step workflows.BoundStep, parallelGroup int) {
	earlier.steps = append(earlier.steps, step)
	earlier.parallelGroup = append(earlier.parallelGroup, parallelGroup)
}

func anEarlierStepChecksOutThisRepository(workspacePath string, earlier earlierSteps) bool {
	return lastCheckoutHolding(workspacePath, earlier) == checkoutOfThisRepository
}

type checkoutBeforeStep uint8

const (
	noCheckoutStep checkoutBeforeStep = iota
	checkoutOfThisRepository
	undeterminedCheckout
)

// The children of a parallel group run at the same time, so two of them that check out into the
// path leave it undetermined.
func lastCheckoutHolding(workspacePath string, earlier earlierSteps) checkoutBeforeStep {
	nothingCheckedOut := noCheckoutStep
	for position := len(earlier.steps) - 1; position >= 0; position-- {
		group := earlier.parallelGroup[position]
		first := position
		for first > 0 && group != noParallelGroup && earlier.parallelGroup[first-1] == group {
			first--
		}
		holding := -1
		for candidate := first; candidate <= position; candidate++ {
			step := earlier.steps[candidate]
			action, isAction := step.Action()
			if !isAction || !isCheckoutAction(action) || skippedByItsCondition(step) {
				continue
			}
			if destination, known := checkoutDestination(action); known && !directoryHolds(destination, workspacePath) {
				nothingCheckedOut = undeterminedCheckout
				continue
			}
			if holding != -1 {
				return undeterminedCheckout
			}
			holding = candidate
		}
		position = first
		if holding == -1 {
			continue
		}
		step := earlier.steps[holding]
		action, _ := step.Action()
		if _, known := checkoutDestination(action); !known || !checksOutThisRepository(action) || !completesBeforeLaterSteps(step, earlier.steps[holding+1:]) ||
			anEarlierBackgroundCheckoutMayFinishLater(workspacePath, earlier.steps[:first], earlier.steps) {
			return undeterminedCheckout
		}
		return checkoutOfThisRepository
	}
	return nothingCheckedOut
}

// A background checkout without a wait before the step can finish after a later checkout and
// replace what it wrote.
func anEarlierBackgroundCheckoutMayFinishLater(workspacePath string, before, earlier []workflows.BoundStep) bool {
	for position, step := range before {
		action, isAction := step.Action()
		if !isAction || !isCheckoutAction(action) || skippedByItsCondition(step) || !conditions.BoolMayBeTrue(workflows.Bool(step.Background)) {
			continue
		}
		if destination, known := checkoutDestination(action); known && !directoryHolds(destination, workspacePath) {
			continue
		}
		if !waitedFor(step, earlier[position+1:]) {
			return true
		}
	}
	return false
}

func completesBeforeLaterSteps(step workflows.BoundStep, laterSteps []workflows.BoundStep) bool {
	enabled, known := conditions.Condition(step.Condition())
	runsAndCompletes := known && enabled && !conditions.BoolMayBeTrue(workflows.Bool(step.ContinueOnError))
	return runsAndCompletes && (!conditions.BoolMayBeTrue(workflows.Bool(step.Background)) || waitedFor(step, laterSteps))
}

type pathInThisRepository struct {
	path  string
	known bool
}

func (p pathInThisRepository) selfRepositoryReference() (reference string, expressible bool) {
	if !p.known {
		return "", false
	}
	return selfRepositoryReference(p.path)
}

func repositoryPathAfter(workspacePath string, earlier earlierSteps) pathInThisRepository {
	return pathInThisRepository{path: workspacePath, known: lastCheckoutHolding(workspacePath, earlier) != undeterminedCheckout}
}

func waitedFor(backgroundStep workflows.BoundStep, laterSteps []workflows.BoundStep) bool {
	return slices.ContainsFunc(laterSteps, func(later workflows.BoundStep) bool {
		wait, isWait := later.Wait()
		if !isWait {
			return false
		}
		if wait.All {
			return true
		}
		if backgroundStep.ID == nil || slices.ContainsFunc(wait.Names, (*definition.String).ContainsExpression) {
			return false
		}
		return slices.ContainsFunc(wait.Names, func(waited *definition.String) bool {
			return waited != nil && sameWaitTarget(waited.Value, backgroundStep.ID.Value)
		})
	})
}

func isCheckoutAction(action *definition.ExecAction) bool {
	name, ref, versioned := strings.Cut(action.Uses.Text(), "@")
	return versioned && ref != "" && strings.EqualFold(name, "actions/checkout")
}

func checksOutThisRepository(action *definition.ExecAction) bool {
	inputs := workflows.ResolvedInputs(action)
	for _, input := range []string{"repository", "ref", "sparse-checkout", "github-server-url"} {
		if value, known := checkoutInput(inputs, input); !known || value != "" {
			return false
		}
	}
	clean, known := checkoutInput(inputs, "clean")
	return known && (clean == "" || strings.EqualFold(clean, "true"))
}

func checkoutDestination(action *definition.ExecAction) (directory string, known bool) {
	directory, known = checkoutInput(workflows.ResolvedInputs(action), "path")
	if !known || strings.Contains(directory, `\`) || strings.HasPrefix(directory, "/") {
		return "", false
	}
	directory = path.Clean(directory)
	if directory == "." {
		return "", true
	}
	if directory == ".." || strings.HasPrefix(directory, "../") {
		return "", false
	}
	return directory, true
}

func directoryHolds(directory, workspacePath string) bool {
	return directory == "" || workspacePath == directory || strings.HasPrefix(workspacePath, directory+"/")
}

func selfRepositoryReference(path string) (reference string, expressible bool) {
	reference = "$/" + path
	local, parsed := callreferences.SelfRepositoryLocal(reference)
	return reference, parsed && local == "./"+path
}

func workspaceRelativeUsesFinding(step workflows.BoundStep, uses *definition.String, target pathInThisRepository, code string, level severity.Severity, statement, help string) reporting.StepFinding {
	finding := reporting.StepFinding{Code: code, Severity: level, Message: statement, Help: help, Start: sourcetext.ZeroIfNil(uses.Pos), Step: step}
	reference, expressible := target.selfRepositoryReference()
	replaced, endsWithThePath := strings.CutSuffix(uses.Value, target.path)
	source := step.Workflow().ScalarSource(uses)
	if !expressible || !endsWithThePath || !strings.HasPrefix(replaced, "./") || !strings.HasSuffix(replaced, "/") || source == nil || source.RepeatedByAnotherKey || !strings.HasPrefix(source.Value, replaced) {
		return finding
	}
	length := utf8.RuneCountInString(strings.TrimSuffix(replaced, "/"))
	start, startKnown := source.Position(1, 1)
	end, endKnown := source.EndPos(1, length+1)
	if !startKnown || !endKnown || end.Line != start.Line || end.Column != start.Column+length {
		return finding
	}
	finding.Fixes = []results.Fix{{
		Description: fmt.Sprintf("Write \"%s\"", reference), Applicability: applicability.Suggested,
		Edits: []results.Edit{{Start: *start, End: *end, Replacement: "$"}},
	}}
	return finding
}
