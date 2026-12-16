package rule

import (
	"fmt"
	"maps"
	"strings"
)

const actionRuleSplitGuide = "https://github.com/kjanat/actionlint/blob/master/docs/config-migration.md#action-rule-split"

var formerActionCodeRules = map[string]string{
	"invalid-reference":         "invalid-action-reference",
	"missing-file":              "missing-file",
	"invalid-dockerfile":        "invalid-dockerfile",
	"unknown-input":             "unknown-input",
	"required-input":            "required-input",
	"deprecated-input":          "deprecated-input",
	"runtime-unsupported":       "action-runtime",
	"runtime-removed":           "action-runtime",
	"runtime-deprecated":        "action-runtime",
	"invalid-branding-icon":     "action-branding",
	"invalid-branding-color":    "action-branding",
	"empty-deprecation-message": "action-input-deprecation",
	"metadata-read":             "action-metadata-read",
	"metadata-parse":            "syntax-check",
	"metadata-empty":            "syntax-check",
	"missing-field":             "syntax-check",
	"unexpected-field":          "syntax-check",
	"invalid-field-type":        "syntax-check",
	"duplicate-field":           "syntax-check",
	"nesting-depth":             "syntax-check",
	"expression-forbidden":      "syntax-check",
	"invalid-step":              "syntax-check",
	"conflicting-step-kind":     "syntax-check",
	"missing-step-kind":         "syntax-check",
	"yaml-anchor":               "syntax-check",
	"yaml-alias":                "syntax-check",
	"yaml-tag":                  "syntax-check",
	"invalid-step-id":           "id",
	"duplicate-step-id":         "id",
	"missing-shell":             "shell-name",
	"reusable-workflow":         "workflow-call",
	"expression-syntax":         "expression-syntax",
	"expression-reference":      "expression-reference",
	"expression-type":           "expression-type",
	"expression-call":           "expression-call",
	"json-member-collision":     "expression-call",
	"expression-context":        "context-availability",
}

func FormerActionCodeRules() map[string]string {
	return maps.Clone(formerActionCodeRules)
}

func SplitRuleError(selector string) error {
	name, code, qualified := strings.Cut(selector, "/")
	if name != "action" {
		return nil
	}
	if replacement, known := formerActionCodeRules[code]; qualified && known {
		return fmt.Errorf("rule %q was split into one rule ID per action check; diagnostic code %q belongs to rule %q; see %s", name, code, replacement, actionRuleSplitGuide)
	}
	return fmt.Errorf("rule %q was split into one rule ID per action check; use the rule IDs listed at %s", name, actionRuleSplitGuide)
}
