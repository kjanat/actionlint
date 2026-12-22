package cli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/cli"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
)

const (
	deprecatedApplyWarning = "warning: --apply is deprecated; fix writes edits by default\n"
	fixSummaryLine         = "! Checked 1 file, 1 finding."
)

func TestLogLevelSelectsActionlintOwnMessagesOnly(t *testing.T) {
	for _, tc := range []struct {
		level  string
		stderr func(string) bool
		want   string
	}{
		{
			level: "info", want: "warning, fix outcome and summary",
			stderr: func(stderr string) bool {
				return strings.HasPrefix(stderr, deprecatedApplyWarning+"Fixed ci.yml\n") &&
					strings.Contains(stderr, "Skipped 1 fix:") && strings.Contains(stderr, fixSummaryLine)
			},
		},
		{level: "warn", want: "only the warning", stderr: func(stderr string) bool { return stderr == deprecatedApplyWarning }},
		{level: "error", want: "nothing", stderr: func(stderr string) bool { return stderr == "" }},
		{level: "silent", want: "nothing", stderr: func(stderr string) bool { return stderr == "" }},
	} {
		t.Run(tc.level, func(t *testing.T) {
			t.Chdir(t.TempDir())
			writeFixWorkflow(t, fixWorkflow)
			status, stdout, stderr := runFix(t, "--apply", "--summary=true", "--log-level="+tc.level, "ci.yml")
			if !tc.stderr(stderr) {
				t.Fatalf("stderr should hold %s:\n%s", tc.want, stderr)
			}
			if status != 1 {
				t.Fatalf("status=%d, a finding remains", status)
			}
			if !strings.Contains(stdout, "--> ci.yml:8:24") {
				t.Fatalf("finding missing from stdout:\n%s", stdout)
			}
			if got := readFixWorkflow(t); got != fixedWorkflow {
				t.Fatalf("fix wrote:\n%s", got)
			}
		})
	}
}

func TestLogLevelKeepsFindingsAndExitStatus(t *testing.T) {
	t.Parallel()
	baseline := testRunCommand(commandBadWorkflow, "check", "-", "--json", "--log-level=info")
	if baseline.Status != 1 || baseline.Stdout == "" {
		t.Fatalf("baseline: %+v", baseline)
	}
	for _, level := range []string{"warn", "error", "silent"} {
		got := testRunCommand(commandBadWorkflow, "check", "-", "--json", "--log-level="+level)
		if got.Status != baseline.Status || got.Stdout != baseline.Stdout {
			t.Errorf("%s: status=%d stdout differs from info\n%s\nwant\n%s", level, got.Status, got.Stdout, baseline.Stdout)
		}
	}
}

func TestLogLevelSummaryOnlyAtInfo(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		level string
		flags []string
		want  bool
	}{
		{"info", nil, true},
		{"info", []string{"--summary=false"}, false},
		{"warn", nil, false},
		{"error", nil, false},
		{"silent", nil, false},
	} {
		args := append([]string{"check", "-", "--summary=true", "--log-level=" + tc.level}, tc.flags...)
		got := testRunCommand(commandGoodWorkflow, args...)
		if has := strings.Contains(got.Stderr, "All clear!"); has != tc.want || got.Status != 0 {
			t.Errorf("%s %v: summary=%t want %t status=%d stderr=%q", tc.level, tc.flags, has, tc.want, got.Status, got.Stderr)
		}
	}
}

func TestLogLevelFatalErrors(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, tc := range []struct {
		level string
		shown bool
	}{
		{"info", true},
		{"warn", true},
		{"error", true},
		{"silent", false},
	} {
		for _, format := range []string{"text", "json"} {
			args := []string{"check", "--log-level=" + tc.level, "missing.yml"}
			if format == "json" {
				args = append(args, "--json")
			}
			got := testRunCommand("", args...)
			if got.Status != 3 || (got.Stderr != "") != tc.shown {
				t.Errorf("%s %s: %+v", tc.level, format, got)
			}
			if tc.shown && !strings.Contains(got.Stderr, "missing.yml") {
				t.Errorf("%s %s: error text lacks the file name: %q", tc.level, format, got.Stderr)
			}
		}
	}
}

func TestLogLevelSilentStillReportsCommandLineErrors(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"check", "--log-level=silent", "--json", "--template=x", "-"},
		{"check", "--log-level=silent", "--unknown", "-"},
		{"check", "--log-level=silent", "--log-level=loud", "-"},
	} {
		got := testRunCommand(commandGoodWorkflow, args...)
		if got.Status != 2 || got.Stderr == "" {
			t.Errorf("%q: %+v", args, got)
		}
	}
}

func TestLogLevelRejectsRemovedValues(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		level string
		hint  string
	}{
		{"none", "silent prints nothing"},
		{"debug", "--debug prints debugging output"},
		{"verbose", "choose info, warn, error or silent"},
	} {
		got := testRunCommand(commandGoodWorkflow, "check", "-", "--log-level="+tc.level)
		if got.Status != 2 || !strings.Contains(got.Stderr, `invalid log level "`+tc.level+`": choose info, warn, error or silent`) || !strings.Contains(got.Stderr, tc.hint) {
			t.Errorf("%s: %+v", tc.level, got)
		}
	}
}

