package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/loglevel"
	"actionlint.kjanat.dev/v2/internal/cli/configcommand"
	"actionlint.kjanat.dev/v2/internal/cli/plugincommand"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixtureregistry"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/integrations/dependencycache"
	"actionlint.kjanat.dev/v2/internal/output"
)

const (
	allClearSummary = "Checked 1 file"
)

func TestLogLevelSourcePrecedence(t *testing.T) {
	for _, tc := range []struct {
		name        string
		config      string
		environment string
		flags       []string
		wantSummary bool
	}{
		{"config info", "info", "", nil, true},
		{"config error", "error", "", nil, false},
		{"config silent", "silent", "", nil, false},
		{"environment beats config", "error", "info", nil, true},
		{"environment quiets config", "info", "warn", nil, false},
		{"flag beats environment", "error", "silent", []string{"--log-level=info"}, true},
		{"flag quiets environment", "info", "info", []string{"--log-level=error"}, false},
		{"verbose leaves environment alone", "info", "silent", []string{"--verbose"}, false},
		{"debug leaves config alone", "error", "", []string{"--debug"}, false},
		{"verbose leaves info alone", "info", "", []string{"--verbose"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ACTIONLINT_LOG_LEVEL", tc.environment)
			config, workflow := configuredOutputFixture(t, "output: {formats: [github], summary: true, log-level: "+tc.config+"}\n")
			status, _, log := runConfiguredOutput(t, config, workflow, tc.flags...)
			if status != 0 {
				t.Fatalf("status=%d log=%s", status, log)
			}
			if got := strings.Contains(log, allClearSummary); got != tc.wantSummary {
				t.Fatalf("summary printed=%t want %t log=%s", got, tc.wantSummary, log)
			}
		})
	}
}

func TestLogLevelVerboseAndDebugFromFlagsOnly(t *testing.T) {
	t.Setenv("ACTIONLINT_LOG_LEVEL", "silent")
	config, workflow := configuredOutputFixture(t, "output: {formats: [github], log-level: info}\n")
	for _, tc := range []struct {
		flags   []string
		verbose bool
		debug   bool
	}{
		{nil, false, false},
		{[]string{"--verbose"}, true, false},
		{[]string{"--debug"}, false, true},
		{[]string{"--verbose", "--debug"}, true, true},
	} {
		_, _, log := runConfiguredOutput(t, config, workflow, tc.flags...)
		if got := strings.Contains(log, "verbose: "); got != tc.verbose {
			t.Errorf("%q: verbose=%t want %t log=%s", tc.flags, got, tc.verbose, log)
		}
		if got := strings.Contains(log, "[Linter] "); got != tc.debug {
			t.Errorf("%q: debug=%t want %t log=%s", tc.flags, got, tc.debug, log)
		}
	}
}

func TestLogLevelQuietFromConfigurationMeansWarn(t *testing.T) {
	t.Setenv("ACTIONLINT_LOG_LEVEL", "")
	t.Setenv("ACTIONLINT_QUIET", "")
	if err := os.Unsetenv("ACTIONLINT_QUIET"); err != nil {
		t.Fatal(err)
	}
	config, workflow := configuredOutputFixture(t, "output: {formats: [github], summary: true, quiet: true}\n")
	_, _, log := runConfiguredOutput(t, config, workflow)
	if strings.Contains(log, allClearSummary) {
		t.Fatalf("quiet printed the summary: %s", log)
	}
	config, workflow = configuredOutputFixture(t, "output: {formats: [github], summary: true, quiet: true, log-level: info}\n")
	_, _, log = runConfiguredOutput(t, config, workflow, "--quiet=false")
	if !strings.Contains(log, allClearSummary) {
		t.Fatalf("--quiet=false did not override the configured quiet: %s", log)
	}
}

