package configuration

import (
	"fmt"
	"strconv"

	"actionlint.kjanat.dev/v2/internal/base/loglevel"
	"actionlint.kjanat.dev/v2/internal/input/configuration/configdecode"
	"actionlint.kjanat.dev/v2/internal/model/outputformat"
)

// OutputFormats lists the diagnostic representations selected by default.
type OutputFormats []string

// OutputConfig supplies defaults for command-line reporting.
type OutputConfig struct {
	// Formats selects diagnostic representations in order. Omission uses the CLI default.
	Formats OutputFormats `yaml:"formats,omitempty" jsonschema:"nullable"`
	// LogLevel selects the messages that actionlint prints about its own run: info, warn, error or silent.
	LogLevel *string `yaml:"log-level,omitempty" jsonschema:"nullable,enum=info,enum=warn,enum=error,enum=silent"`
	// Summary controls the final summary.
	Summary *bool `yaml:"summary,omitempty" jsonschema:"nullable"`
	// NetworkStats controls the network statistics report.
	NetworkStats *bool `yaml:"network-stats,omitempty" jsonschema:"nullable"`
	// Quiet has the same effect as log-level warn.
	Quiet *bool `yaml:"quiet,omitempty" jsonschema:"nullable"`
}

func (c *OutputConfig) DecodeConfig(value any) error {
	type plain OutputConfig
	var next plain
	if err := configdecode.Decode(value, &next); err != nil {
		return err
	}
	for i, name := range next.Formats {
		if !outputformat.Valid(name) {
			return configdecode.At("formats", configdecode.At(strconv.Itoa(i), fmt.Errorf("unknown output format %q", name)))
		}
	}
	if next.LogLevel != nil {
		if _, err := loglevel.Parse(*next.LogLevel); err != nil {
			return configdecode.At("log-level", err)
		}
	}
	*c = OutputConfig(next)
	return nil
}
