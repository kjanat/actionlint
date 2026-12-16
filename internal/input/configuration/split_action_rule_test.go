package configuration_test

import (
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
)

const (
	actionRuleSplitError     = `rule "action" was split into one rule ID per action check; use the rule IDs listed at https://github.com/kjanat/actionlint/blob/master/docs/config-migration.md#action-rule-split`
	actionMissingFileCodeErr = `rule "action" was split into one rule ID per action check; diagnostic code "missing-file" belongs to rule "missing-file"; see https://github.com/kjanat/actionlint/blob/master/docs/config-migration.md#action-rule-split`
)

func TestActionRuleSelectorsNameTheSplit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, config, location, want string
	}{
		{"level", "lint: {rules: {correctness: {action: off}}}", "lint.rules.correctness", actionRuleSplitError},
		{"override level", "overrides: [{includes: [a.yml], lint: {rules: {correctness: {action: off}}}}]", "lint.rules.correctness", actionRuleSplitError},
		{"disable", "lint: {rules: {disable: [action]}}", "lint.rules.disable", actionRuleSplitError},
		{"ignore", "ignores: [{rule: action, file: action.yml}]", "ignores", actionRuleSplitError},
		{"ignore with code", "ignores: [{rule: action/missing-file, file: action.yml}]", "ignores", actionMissingFileCodeErr},
		{"forbidden suppression rules", "lint: {rules: {conventions: {forbidden-suppression: {level: on, options: {rules: [action]}}}}}", "rules", actionRuleSplitError},
		{"fail-on-rules", "lint: {dependencies: {fail-on-rules: [action]}}", "fail-on-rules", actionRuleSplitError},
		{"fail-on-rules with code", "lint: {dependencies: {fail-on-rules: [action/missing-file]}}", "fail-on-rules", actionMissingFileCodeErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rules := checking.ConfigurationRules()
			cfg, err := rules.ParseConfig([]byte(tc.config))
			if err == nil {
				_, err = rules.ResolveRules(configuration.Presets{}, cfg)
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), tc.location) {
				t.Fatalf("got %v, want %q at %s", err, tc.want, tc.location)
			}
		})
	}
}

func TestProgrammaticOverrideNamesTheActionRuleSplit(t *testing.T) {
	t.Parallel()
	rules := checking.ConfigurationRules()
	cfg, err := rules.ParseConfig([]byte("overrides: [{includes: [a.yml], lint: {}}]"))
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Overrides[0].Lint.Rules.DecodeConfig(map[string]any{"correctness": map[string]any{"action": "off"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := rules.ResolveRules(configuration.Presets{}, cfg); err == nil || err.Error() != "lint.rules.correctness: "+actionRuleSplitError {
		t.Fatalf("got %v, want %q", err, "lint.rules.correctness: "+actionRuleSplitError)
	}
}

func TestDisallowSuppressionsNamesTheActionRuleSplit(t *testing.T) {
	t.Parallel()
	if _, err := checking.ConfigurationRules().DisallowSuppressions("all", "action"); err == nil || err.Error() != actionRuleSplitError {
		t.Fatalf("got %v, want %q", err, actionRuleSplitError)
	}
}
