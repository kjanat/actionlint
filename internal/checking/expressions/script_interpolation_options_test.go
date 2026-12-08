package expressions

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking/rules/correctness"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/configuration/ruleconfig"
	"actionlint.kjanat.dev/v2/internal/model/rule"
)

func TestConfiguredScriptInterpolationOptions(t *testing.T) {
	t.Parallel()
	rules, err := configuration.NewRuleSet([]rule.Declaration{{
		Name: correctness.ScriptInterpolationRule.Name, Category: "correctness", Maturity: "stable",
		Options: correctness.ScriptInterpolationRule.Options,
	}})
	if err != nil {
		t.Fatal(err)
	}
	sha := []string{"github", "sha"}
	if configuredScriptInterpolationOptions(nil).AllowsSpelledExpressionReferencePath(sha) {
		t.Error("absent configuration allowed github.sha")
	}
	configured, err := rules.ParseConfig([]byte("lint: {rules: {correctness: {script-interpolation: {level: error, options: {allow-expressions: [github.sha]}}}}}"))
	if err != nil {
		t.Fatal(err)
	}
	if !configuredScriptInterpolationOptions(configured).AllowsSpelledExpressionReferencePath(sha) {
		t.Error("configured github.sha was not allowed")
	}
	unloadable, err := rules.ParseConfig([]byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	setting, err := ruleconfig.NewSetting("error", map[string]any{"allow-expressions": []any{"github.sha", "github.*"}})
	if err != nil {
		t.Fatal(err)
	}
	unloadable.Lint.Rules.Correctness = ruleconfig.NewGroup("", "", map[string]ruleconfig.Setting{"script-interpolation": setting})
	if configuredScriptInterpolationOptions(unloadable).AllowsSpelledExpressionReferencePath(sha) {
		t.Error("unloadable options allowed github.sha")
	}
}
