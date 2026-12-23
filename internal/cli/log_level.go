package cli

import (
	"actionlint.kjanat.dev/v2/internal/base/loglevel"
	"actionlint.kjanat.dev/v2/internal/cli/exitcode"
)

// resolveLogLevel runs once the flags and the environment are known, and again
// after the configuration file has filled in the sources of the level.
func (a *commandApp) resolveLogLevel() error {
	level := loglevel.Info
	if a.set["log-level"] {
		parsed, err := loglevel.Parse(a.opts.logLevel)
		if err != nil {
			return exitcode.UsageError{Cause: err}
		}
		level = parsed
	}
	if a.inv.Render.Quiet {
		level = loglevel.QuieterOf(level, loglevel.Warn)
	}
	if a.quietRequestedOnCommandLine() {
		a.inv.Check.Verbose, a.inv.Check.Debug = false, false
	}
	a.inv.Check.LogLevel = level
	return nil
}

func (c checkInvocation) deprecationWarnings() []string {
	if c.LogLevel.PermitsWarningMessages() {
		return c.Deprecations
	}
	return nil
}

func (a *commandApp) quietRequestedOnCommandLine() bool {
	return a.anySet("quiet", "q") && a.inv.Render.Quiet
}
