package rule

import "testing"

const splitGuide = "https://github.com/kjanat/actionlint/blob/master/docs/config-migration.md#action-rule-split"

func TestSplitRuleErrorListsReplacements(t *testing.T) {
	t.Parallel()
	const want = `rule "action" was split into one rule ID per action check; use the rule IDs listed at ` + splitGuide
	for _, selector := range []string{"action", "action/", "action/unknown-code", "action/invalid-input-id"} {
		if err := SplitRuleError(selector); err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %q", selector, err, want)
		}
	}
	for _, selector := range []string{"", "actions", "invalid-action-reference", "missing-file/action", "plugin/action"} {
		if err := SplitRuleError(selector); err != nil {
			t.Errorf("%s: got %v, want nil", selector, err)
		}
	}
}

func TestSplitRuleErrorNamesTheReplacementRule(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ code, rule string }{
		{"invalid-reference", "invalid-action-reference"},
		{"missing-file", "missing-file"},
		{"invalid-dockerfile", "invalid-dockerfile"},
		{"unknown-input", "unknown-input"},
		{"required-input", "required-input"},
		{"deprecated-input", "deprecated-input"},
		{"runtime-removed", "action-runtime"},
		{"invalid-branding-color", "action-branding"},
		{"empty-deprecation-message", "action-input-deprecation"},
		{"metadata-read", "action-metadata-read"},
		{"yaml-anchor", "syntax-check"},
		{"duplicate-step-id", "id"},
		{"missing-shell", "shell-name"},
		{"reusable-workflow", "workflow-call"},
		{"expression-syntax", "expression-syntax"},
		{"expression-reference", "expression-reference"},
		{"expression-type", "expression-type"},
		{"json-member-collision", "expression-call"},
		{"expression-context", "context-availability"},
	} {
		want := `rule "action" was split into one rule ID per action check; diagnostic code "` + tc.code + `" belongs to rule "` + tc.rule + `"; see ` + splitGuide
		if err := SplitRuleError("action/" + tc.code); err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %q", tc.code, err, want)
		}
	}
}
