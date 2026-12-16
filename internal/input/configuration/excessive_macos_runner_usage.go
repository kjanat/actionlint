package configuration

import (
	"errors"

	"actionlint.kjanat.dev/v2/internal/input/configuration/configdecode"
)

const excessiveMacOSRunnerUsageRule = "excessive-macos-runner-usage"

// DefaultMaxMacOSJobsPerMatrix is the concurrent macOS job limit of the GitHub Free, Pro and Team plans.
// https://docs.github.com/en/actions/reference/limits#job-concurrency-limits-for-github-hosted-runners
const DefaultMaxMacOSJobsPerMatrix = 5

type ExcessiveMacOSRunnerUsageOptions struct {
	MaxMacOSJobsPerMatrix int `yaml:"max-macos-jobs-per-matrix,omitempty" jsonschema:"minimum=1,default=5,description=Largest number of macOS jobs that one job matrix may start in a workflow run. The default 5 is the concurrent macOS job limit on GitHub plans below Enterprise."`
}

func (options *ExcessiveMacOSRunnerUsageOptions) DecodeConfig(value any) error {
	mapping, ok := value.(map[string]any)
	if !ok {
		return errors.New(excessiveMacOSRunnerUsageRule + " options must be a mapping")
	}
	type plain ExcessiveMacOSRunnerUsageOptions
	var next plain
	if err := configdecode.Decode(value, &next); err != nil {
		return err
	}
	if _, set := mapping["max-macos-jobs-per-matrix"]; set && next.MaxMacOSJobsPerMatrix < 1 {
		return configdecode.At("max-macos-jobs-per-matrix", errors.New("max-macos-jobs-per-matrix must be at least 1"))
	}
	*options = ExcessiveMacOSRunnerUsageOptions(next)
	return nil
}

func (options ExcessiveMacOSRunnerUsageOptions) MacOSJobLimit() int {
	if options.MaxMacOSJobsPerMatrix == 0 {
		return DefaultMaxMacOSJobsPerMatrix
	}
	return options.MaxMacOSJobsPerMatrix
}

func (cfg *Config) MaxMacOSJobsPerMatrix() (int, error) {
	options := ExcessiveMacOSRunnerUsageOptions{}
	if cfg == nil {
		return options.MacOSJobLimit(), nil
	}
	configured, err := cfg.Lint.Rules.RuleOptions(excessiveMacOSRunnerUsageRule)
	if err == nil && configured != nil {
		err = options.DecodeConfig(configured)
	}
	if err != nil {
		return 0, err
	}
	return options.MacOSJobLimit(), nil
}
