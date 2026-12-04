package suspicious

import (
	"path"
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/checking/rules/reporting"
	"actionlint.kjanat.dev/v2/internal/model/contexts/value"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
)

var ConcurrentWorkspaceCheckoutRule = &define.Rule{
	Name:         "concurrent-workspace-checkout",
	Description:  "Report workspace checkouts that run at the same time as another checkout",
	Category:     "suspicious",
	Subcategory:  "steps",
	Maturity:     rule.NurseryMaturity,
	DefaultLevel: "warn",
	Explanation: "Report actions/checkout steps without a path that run at the same time as another actions/checkout step. " +
		"A checkout without a path writes into $GITHUB_WORKSPACE. " +
		"When that directory holds no clone of the same repository, the checkout deletes everything in it, including the files of the other checkout. " +
		"The clean input does not prevent the deletion. " +
		"Two steps run at the same time when they share a parallel group, or when the first has background: true and no wait or wait-all step for it comes before the second.",
	Help: "Run the checkouts one after another, or give each checkout its own path.",
	Examples: []rule.Example{rule.WorkflowExample("",
		"    steps:\n      - parallel:\n          - uses: actions/checkout@v6\n          - uses: actions/checkout@v6\n            with: { repository: octo-org/wiki, path: wiki }\n",
		"    steps:\n      - uses: actions/checkout@v6\n      - uses: actions/checkout@v6\n        with: { repository: octo-org/wiki, path: wiki }\n")},
	Checks: define.Fixed(define.Checks{Job: ConcurrentWorkspaceCheckout}),
}

type checkoutStep struct {
	step      workflows.BoundStep
	uses      *definition.String
	workspace bool
}

type backgroundCheckout struct {
	checkoutStep
	id string
}

func ConcurrentWorkspaceCheckout(job workflows.BoundJob) []reporting.StepFinding {
	var findings []reporting.StepFinding
	reported := map[sourcetext.Reference]struct{}{}
	report := func(owner, other checkoutStep) {
		if _, done := reported[owner.step.Reference()]; done {
			return
		}
		reported[owner.step.Reference()] = struct{}{}
		finding := reporting.Warning("concurrent-workspace-checkout", "", owner.uses.Pos,
			"actions/checkout without \"path\" runs at the same time as the checkout at line %d. "+
				"It deletes the contents of $GITHUB_WORKSPACE when the workspace holds no clone of the same repository, including that checkout's files",
			other.uses.Pos.Line)
		finding.Step = owner.step
		findings = append(findings, finding)
	}
	var running []backgroundCheckout
	forget := func(name *definition.String) {
		switch {
		case name == nil:
		case name.ContainsExpression():
			running = nil
		default:
			running = slices.DeleteFunc(running, func(b backgroundCheckout) bool { return b.id == strings.ToLower(name.Value) })
		}
	}
	for step := range job.Steps() {
		if wait, ok := step.Wait(); ok {
			if wait.All {
				running = nil
			}
			for _, name := range wait.Names {
				forget(name)
			}
			continue
		}
		if cancel, ok := step.Cancel(); ok {
			forget(cancel.Name)
			continue
		}
		var started []checkoutStep
		single, isCheckout := checkoutOf(step)
		if children, ok := step.ParallelSteps(); ok {
			for child := range children {
				if checkout, ok := checkoutOf(child); ok {
					started = append(started, checkout)
				}
			}
		} else if isCheckout {
			started = append(started, single)
		}
		for i, checkout := range started {
			concurrent := slices.Concat(started[:i], started[i+1:])
			for _, background := range running {
				concurrent = append(concurrent, background.checkoutStep)
			}
			for _, other := range concurrent {
				if checkout.workspace {
					report(checkout, other)
				}
				if other.workspace {
					report(other, checkout)
				}
			}
		}
		if isCheckout && step.Background != nil && step.Background.Expression == nil && step.Background.Value {
			switch {
			case step.ID == nil:
				running = append(running, backgroundCheckout{checkoutStep: single})
			case !step.ID.ContainsExpression():
				running = append(running, backgroundCheckout{checkoutStep: single, id: strings.ToLower(step.ID.Value)})
			}
		}
	}
	return findings
}

func checkoutOf(step workflows.BoundStep) (checkoutStep, bool) {
	action, ok := step.Action()
	if !ok || action.Uses == nil || action.Uses.Pos == nil || action.Uses.ContainsExpression() {
		return checkoutStep{}, false
	}
	name, ref, versioned := strings.Cut(action.Uses.Value, "@")
	if !versioned || ref == "" || !strings.EqualFold(name, "actions/checkout") {
		return checkoutStep{}, false
	}
	checkout := checkoutStep{step: step, uses: action.Uses}
	target := workflows.ResolvedInputs(action).Lookup("path")
	if target.State() == value.Missing {
		checkout.workspace = true
	} else if text, known := target.ScalarString(); known {
		checkout.workspace = path.Clean(strings.TrimSpace(text)) == "."
	}
	return checkout, true
}
