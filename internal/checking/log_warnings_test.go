package checking

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

func TestAnalysisLoggerWarnings(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		suppress bool
		want     string
	}{
		{"reported", false, "warning: tool unavailable\n"},
		{"suppressed", true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			logger := analysisLogger{logOut: &out, suppressWarnings: tc.suppress}
			logger.warn(errors.New("tool unavailable"))
			if out.String() != tc.want {
				t.Fatalf("wrote %q, want %q", out.String(), tc.want)
			}
		})
	}
}

func TestAnalysisLoggerSwitchesAreIndependent(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name           string
		verbose, debug bool
		want           string
	}{
		{"neither", false, false, ""},
		{"verbose", true, false, "verbose: run\n"},
		{"debug", false, true, "[Linter] step\n"},
		{"both", true, true, "verbose: run\n[Linter] step\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			logger := analysisLogger{logOut: &out, verbose: tc.verbose, debugOutput: tc.debug}
			logger.log("run")
			logger.debug("step")
			if out.String() != tc.want {
				t.Fatalf("wrote %q, want %q", out.String(), tc.want)
			}
			if (logger.debugWriter() != nil) != tc.debug {
				t.Fatalf("debug writer presence = %t", logger.debugWriter() != nil)
			}
		})
	}
}

func TestOptionsWarningWriter(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	for _, tc := range []struct {
		name    string
		options Options
		want    io.Writer
	}{
		{"log writer", Options{LogWriter: &out}, &out},
		{"suppressed", Options{LogWriter: &out, SuppressWarnings: true}, io.Discard},
		{"no writer", Options{}, io.Discard},
	} {
		if got := tc.options.WarningWriter(); got != tc.want {
			t.Errorf("%s: writer = %v", tc.name, got)
		}
	}
}
