package configuration_test

import (
	"encoding/json"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/configuration/configdecode"
	"actionlint.kjanat.dev/v2/internal/input/configuration/ruleconfig"
)

func TestExcessiveMacOSRunnerUsageOptions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		options any
		want    int
		invalid bool
	}{
		{"default", map[string]any{}, configuration.DefaultMaxMacOSJobsPerMatrix, false},
		{"null limit", map[string]any{"max-macos-jobs-per-matrix": nil}, 0, true},
		{"configured", map[string]any{"max-macos-jobs-per-matrix": 12}, 12, false},
		{"one", map[string]any{"max-macos-jobs-per-matrix": 1}, 1, false},
		{"zero", map[string]any{"max-macos-jobs-per-matrix": 0}, 0, true},
		{"negative", map[string]any{"max-macos-jobs-per-matrix": -3}, 0, true},
		{"fraction", map[string]any{"max-macos-jobs-per-matrix": json.Number("2.5")}, 0, true},
		{"string", map[string]any{"max-macos-jobs-per-matrix": "6"}, 0, true},
		{"unknown field", map[string]any{"max-jobs": 6}, 0, true},
		{"not a mapping", []any{6}, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var options configuration.ExcessiveMacOSRunnerUsageOptions
			err := options.DecodeConfig(tc.options)
			if tc.invalid {
				if err == nil {
					t.Fatalf("invalid options accepted: %+v", options)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := options.MacOSJobLimit(); got != tc.want {
				t.Fatalf("limit=%d want=%d", got, tc.want)
			}
		})
	}
}

func unvalidatedMacOSJobLimitConfig(t *testing.T, limit int) *configuration.Config {
	t.Helper()
	setting, err := ruleconfig.NewSetting("on", map[string]any{"max-macos-jobs-per-matrix": limit})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &configuration.Config{}
	cfg.Lint.Rules.Conventions = ruleconfig.NewGroup("", "", map[string]ruleconfig.Setting{"excessive-macos-runner-usage": setting})
	if err := checking.ConfigurationRules().ValidateRuleNames(cfg); err == nil {
		t.Fatalf("validation accepted the limit %d", limit)
	}
	return cfg
}

func TestMaxMacOSJobsPerMatrixReadsRuleSetting(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source string
		want         int
	}{
		{"absent", "lint: {rules: {conventions: {excessive-macos-runner-usage: on}}}", configuration.DefaultMaxMacOSJobsPerMatrix},
		{"conventions group", "lint: {rules: {conventions: {excessive-macos-runner-usage: {level: on, options: {max-macos-jobs-per-matrix: 8}}}}}", 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := checking.ConfigurationRules().ParseConfig([]byte(tc.source))
			if err != nil {
				t.Fatal(err)
			}
			got, err := cfg.MaxMacOSJobsPerMatrix()
			if err != nil || got != tc.want {
				t.Fatalf("limit=%d err=%v want=%d", got, err, tc.want)
			}
		})
	}
	var unset *configuration.Config
	if got, err := unset.MaxMacOSJobsPerMatrix(); err != nil || got != configuration.DefaultMaxMacOSJobsPerMatrix {
		t.Fatalf("nil configuration limit=%d err=%v", got, err)
	}
	for _, limit := range []string{"0", "2.5", "'6'"} {
		if _, err := checking.ConfigurationRules().ParseConfig([]byte("lint: {rules: {conventions: {excessive-macos-runner-usage: {level: on, options: {max-macos-jobs-per-matrix: " + limit + "}}}}}")); err == nil {
			t.Fatalf("configuration accepted the limit %s", limit)
		}
	}
	if _, err := unvalidatedMacOSJobLimitConfig(t, 0).MaxMacOSJobsPerMatrix(); err == nil {
		t.Fatal("an unvalidated limit of zero produced a limit")
	}
	var decoded configuration.ExcessiveMacOSRunnerUsageOptions
	if err := configdecode.Decode(map[string]any{"max-macos-jobs-per-matrix": 7}, &decoded); err != nil || decoded.MacOSJobLimit() != 7 {
		t.Fatalf("configdecode did not use DecodeConfig: %+v err=%v", decoded, err)
	}
}
