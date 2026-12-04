package checking

import (
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/configuration/rulebinding"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/results/finding"
	"actionlint.kjanat.dev/v2/internal/results/policy"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

func TestRuleSelectionsUseEachEntryConfiguration(t *testing.T) {
	t.Parallel()
	rules := ConfigurationRules()
	batch := func(source string, presets configuration.Presets) *policy.Batch {
		t.Helper()
		parsed, err := rules.ParseConfig([]byte(source))
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := rules.ResolveSettings(presets, parsed)
		if err != nil {
			t.Fatal(err)
		}
		return &policy.Batch{Processor: policy.Processor{RuleSet: rules}, Policy: policy.DocumentInputs{Scope: rulebinding.NewRegistry(rules).Prepare(cfg, cfg, cfg)}}
	}
	result := analysisResult{files: []analyzedFile{
		{
			rules:       []rule.Descriptor{{Name: "expression"}, {Name: "errexit-status", Maturity: rule.NurseryMaturity}},
			errors:      []*finding.Finding{{Rule: "script-interpolation"}, {Rule: "expression"}},
			publication: batch("{lint: {rules: {correctness: {script-interpolation: warn}}}}", configuration.Presets{}),
		},
		{
			rules:       []rule.Descriptor{{Name: "expression", Maturity: rule.StableMaturity}, {Name: "errexit-status", Maturity: rule.NurseryMaturity}},
			publication: batch("{}", configuration.Presets{Strict: true, Experimental: new(true)}),
		},
		{rules: []rule.Descriptor{{Name: "id"}}},
	}}
	want := []report.RuleSelection{
		{Rule: "errexit-status", Maturity: "nursery", Level: "off", Source: "default"},
		{Rule: "errexit-status", Maturity: "nursery", Level: "warn", Source: "--experimental=true"},
		{Rule: "expression", Maturity: "stable", Level: "on", Source: "--strict"},
		{Rule: "expression", Maturity: "stable", Level: "on", Source: "default"},
		{Rule: "script-interpolation", Maturity: "stable", Level: "warn", Source: "lint.rules.correctness.script-interpolation"},
	}
	if got := result.ruleSelections(); !slices.Equal(got, want) {
		t.Fatalf("ruleSelections() = %+v\nwant %+v", got, want)
	}
}
