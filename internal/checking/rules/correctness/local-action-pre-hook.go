package correctness

import (
	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/checking/rules/reporting"
	"actionlint.kjanat.dev/v2/internal/checking/workflowvisit"
	"actionlint.kjanat.dev/v2/internal/model/calls/callreferences"
	"actionlint.kjanat.dev/v2/internal/model/rule"
)

var LocalActionPreHookRule = &define.Rule{
	Name:            "local-action-pre-hook",
	Description:     "Report pre-hooks the runner skips for workspace actions",
	Category:        "correctness",
	Subcategory:     "actions",
	Recommended:     true,
	DefaultLevel:    "warn",
	SupportsActions: true,
	Scope:           rule.CompositeConfiguration,
	Explanation:     "The runner skips the pre-stage of actions invoked with ./, including composite actions with resolved repository pre-steps.",
	Help:            "Run the initialization explicitly or call the action by repository and ref.",
	Checks:          define.Fixed(define.Checks{ActionInvocation: checkLocalActionPreHook}),
}

func checkLocalActionPreHook(call workflowvisit.ActionInvocation) []reporting.StepFinding {
	if call.ReferenceForm != callreferences.FormWorkspace || !call.HasPreStep {
		return nil
	}
	action, _ := call.Step.Action()
	var report reporting.Collector
	report.Errorf(reporting.SourcePosition(action.Uses), "the runner skips the pre-hook of local action %q", action.Uses.Text())
	return report.Findings
}
