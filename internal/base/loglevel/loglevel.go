// Package loglevel orders the log levels that select which of actionlint's own messages reach stderr.
package loglevel

import (
	"fmt"
	"io"
)

// Level selects which of actionlint's own messages reach stderr. A larger
// value is quieter, and the zero value is Info.
type Level int

const (
	Info Level = iota
	Warn
	Error
	Silent
)

func (level Level) String() string {
	switch level {
	case Info:
		return "info"
	case Warn:
		return "warn"
	case Error:
		return "error"
	case Silent:
		return "silent"
	default:
		return fmt.Sprintf("loglevel.Level(%d)", int(level))
	}
}

func (level Level) PermitsInformationalMessages() bool { return level <= Info }

func (level Level) PermitsWarningMessages() bool { return level <= Warn }

func (level Level) PermitsFatalErrorMessages() bool { return level <= Error }

// WarningSink returns a function that writes each message to destination as a
// warning line when the level permits warnings.
func (level Level) WarningSink(destination io.Writer) func(message string) {
	if !level.PermitsWarningMessages() {
		return func(string) {}
	}
	return func(message string) { _, _ = fmt.Fprintln(destination, "warning: "+message) }
}

// QuieterOf returns the level that permits fewer messages.
func QuieterOf(first, second Level) Level { return max(first, second) }

// Parse converts the text of --log-level, ACTIONLINT_LOG_LEVEL or
// output.log-level.
func Parse(text string) (Level, error) {
	switch text {
	case "info":
		return Info, nil
	case "warn":
		return Warn, nil
	case "error":
		return Error, nil
	case "silent":
		return Silent, nil
	case "debug":
		return Info, fmt.Errorf("invalid log level %q: choose info, warn, error or silent; --debug prints debugging output", text)
	case "none":
		return Info, fmt.Errorf("invalid log level %q: choose info, warn, error or silent; silent prints nothing", text)
	default:
		return Info, fmt.Errorf("invalid log level %q: choose info, warn, error or silent", text)
	}
}
