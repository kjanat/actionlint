package suspicious

import "actionlint.kjanat.dev/v2/internal/checking/define"

var ActionLifecycleConditionRule = &define.Rule{
	Name:            "action-lifecycle-condition",
	Description:     "Report pre-if and post-if in action metadata without the script they guard",
	Category:        "suspicious",
	Subcategory:     "actions",
	Recommended:     true,
	DefaultLevel:    "warn",
	SupportsActions: true,
	Explanation:     "The runner reads runs.pre-if and runs.post-if of every JavaScript and Docker action, and evaluates each only when the action has the script it guards: runs.pre and runs.post in a JavaScript action, runs.pre-entrypoint and runs.post-entrypoint in a Docker action. A condition without its script loads and has no effect.",
	Help:            "Add the pre or post script, or remove the condition.",
	DeclaredBy:      "action metadata traversal",
}
