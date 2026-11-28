package correctness

import (
	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/model/rule"
)

var UnusedSuppressionRule = &define.Rule{
	Name:            "unused-suppression",
	Description:     "Report unused inline and configured suppressions",
	Category:        "correctness",
	Subcategory:     "suppressions",
	Recommended:     true,
	Explanation:     "Report inline selectors and configured ignores that match no enabled finding. A partial check reports an ignore only if it checks every file the ignore can select.",
	Help:            "Correct or remove an unused configured ignore. For inline suppressions, run actionlint fix --apply or use the editor quick fix.",
	SupportsActions: true,
	Scope:           rule.SourceConfiguration,
	DefaultLevel:    "info",
	DeclaredBy:      "suppression policy",
}
