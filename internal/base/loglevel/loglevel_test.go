package loglevel

import (
	"bytes"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		text    string
		want    Level
		message string
	}{
		{text: "info", want: Info},
		{text: "warn", want: Warn},
		{text: "error", want: Error},
		{text: "silent", want: Silent},
		{text: "none", message: `invalid log level "none": choose info, warn, error or silent; silent prints nothing`},
		{text: "debug", message: `invalid log level "debug": choose info, warn, error or silent; --debug prints debugging output`},
		{text: "warning", message: `invalid log level "warning": choose info, warn, error or silent`},
		{text: "", message: `invalid log level "": choose info, warn, error or silent`},
		{text: "INFO", message: `invalid log level "INFO": choose info, warn, error or silent`},
	} {
		got, err := Parse(tc.text)
		if tc.message == "" {
			if err != nil || got != tc.want {
				t.Errorf("Parse(%q) = %v, %v; want %v", tc.text, got, err, tc.want)
			}
			continue
		}
		if err == nil || err.Error() != tc.message {
			t.Errorf("Parse(%q) error = %v; want %q", tc.text, err, tc.message)
		}
	}
}

func TestLevelPermissions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		level                      Level
		information, warnings, err bool
	}{
		{Info, true, true, true},
		{Warn, false, true, true},
		{Error, false, false, true},
		{Silent, false, false, false},
	} {
		if got := tc.level.PermitsInformationalMessages(); got != tc.information {
			t.Errorf("%v informational = %t", tc.level, got)
		}
		if got := tc.level.PermitsWarningMessages(); got != tc.warnings {
			t.Errorf("%v warnings = %t", tc.level, got)
		}
		if got := tc.level.PermitsFatalErrorMessages(); got != tc.err {
			t.Errorf("%v fatal errors = %t", tc.level, got)
		}
	}
}

func TestWarningSink(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		level Level
		want  string
	}{
		{Info, "warning: careful\n"},
		{Warn, "warning: careful\n"},
		{Error, ""},
		{Silent, ""},
	} {
		var out bytes.Buffer
		tc.level.WarningSink(&out)("careful")
		if out.String() != tc.want {
			t.Errorf("%v wrote %q; want %q", tc.level, out.String(), tc.want)
		}
	}
}

func TestZeroValueIsInfo(t *testing.T) {
	t.Parallel()
	var level Level
	if level != Info || !level.PermitsInformationalMessages() {
		t.Fatalf("zero value = %v", level)
	}
}

func TestQuieterOf(t *testing.T) {
	t.Parallel()
	levels := []Level{Info, Warn, Error, Silent}
	for i, first := range levels {
		for j, second := range levels {
			want := levels[max(i, j)]
			if got := QuieterOf(first, second); got != want {
				t.Errorf("QuieterOf(%v, %v) = %v; want %v", first, second, got, want)
			}
		}
	}
}

func TestStringRoundTrip(t *testing.T) {
	t.Parallel()
	for _, level := range []Level{Info, Warn, Error, Silent} {
		parsed, err := Parse(level.String())
		if err != nil || parsed != level {
			t.Errorf("Parse(%q) = %v, %v", level.String(), parsed, err)
		}
	}
	if got := Level(9).String(); !strings.HasPrefix(got, "loglevel.Level(") {
		t.Errorf("unknown level string = %q", got)
	}
}
