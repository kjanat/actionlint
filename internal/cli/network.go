package cli

import (
	"errors"
	"fmt"

	"actionlint.kjanat.dev/v2/internal/cli/exitcode"
	"actionlint.kjanat.dev/v2/internal/output"
)

func (a *commandApp) prepareNetwork() error {
	if a.set["online"] && a.set["offline"] {
		return exitcode.UsageError{Cause: errors.New("--online and --offline cannot be combined")}
	}
	if a.set["online"] {
		a.inv.Check.Offline = !a.opts.online
	}
	if a.inv.Check.WarmCache && a.inv.Check.Offline {
		return exitcode.UsageError{Cause: errors.New("cache warm requires network access; omit --offline")}
	}
	return nil
}

func (a *commandApp) reportWarning(message string) {
	if a.inv.Check.LogLevel.PermitsWarningMessages() {
		a.writeWarning(message)
	}
}

func (a *commandApp) writeWarning(message string) {
	if a.errorJSON || a.jsonOutput() {
		_ = output.WriteJSONRecord(a.streams.Stderr, struct {
			Warning string `json:"warning"`
		}{message})
		return
	}
	_, _ = fmt.Fprintln(a.streams.Stderr, "warning: "+message)
}
