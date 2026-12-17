package correctness

import (
	"fmt"
	"iter"
	"strings"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/checking/rules/reporting"
	"actionlint.kjanat.dev/v2/internal/model/severity"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/results/finding"
)

var ParallelStepsRule = &define.Rule{
	Name:        "parallel-steps",
	Description: "Validate background-step references and restrictions within parallel groups",
	Category:    "correctness",
	Subcategory: "steps",
	Recommended: true,
	Help:        "Fix the background-step names and the wait and cancel references.",
	Checks:      define.Fixed(define.Checks{Job: ParallelSteps}),
}

type earlierStep struct {
	id         string
	background bool
}

type parallelCheck struct {
	reporting.Collector
	earlier    []earlierStep
	inParallel map[sourcetext.Reference]struct{}
}

func ParallelSteps(job workflows.BoundJob) []reporting.StepFinding {
	rule := &parallelCheck{inParallel: map[sourcetext.Reference]struct{}{}}
	for step := range job.AllSteps() {
		rule.Step = step
		rule.checkStep(step)
	}
	return rule.Findings
}

func (rule *parallelCheck) checkStep(n workflows.BoundStep) {
	// checkParallelChildren already reports a wait or cancel step inside a 'parallel' group.
	_, insideParallel := rule.inParallel[n.Reference()]
	if e, ok := n.Wait(); ok {
		// A step with both "wait" and "wait-all" has no kind, and the syntax check reports the two keys.
		if !insideParallel && !e.All {
			for _, name := range e.Names {
				rule.checkRef("wait", name, n)
			}
		}
	} else if e, ok := n.Cancel(); ok {
		if !insideParallel {
			rule.checkRef("cancel", e.Name, n)
		}
	} else if e, ok := n.ParallelSteps(); ok {
		rule.checkParallelChildren(e)
	}

	// A child of a parallel group cannot become a separately addressable background step. Its
	// "background" key is invalid and the group itself implicitly waits for all children.
	// GitHub loads a wait or cancel for a child of a parallel group. The group already waited for
	// the child, so the wait returns at once (runs 49962079822 and 49962079790 of
	// kjanat/actionlint-rs).
	if n.ID != nil && !n.ID.ContainsExpression() {
		rule.earlier = append(rule.earlier, earlierStep{id: n.ID.Text(), background: !insideParallel && isBackgroundStep(n)})
	}
}

func (rule *parallelCheck) checkParallelChildren(steps iter.Seq[workflows.BoundStep]) {
	for s := range steps {
		rule.inParallel[s.Reference()] = struct{}{}
		if s.Background != nil {
			rule.Errorf(s.Background.Pos, "\"background\" is not allowed for a step inside a \"parallel\" group because the group's steps already run in the background")
		}
		if e, ok := s.Wait(); ok {
			kind := "wait"
			if e.All {
				kind = "wait-all"
			}
			rule.Errorf(s.Pos, "%q step is not allowed inside a \"parallel\" group", kind)
		} else if _, ok := s.Cancel(); ok {
			rule.Errorf(s.Pos, "\"cancel\" step is not allowed inside a \"parallel\" group")
		} else if _, ok := s.ParallelSteps(); ok {
			rule.Errorf(s.Pos, "\"parallel\" step cannot be nested in another \"parallel\" step")
		}
	}
}

// The checks follow validateTargetStepId of the workflow parser:
// https://github.com/actions/languageservices/blob/8e5973b4c9a14ebd526a44799823ac168dbcd291/workflow-parser/src/model/converter/steps.ts#L299
func (rule *parallelCheck) checkRef(key string, ref *definition.String, step workflows.BoundStep) {
	if ref == nil || ref.Value == "" || ref.ContainsExpression() {
		// Empty values come from an already reported parse error, and expression step IDs
		// cannot be resolved statically.
		return
	}
	name := ref.Value
	if strings.HasPrefix(name, "__") {
		rule.reportRef(ref, "reference-to-reserved-step-id", severity.Error, "%s refers to %q, and GitHub Actions reserves step IDs that start with \"__\"", key, name)
		return
	}
	if step.ID != nil && strings.EqualFold(step.ID.Text(), name) {
		rule.reportRef(ref, "step-references-itself", severity.Error, "%s refers to its own step %q, and GitHub Actions rejects that", key, name)
		return
	}
	var exact, otherCase *earlierStep
	for i := len(rule.earlier) - 1; i >= 0; i-- {
		earlier := &rule.earlier[i]
		if exact == nil && sameWaitTarget(name, earlier.id) {
			exact = earlier
		}
		if otherCase == nil && !sameWaitTarget(name, earlier.id) && strings.EqualFold(name, earlier.id) {
			otherCase = earlier
		}
	}
	switch {
	case exact == nil && otherCase != nil:
		finding := rule.reportRef(ref, "reference-to-step-not-in-background", severity.Warning, "%s refers to %q, and the runner compares step IDs with their case, so it finds no background step to %s", key, name, key)
		finding.Help = fmt.Sprintf("write %q", otherCase.id)
	case exact == nil:
		rule.reportRef(ref, "reference-to-unknown-step", severity.Error, "%q is not the ID of a preceding background step. \"wait\" and \"cancel\" steps can only refer to an earlier step that has \"background: true\"", name)
	case !exact.background:
		// The runner ignores a target without a background task:
		// https://github.com/actions/runner/blob/34c96b712197f3952e87e3c45135824c8d3b96ab/src/Runner.Worker/BackgroundStepCoordinator.cs#L312-L314
		finding := rule.reportRef(ref, "reference-to-step-not-in-background", severity.Warning, "%s refers to step %q, which does not run in the background, so the runner has nothing to %s", key, name, key)
		finding.Help = "set background: true on that step"
	}
}

func (rule *parallelCheck) reportRef(ref *definition.String, code string, level severity.Severity, format string, args ...any) *reporting.StepFinding {
	rule.Findings = append(rule.Findings, reporting.StepFinding{
		Finding: finding.Finding{Code: code, Severity: level, Message: fmt.Sprintf(format, args...), Start: sourcetext.ZeroIfNil(ref.Pos)},
		Step:    rule.Step,
	})
	return &rule.Findings[len(rule.Findings)-1]
}

// GitHub compares the name of a wait with a step ID as written: a wait for CHECKOUT finishes at
// once and does not wait for the step with id: checkout (runs 49961001182 and 49961001161 of
// kjanat/actionlint-rs).
func sameWaitTarget(name, id string) bool {
	return name == id
}

func isBackgroundStep(s workflows.BoundStep) bool {
	return s.Background != nil && s.Background.Value
}