func TestQuietMeansWarnAndTheQuieterLevelWins(t *testing.T) {
	for _, tc := range []struct {
		name   string
		flags  []string
		stderr string
	}{
		{"quiet", []string{"--quiet"}, deprecatedApplyWarning},
		{"quiet with info", []string{"--quiet", "--log-level=info"}, deprecatedApplyWarning},
		{"quiet with warn", []string{"--quiet", "--log-level=warn"}, deprecatedApplyWarning},
		{"quiet with error", []string{"--quiet", "--log-level=error"}, ""},
		{"quiet with silent", []string{"--quiet", "--log-level=silent"}, ""},
		{"warn", []string{"--log-level=warn"}, deprecatedApplyWarning},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			writeFixWorkflow(t, fixWorkflow)
			status, _, stderr := runFix(t, append([]string{"--apply", "--summary=true", "ci.yml"}, tc.flags...)...)
			if status != 1 || stderr != tc.stderr {
				t.Fatalf("status=%d stderr=%q want %q", status, stderr, tc.stderr)
			}
		})
	}
}

func TestQuietFromEnvironmentKeepsVerboseOutput(t *testing.T) {
	t.Setenv("ACTIONLINT_QUIET", "true")
	got := testRunCommand(commandGoodWorkflow, "check", "--verbose", "--summary=true", "-")
	if got.Status != 0 || !strings.Contains(got.Stderr, "verbose: Linting ") || strings.Contains(got.Stderr, "All clear!") {
		t.Fatalf("%+v", got)
	}
	got = testRunCommand(commandGoodWorkflow, "check", "--verbose", "--quiet", "--summary=true", "-")
	if got.Status != 0 || got.Stderr != "" {
		t.Fatalf("--quiet on the command line turns off --verbose: %+v", got)
	}
}

func TestVerboseAndDebugAreIndependentOfEachOtherAndOfTheLogLevel(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		flags   []string
		verbose bool
		debug   bool
	}{
		{"neither", nil, false, false},
		{"verbose", []string{"--verbose"}, true, false},
		{"debug", []string{"--debug"}, false, true},
		{"both", []string{"--verbose", "--debug"}, true, true},
		{"verbose with error level", []string{"--verbose", "--log-level=error"}, true, false},
		{"debug with silent level", []string{"--debug", "--log-level=silent"}, false, true},
		{"both with silent level", []string{"--verbose", "--debug", "--log-level=silent"}, true, true},
		{"legacy verbose", []string{"-verbose"}, true, false},
		{"legacy debug", []string{"-debug"}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := testRunCommand(commandGoodWorkflow, append([]string{"check", "--no-config", "-"}, tc.flags...)...)
			if got.Status != 0 {
				t.Fatalf("%+v", got)
			}
			if has := strings.Contains(got.Stderr, "verbose: "); has != tc.verbose {
				t.Errorf("verbose lines present=%t want %t:\n%s", has, tc.verbose, got.Stderr)
			}
			if has := strings.Contains(got.Stderr, "[Linter] "); has != tc.debug {
				t.Errorf("debug lines present=%t want %t:\n%s", has, tc.debug, got.Stderr)
			}
		})
	}
}

func TestVerboseAndDebugJSONRecordsFollowTheSameRules(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		flags   []string
		verbose bool
		debug   bool
	}{
		{[]string{"--debug"}, false, true},
		{[]string{"--verbose", "--log-level=silent"}, true, false},
		{[]string{"--verbose", "--debug"}, true, true},
	} {
		got := testRunCommand(commandGoodWorkflow, append([]string{"check", "--json", "--no-config", "-"}, tc.flags...)...)
		if got.Status != 0 {
			t.Fatalf("%q: %+v", tc.flags, got)
		}
		if has := strings.Contains(got.Stderr, `{"log":"verbose: `); has != tc.verbose {
			t.Errorf("%q: verbose records present=%t want %t:\n%s", tc.flags, has, tc.verbose, got.Stderr)
		}
		if has := strings.Contains(got.Stderr, `{"log":"[Linter] `); has != tc.debug {
			t.Errorf("%q: debug records present=%t want %t:\n%s", tc.flags, has, tc.debug, got.Stderr)
		}
	}
}

func TestLogLevelHidesWarningsFromTheAnalysis(t *testing.T) {
	t.Chdir(t.TempDir())
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	tool := filepath.Join(bin, "ruff")
	if runtime.GOOS == "windows" {
		tool += ".exe"
	}
	if err := os.WriteFile(tool, data, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"ACTIONLINT_TOOL_RUFF_BIN", "ACTIONLINT_TOOL_RUFF_FLAGS", "ACTIONLINT_TOOL_RUFF_ENV"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	const python = "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - shell: python\n        run: print(1)\npermissions: {}\n"
	const unknownKey = "plugins: []\nconfig-variable: [FOO]\n"
	for _, tc := range []struct {
		level string
		shown bool
	}{
		{"info", true},
		{"warn", true},
		{"error", false},
		{"silent", false},
	} {
		t.Run(tc.level, func(t *testing.T) {
			t.Setenv("PATH", bin)
			testutil.RuffDiscoveryFixture(t, bin, "ruff 0.9.0")
			config := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(config, []byte(unknownKey), 0o600); err != nil {
				t.Fatal(err)
			}
			workflow := filepath.Join(t.TempDir(), "workflow.yaml")
			if err := os.WriteFile(workflow, []byte(python), 0o600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			command := cli.Command{Stdout: &stdout, Stderr: &stderr}
			status := command.Main([]string{"actionlint", "check", "--no-color", "--no-tool=shellcheck", "--summary=false", "--log-level=" + tc.level, "--config-file", config, workflow})
			if status != 0 {
				t.Fatalf("status=%d stdout=%s stderr=%s", status, &stdout, &stderr)
			}
			for _, warning := range []string{"warning: skipping automatically discovered ruff", "unknown configuration key"} {
				if got := strings.Contains(stderr.String(), warning); got != tc.shown {
					t.Errorf("%q printed=%t want %t: %s", warning, got, tc.shown, &stderr)
				}
			}
		})
	}
}
