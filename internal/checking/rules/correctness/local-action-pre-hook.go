package correctness

import (
	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/checking/rules/reporting"
	"actionlint.kjanat.dev/v2/internal/checking/workflowvisit"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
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
	Walker: func(_ define.RuleInputs, base workflowvisit.Base) workflowvisit.Rule {
		return &localActionPreHook{base}
	},
}

type localActionPreHook struct{ workflowvisit.Base }

func (r *localActionPreHook) ReportSkippedLocalPreHook(step workflows.BoundStep) {
	action, _ := step.Action()
	r.Errorf(reporting.SourcePosition(action.Uses), "the runner skips the pre-hook of local action %q", action.Uses.Text())
}