func TestLogLevelRejectedValuesFromEveryProvider(t *testing.T) {
	for _, tc := range []struct {
		name        string
		config      string
		environment string
		flags       []string
		hint        string
		status      int
	}{
		{"flag none", "", "", []string{"--log-level=none"}, "silent replaces none", 2},
		{"flag debug", "", "", []string{"--log-level=debug"}, "--debug prints debugging output", 2},
		{"environment none", "", "none", nil, "silent replaces none", 2},
		{"environment debug", "", "debug", nil, "--debug prints debugging output", 2},
		{"config none", "none", "", nil, "silent replaces none", 3},
		{"config debug", "debug", "", nil, "--debug prints debugging output", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ACTIONLINT_LOG_LEVEL", tc.environment)
			settings := "output: {formats: [github]}\n"
			if tc.config != "" {
				settings = "output: {formats: [github], log-level: " + tc.config + "}\n"
			}
			config, workflow := configuredOutputFixture(t, settings)
			status, _, log := runConfiguredOutput(t, config, workflow, tc.flags...)
			if status != tc.status || !strings.Contains(log, "choose info, warn, error or silent") || !strings.Contains(log, tc.hint) {
				t.Fatalf("status=%d log=%s", status, log)
			}
		})
	}
}

func TestLogLevelNetworkWarnings(t *testing.T) {
	t.Parallel()
	registry := fixtureregistry.NewPluginRegistry(t)
	registry.SetOffline(true)
	acquisition := dependencycache.Acquisition{UserCacheDir: registry.UserCacheDir(), Connections: registry.Connections()}
	const workflow = "on: push\npermissions: {}\njobs:\n  build:\n    runs-on: ubuntu-latest\n    timeout-minutes: 5\n    steps:\n      - uses: https://github.com/actions/checkout@v4\n"
	for _, tc := range []struct {
		level string
		json  bool
		shown bool
	}{
		{"info", false, true},
		{"warn", false, true},
		{"error", false, false},
		{"silent", false, false},
		{"info", true, true},
		{"warn", true, true},
		{"error", true, false},
		{"silent", true, false},
	} {
		args := []string{"check", "--no-config", "--offline", "--no-tools", "--summary=false", "--log-level=" + tc.level}
		if tc.json {
			args = append(args, "--json")
		}
		_, _, log := runOfflineCommand(t, acquisition, workflow, append(args, "-")...)
		if got := strings.Contains(log, "Skipping unavailable metadata"); got != tc.shown {
			t.Errorf("%s json=%t: warning printed=%t want %t: %s", tc.level, tc.json, got, tc.shown, log)
		}
	}
}

func TestLogLevelDeprecationWarnings(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		level loglevel.Level
		shown bool
	}{
		{loglevel.Info, true},
		{loglevel.Warn, true},
		{loglevel.Error, false},
		{loglevel.Silent, false},
	} {
		invocation := checkInvocation{Deprecations: []string{"--apply is deprecated"}, LogLevel: tc.level}
		if got := invocation.deprecationWarnings(); (len(got) == 1) != tc.shown {
			t.Errorf("%v: %v", tc.level, got)
		}
	}
}

func TestLogLevelLanguageServerWarnings(t *testing.T) {
	for _, tc := range []struct {
		environment string
		shown       bool
	}{
		{"", true},
		{"info", true},
		{"warn", true},
		{"error", false},
		{"silent", false},
	} {
		t.Run(tc.environment, func(t *testing.T) {
			t.Setenv("ACTIONLINT_LOG_LEVEL", tc.environment)
			registry := fixtureregistry.NewDefaultPluginRegistry(t, "shellcheck", "ruff")
			status, stderr := runLogLevelCommand(t, registry, "lsp", "--no-config", "--pyflakes=")
			if got := strings.Contains(stderr, "warning: --pyflakes is deprecated"); status != 0 || got != tc.shown {
				t.Fatalf("status=%d deprecation printed=%t want %t: %s", status, got, tc.shown, stderr)
			}
		})
	}
}

