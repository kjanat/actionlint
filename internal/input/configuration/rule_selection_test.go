package configuration_test

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/model/rule"
)

func TestRuleSelectionNamesTheDecidingSetting(t *testing.T) {
	t.Parallel()
	registration := configuration.RuleRegistration{Declaration: rule.Declaration{Descriptor: rule.Descriptor{Name: "plugin-check", Category: "correctness", Maturity: "stable", Recommended: true}, Scope: rule.CallerConfiguration}}
	rules, err := checking.ConfigurationRules().WithRegisteredRules(registration)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		config  string
		presets configuration.Presets
		rule    string
		want    configuration.RuleSelection
	}{
		{"{}", configuration.Presets{}, "script-interpolation", configuration.RuleSelection{Level: "on", Source: "default"}},
		{"{}", configuration.Presets{}, "errexit-status", configuration.RuleSelection{Level: "off", Source: "default"}},
		{"{}", configuration.Presets{}, "job-timeout", configuration.RuleSelection{Level: "off", Source: "policy.require-job-timeout"}},
		{"{lint: {rules: {preset: none}}}", configuration.Presets{}, "script-interpolation", configuration.RuleSelection{Level: "off", Source: "lint.rules.preset=none"}},
		{"{}", configuration.Presets{Strict: true}, "script-interpolation", configuration.RuleSelection{Level: "on", Source: "--strict"}},
		{"{}", configuration.Presets{Experimental: new(true)}, "errexit-status", configuration.RuleSelection{Level: "warn", Source: "--experimental=true"}},
		{"{lint: {experimental: true}}", configuration.Presets{}, "errexit-status", configuration.RuleSelection{Level: "warn", Source: "lint.experimental=true"}},
		{"{lint: {rules: {nursery: {preset: all}}}}", configuration.Presets{}, "errexit-status", configuration.RuleSelection{Level: "warn", Source: "lint.rules.nursery.preset=all"}},
		{"{lint: {rules: {nursery: error}}}", configuration.Presets{}, "errexit-status", configuration.RuleSelection{Level: "error", Source: "lint.rules.nursery.level=error"}},
		{"{lint: {rules: {nursery: {preset: none}}}}", configuration.Presets{Experimental: new(true)}, "errexit-status", configuration.RuleSelection{Level: "off", Source: "lint.rules.nursery.preset=none"}},
		{"{lint: {rules: {nursery: error}}}", configuration.Presets{Experimental: new(false)}, "errexit-status", configuration.RuleSelection{Level: "off", Source: "--experimental=false"}},
		{"{lint: {experimental: false, rules: {nursery: error}}}", configuration.Presets{}, "errexit-status", configuration.RuleSelection{Level: "off", Source: "lint.experimental=false"}},
		{"{lint: {rules: {correctness: {preset: none}}}}", configuration.Presets{}, "script-interpolation", configuration.RuleSelection{Level: "off", Source: "lint.rules.correctness.preset=none"}},
		{"{lint: {rules: {correctness: warn}}}", configuration.Presets{}, "script-interpolation", configuration.RuleSelection{Level: "warn", Source: "lint.rules.correctness.level=warn"}},
		{"{lint: {rules: {correctness: {script-interpolation: info}}}}", configuration.Presets{Strict: true}, "script-interpolation", configuration.RuleSelection{Level: "info", Source: "lint.rules.correctness.script-interpolation"}},
		{"{lint: {rules: {external: {shellcheck: warn}}}}", configuration.Presets{}, "shellcheck", configuration.RuleSelection{Level: "warn", Source: "lint.rules.external.shellcheck"}},
		{"{lint: {rules: {plugins: {plugin-check: warn}}}}", configuration.Presets{}, "plugin-check", configuration.RuleSelection{Level: "warn", Source: "lint.rules.plugins.plugin-check"}},
		{"{lint: {rules: {disable: [script-interpolation]}}}", configuration.Presets{Strict: true}, "script-interpolation", configuration.RuleSelection{Level: "off", Source: "lint.rules.disable"}},
		{"{lint: {enabled: false}}", configuration.Presets{Strict: true}, "script-interpolation", configuration.RuleSelection{Level: "off", Source: "lint.enabled=false"}},
	} {
		cfg, err := rules.ParseConfig([]byte(tc.config))
		if err != nil {
			t.Fatalf("%s: %v", tc.config, err)
		}
		resolved, err := rules.ResolveSettings(tc.presets, cfg)
		if err != nil {
			t.Fatalf("%s: %v", tc.config, err)
		}
		if got := rules.Selection(resolved, tc.rule); got != tc.want {
			t.Errorf("%s with %+v for %s: got %+v, want %+v", tc.config, tc.presets, tc.rule, got, tc.want)
		}
		if tc.presets == (configuration.Presets{}) {
			if got := rules.Selection(cfg, tc.rule); got != tc.want {
				t.Errorf("unresolved %s for %s: got %+v, want %+v", tc.config, tc.rule, got, tc.want)
			}
		}
	}
	for _, name := range []string{"script-interpolation", "unknown-rule"} {
		if got, want := rules.Selection(nil, name), (configuration.RuleSelection{Level: "on", Source: "default"}); got != want {
			t.Errorf("%s without configuration: got %+v, want %+v", name, got, want)
		}
	}
	if got, want := rules.Selection(nil, "errexit-status"), (configuration.RuleSelection{Level: "off", Source: "default"}); got != want {
		t.Errorf("nursery rule without configuration: got %+v, want %+v", got, want)
	}
}

func TestRuleSelectionMatchesDiagnosticLevelAfterResolution(t *testing.T) {
	t.Parallel()
	rules := checking.ConfigurationRules()
	for _, tc := range []struct {
		name   string
		change func(*configuration.Config)
		want   configuration.RuleSelection
	}{
		{"lint disabled", func(cfg *configuration.Config) { cfg.Lint.Enabled = new(false) }, configuration.RuleSelection{Level: "off", Source: "lint.enabled=false"}},
		{"rule disabled", func(cfg *configuration.Config) { cfg.Lint.Rules.Disable = []string{"script-interpolation"} }, configuration.RuleSelection{Level: "off", Source: "lint.rules.disable"}},
	} {
		parsed, err := rules.ParseConfig([]byte("{lint: {rules: {correctness: {script-interpolation: warn}}}}"))
		if err != nil {
			t.Fatal(err)
		}
		resolved, err := rules.ResolveSettings(configuration.Presets{}, parsed)
		if err != nil {
			t.Fatal(err)
		}
		tc.change(resolved)
		if got := rules.Selection(resolved, "script-interpolation"); got != tc.want || string(got.Level) != string(rules.DiagnosticLevel(resolved, "script-interpolation")) {
			t.Errorf("%s: Selection = %+v, DiagnosticLevel = %s, want %+v", tc.name, got, rules.DiagnosticLevel(resolved, "script-interpolation"), tc.want)
		}
	}
}
