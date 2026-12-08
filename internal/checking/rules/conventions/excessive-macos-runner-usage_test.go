package conventions_test

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/checking/rules/conventions"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/configuration/ruleconfig"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
)

func TestExcessiveMacOSRunnerUsageIgnoresAbsentWorkflow(t *testing.T) {
	t.Parallel()
	if findings := conventions.ExcessiveMacOSRunnerUsage(workflows.BoundWorkflow{}, nil, 1); findings != nil {
		t.Fatalf("absent workflow produced findings: %+v", findings)
	}
}

func TestExcessiveMacOSRunnerUsagePrepareReadsLimit(t *testing.T) {
	t.Parallel()
	prepare := conventions.ExcessiveMacOSRunnerUsageRule.Prepare
	configured, err := checking.ConfigurationRules().ParseConfig([]byte("lint: {rules: {conventions: {excessive-macos-runner-usage: {level: on, options: {max-macos-jobs-per-matrix: 9}}}}}"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		cfg  *configuration.Config
		want int
	}{
		{"no configuration", nil, configuration.DefaultMaxMacOSJobsPerMatrix},
		{"configured limit", configured, 9},
	} {
		outcome, err := prepare(define.RuleInputs{Config: tc.cfg})
		prepared, ok := outcome.(define.PreparedInputs)
		if err != nil || !ok || prepared.RuleInputs.MaxMacOSJobsPerMatrix != tc.want {
			t.Fatalf("%s: outcome=%+v err=%v, want limit %d", tc.name, outcome, err, tc.want)
		}
	}
	setting, err := ruleconfig.NewSetting("on", map[string]any{"max-macos-jobs-per-matrix": -1})
	if err != nil {
		t.Fatal(err)
	}
	invalid := &configuration.Config{}
	invalid.Lint.Rules.Conventions = ruleconfig.NewGroup("", "", map[string]ruleconfig.Setting{"excessive-macos-runner-usage": setting})
	if err := checking.ConfigurationRules().ValidateRuleNames(invalid); err == nil {
		t.Fatal("validation accepted a negative limit")
	}
	if outcome, err := prepare(define.RuleInputs{Config: invalid}); err == nil {
		t.Fatalf("prepare accepted a negative limit: %+v", outcome)
	}
}