func TestLogLevelConfigMigrationNotes(t *testing.T) {
	for _, tc := range []struct {
		level loglevel.Level
		notes bool
	}{
		{loglevel.Info, true},
		{loglevel.Warn, false},
		{loglevel.Error, false},
		{loglevel.Silent, false},
	} {
		t.Run(tc.level.String(), func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			path := filepath.Join(root, "config.yaml")
			if err := os.WriteFile(path, []byte("plugins: []\nconfig-variables: []\npolicy: {cache-operation: false}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			request := configcommand.MigrateOptions{Config: configuration.ConfigFileSelection{Path: path}, LogLevel: tc.level}
			if _, err := request.Run(t.Context(), output.Streams{Stdout: &stdout, Stderr: &stderr}, dependencycache.Acquisition{}); err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(stderr.String(), "presets and --strict"); got != tc.notes {
				t.Fatalf("notes printed=%t want %t: %s", got, tc.notes, &stderr)
			}
			if !strings.Contains(stdout.String(), "plugins") {
				t.Fatalf("migrated configuration missing from stdout: %s", &stdout)
			}
		})
	}
}

func TestLogLevelPluginRegistryWarnings(t *testing.T) {
	wasm, err := os.ReadFile("internal/plugins/pluginexecution/component/testdata/plugins/no-sudo.wasm")
	if err != nil {
		t.Fatal(err)
	}
	registry := fixtureregistry.NewPluginRegistry(t)
	acquisition := dependencycache.Acquisition{UserCacheDir: registry.UserCacheDir(), Connections: registry.Connections()}
	registry.Add(t, "v1.9.0", wasm)
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("ACTIONLINT_NO_CONFIG", "")
	t.Setenv("ACTIONLINT_CONFIG", "")
	if err := os.Mkdir(".git", 0o700); err != nil {
		t.Fatal(err)
	}
	pluginCommandTest(t, acquisition, 0, "plugin", "install", "publisher/plugin@v1.9.0", "--registry", fixtureregistry.FixtureRegistryURL)
	registry.SetOffline(true)
	for _, tc := range []struct {
		level loglevel.Level
		shown bool
	}{
		{loglevel.Info, true},
		{loglevel.Warn, true},
		{loglevel.Error, false},
		{loglevel.Silent, false},
	} {
		var stdout, stderr bytes.Buffer
		request := plugincommand.RegistryRequest{Operation: plugincommand.Sync, LogLevel: tc.level}
		if _, err := request.Run(t.Context(), output.Streams{Stdout: &stdout, Stderr: &stderr}, acquisition); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(stderr.String(), "using cached status"); got != tc.shown {
			t.Errorf("%v: warning printed=%t want %t: %s", tc.level, got, tc.shown, &stderr)
		}
	}
}

func TestLogLevelOfflineRunThatCouldNotComplete(t *testing.T) {
	t.Parallel()
	registry := fixtureregistry.NewPluginRegistry(t)
	registry.SetOffline(true)
	acquisition := dependencycache.Acquisition{UserCacheDir: registry.UserCacheDir(), Connections: registry.Connections()}
	for _, tc := range []struct {
		level string
		shown bool
	}{
		{"info", true},
		{"warn", true},
		{"error", true},
		{"silent", true},
	} {
		for _, json := range []bool{false, true} {
			args := []string{"check", "--offline", "--no-tools", "--config", "https://example.com/actionlint.yaml", "--log-level=" + tc.level}
			if json {
				args = append(args, "--json")
			}
			status, _, log := runOfflineCommand(t, acquisition, "on: push\njobs: {}\n", append(args, "-")...)
			if got := strings.Contains(log, "Could not complete this command"); status != 0 || got != tc.shown {
				t.Errorf("%s json=%t: status=%d printed=%t want %t: %s", tc.level, json, status, got, tc.shown, log)
			}
		}
	}
}

func runLogLevelCommand(t *testing.T, registry *fixtureregistry.PluginRegistry, args ...string) (int, string) {
	t.Helper()
	var stderr bytes.Buffer
	acquisition := dependencycache.Acquisition{UserCacheDir: registry.UserCacheDir(), Connections: registry.Connections()}
	command := Command{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: &stderr, Acquisition: acquisition}
	status := command.MainContext(t.Context(), append([]string{"actionlint"}, args...))
	return status, stderr.String()
}

func TestLogLevelEnvironmentMatchesFlagForEveryCommand(t *testing.T) {
	for _, tc := range []struct {
		name  string
		args  []string
		fatal bool
	}{
		{"config migrate", []string{"config", "migrate", "--config", "does-not-exist.yaml"}, true},
		{"doctor", []string{"doctor", "--config", "does-not-exist.yaml"}, true},
		{"plugin install", []string{"plugin", "install", "publisher/plugin", "--config", "does-not-exist.yaml", "--registry", fixtureregistry.FixtureRegistryURL}, true},
		{"check", []string{"check", "--config", "does-not-exist.yaml", "-"}, true},
		{"lsp", []string{"lsp", "--no-config", "--pyflakes="}, false},
	} {
		for _, level := range []string{"error", "silent"} {
			t.Run(tc.name+"/"+level, func(t *testing.T) {
				t.Setenv("ACTIONLINT_LOG_LEVEL", "")
				registry := fixtureregistry.NewDefaultPluginRegistry(t, "shellcheck", "ruff")
				flagStatus, flagStderr := runLogLevelCommand(t, registry, append([]string{"--log-level=" + level}, tc.args...)...)
				t.Setenv("ACTIONLINT_LOG_LEVEL", level)
				environmentStatus, environmentStderr := runLogLevelCommand(t, registry, tc.args...)
				if flagStatus != environmentStatus || flagStderr != environmentStderr {
					t.Fatalf("flag: status=%d stderr=%q\nenvironment: status=%d stderr=%q", flagStatus, flagStderr, environmentStatus, environmentStderr)
				}
				if shown := flagStderr != ""; shown != (tc.fatal && level == "error") {
					t.Fatalf("stderr shown=%t at %s: %q", shown, level, flagStderr)
				}
			})
		}
	}
}

func TestLogLevelAppliesToCacheDirectoryErrors(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		t.Skip("os.UserCacheDir ignores XDG_CACHE_HOME on this platform")
	}
	t.Setenv("XDG_CACHE_HOME", "relative")
	for _, tc := range []struct {
		level string
		shown bool
	}{
		{"info", true},
		{"warn", true},
		{"error", true},
		{"silent", false},
	} {
		for _, source := range []string{"flag", "environment"} {
			t.Run(tc.level+"/"+source, func(t *testing.T) {
				args, environment := []string{"actionlint", "cache", "dir"}, tc.level
				if source == "flag" {
					args, environment = []string{"actionlint", "--log-level=" + tc.level, "cache", "dir"}, ""
				}
				t.Setenv("ACTIONLINT_LOG_LEVEL", environment)
				var stderr bytes.Buffer
				command := Command{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: &stderr}
				status := command.MainContext(t.Context(), args)
				if shown := stderr.Len() != 0; status != 3 || shown != tc.shown {
					t.Fatalf("status=%d stderr shown=%t want %t: %s", status, shown, tc.shown, &stderr)
				}
			})
		}
	}
}

func TestLogLevelFlagBeatsEnvironmentForOtherCommands(t *testing.T) {
	args := []string{"--log-level=error", "doctor", "--config", "does-not-exist.yaml"}
	t.Setenv("ACTIONLINT_LOG_LEVEL", "silent")
	status, stderr := runLogLevelCommand(t, fixtureregistry.NewPluginRegistry(t), args...)
	if status != 3 || stderr == "" {
		t.Fatalf("status=%d stderr=%q", status, stderr)
	}
}

func TestLogLevelInvalidEnvironmentFailsForOtherCommands(t *testing.T) {
	t.Setenv("ACTIONLINT_LOG_LEVEL", "none")
	for _, args := range [][]string{
		{"config", "migrate", "--config", "does-not-exist.yaml"},
		{"doctor"},
		{"plugin", "install", "publisher/plugin"},
	} {
		status, stderr := runLogLevelCommand(t, fixtureregistry.NewPluginRegistry(t), args...)
		if status != 2 || !strings.Contains(stderr, "silent replaces none") {
			t.Errorf("%v: status=%d stderr=%q", args, status, stderr)
		}
	}
}
