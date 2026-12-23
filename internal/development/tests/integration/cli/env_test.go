package cli_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/cli"
)

func TestEnvironmentDefaults(t *testing.T) {
	t.Setenv("ACTIONLINT_TOOL_SHELLCHECK_BIN", "")
	t.Setenv("ACTIONLINT_PYFLAKES_BIN", "")
	t.Setenv("ACTIONLINT_OUTPUT_FORMAT", "json")
	t.Setenv("ACTIONLINT_STDIN_FILENAME", "from-env.yml")
	t.Setenv("ACTIONLINT_SUMMARY", "true")
	for _, args := range [][]string{{"-"}, {"check", "-"}} {
		got := testRunCommandDefaults(commandBadWorkflow, args...)
		if got.Status != 1 || !json.Valid([]byte(got.Stdout)) || !strings.Contains(got.Stdout, "from-env.yml") || !strings.Contains(got.Stderr, `"summary"`) {
			t.Fatalf("%v: %+v", args, got)
		}
	}
	for _, args := range [][]string{
		{"--output-format=text", "--summary=false", "--stdin-filename=explicit.yml", "-"},
		{"check", "-", "--output-format=text", "--summary=false", "--stdin-filename=explicit.yml"},
		{"--summary=false", "--stdin-filename=explicit.yml", "-format", "{{range .}}{{.Filepath}}: {{.Message}}{{end}}", "-"},
	} {
		got := testRunCommand(commandBadWorkflow, args...)
		if got.Status != 1 || json.Valid([]byte(got.Stdout)) || !strings.Contains(got.Stdout, "explicit.yml") || got.Stderr != "" {
			t.Fatalf("flags did not override environment: %v: %+v", args, got)
		}
	}
}

func TestExplicitRuffMissingExecutable(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	config := filepath.Join(t.TempDir(), "native.yaml")
	if err := os.WriteFile(config, []byte("plugins: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(input string, args ...string) commandTranscript {
		var out, stderr bytes.Buffer
		command := cli.Command{Stdin: strings.NewReader(input), Stdout: &out, Stderr: &stderr}
		status := command.Main(append([]string{"actionlint", "--summary=false", "--no-color", "--config", config}, args...))
		return commandTranscript{status, out.String(), stderr.String()}
	}
	for _, prefix := range [][]string{nil, {"check"}} {
		args := append(append([]string{}, prefix...), "--no-tool=shellcheck", "-")
		if got := run(commandGoodWorkflow, args...); got.Status != 0 {
			t.Fatalf("automatic discovery: %+v", got)
		}
		args = append(append([]string{}, prefix...), "--no-tool=shellcheck", "--tool=ruff=missing-ruff", "-")
		if got := testRunCommand(commandGoodWorkflow, args...); got.Status == 0 || !strings.Contains(got.Stderr, "could not initialize ruff") {
			t.Fatalf("explicit checker silently skipped: %+v", got)
		}
		for _, disabled := range []string{"", "false", "FALSE"} {
			args = append(append([]string{}, prefix...), "--no-tool=shellcheck", "--tool=ruff="+disabled, "-")
			if got := testRunCommand(commandGoodWorkflow, args...); got.Status != 0 {
				t.Fatalf("disable %q: %+v", disabled, got)
			}
		}
	}
	t.Setenv("ACTIONLINT_TOOL_RUFF_BIN", "missing-ruff")
	if got := run(commandGoodWorkflow, "--no-tool=shellcheck", "-"); got.Status == 0 {
		t.Fatalf("environment checker silently skipped: %+v", got)
	}
	if got := testRunCommand(commandGoodWorkflow, "--no-tool=shellcheck", "--no-tool=ruff", "-"); got.Status != 0 {
		t.Fatalf("explicit disable: %+v", got)
	}
	got := testRunCommand("", "doctor", "--no-config", "--tool=ruff=false", "--tool=shellcheck=false", "--json")
	if got.Status != 0 {
		t.Fatalf("doctor: %+v", got)
	}
	var report struct {
		Tools []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"tools"`
	}
	if err := json.Unmarshal([]byte(got.Stdout), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Tools) != 2 {
		t.Fatalf("missing tool rows: %+v", report)
	}
	for _, tool := range report.Tools {
		if tool.Status != "disabled" {
			t.Fatalf("checker not disabled: %+v", tool)
		}
	}
}

func TestFalseDisablesExternalCheckers(t *testing.T) {
	t.Parallel()
	for _, prefix := range [][]string{nil, {"check"}} {
		for _, disabled := range []string{"", "false", "FALSE"} {
			args := append(append([]string{}, prefix...), "--tool=shellcheck="+disabled, "--tool=ruff="+disabled, "--no-config", "-")
			got := testRunCommand(`on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo $VALUE
        shell: bash
      - run: print(missing)
        shell: python
permissions: {}
`, args...)
			if got.Status != 0 || got.Stdout != "" || got.Stderr != "" {
				t.Fatalf("disable %q %v: %+v", disabled, prefix, got)
			}
		}
	}
}

func TestEnvironmentConfigSelection(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("env.yaml", []byte(`policy:
  require-job-timeout: true
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("explicit.yaml", []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ACTIONLINT_CONFIG", "env.yaml")
	for _, args := range [][]string{{"-"}, {"check", "-"}} {
		got := testRunCommand(commandGoodWorkflow, args...)
		if got.Status != 1 || !strings.Contains(got.Stdout, "job-timeout") {
			t.Fatalf("selected config not applied: %v: %+v", args, got)
		}
	}
	if got := testRunCommand("", "config", "path"); got.Stdout != "env.yaml\n" || got.Status != 0 {
		t.Fatalf("config path: %+v", got)
	}
	t.Setenv("ACTIONLINT_NO_CONFIG", "true")
	for _, args := range [][]string{{"--config=explicit.yaml", "-"}, {"check", "--no-config", "-"}} {
		if got := testRunCommand(commandGoodWorkflow, args...); got.Status != 0 || got.Stdout+got.Stderr != "" {
			t.Fatalf("explicit selection did not override environment: %v: %+v", args, got)
		}
	}
}

func TestEnvironmentFiltersAndLogging(t *testing.T) {
	t.Setenv("ACTIONLINT_IGNORE_REGEX", `["missing"]`)
	for _, args := range [][]string{{"-"}, {"check", "-"}} {
		if got := testRunCommand(commandBadWorkflow, args...); got.Status != 0 || got.Stdout+got.Stderr != "" {
			t.Fatalf("environment filter: %+v", got)
		}
	}
	if got := testRunCommand(commandBadWorkflow, "check", "--ignore-regex=never-matches", "-"); got.Status != 1 {
		t.Fatalf("explicit filter should replace environment filter: %+v", got)
	}
	t.Setenv("ACTIONLINT_LOG_LEVEL", "silent")
	if got := testRunCommand(commandGoodWorkflow, "--summary=true", "-"); got.Status != 0 || got.Stderr != "" {
		t.Fatalf("environment log level: %+v", got)
	}
	if got := testRunCommand(commandGoodWorkflow, "-verbose", "-"); got.Status != 0 || !strings.Contains(got.Stderr, "verbose:") {
		t.Fatalf("-verbose must stay independent of the environment log level: %+v", got)
	}
	if got := testRunCommand(commandGoodWorkflow, "--summary=true", "--log-level=info", "-"); got.Status != 0 || !strings.Contains(got.Stderr, "Checked 1 file") {
		t.Fatalf("flag must override the environment log level: %+v", got)
	}
}

func TestEnvironmentValidationByOperation(t *testing.T) {
	t.Setenv("ACTIONLINT_CONFIG", "does-not-exist.yml")
	t.Setenv("ACTIONLINT_IGNORE_REGEX", "not JSON")
	t.Setenv("ACTIONLINT_LOG_LEVEL", "invalid")
	t.Setenv("ACTIONLINT_TOOL_SHELLCHECK_FLAGS", `"unterminated`)
	for _, args := range [][]string{{"--help"}, {"version", "--json"}, {"--version", "--json"}, {"completion", "fish"}} {
		if got := testRunCommand("", args...); got.Status != 0 {
			t.Fatalf("unrelated environment blocked %v: %+v", args, got)
		}
	}
	if got := testRunCommand("", "rules"); got.Status != 2 || !strings.Contains(got.Stderr, "ACTIONLINT_LOG_LEVEL") && !strings.Contains(got.Stderr, "invalid log level") {
		t.Fatalf("invalid log level should fail every command that reads the environment: %+v", got)
	}
	t.Setenv("ACTIONLINT_LOG_LEVEL", "")
	if got := testRunCommand("", "rules"); got.Status != 3 || !strings.Contains(got.Stderr, "plugin configuration does not exist") {
		t.Fatalf("rules ignored its selected plugin configuration: %+v", got)
	}
	if got := testRunCommand("", "rules", "--no-config"); got.Status != 0 {
		t.Fatalf("unrelated analysis environment blocked rule discovery: %+v", got)
	}
	if got := testRunCommand(commandGoodWorkflow, "check", "--no-config", "-"); got.Status != 2 || !strings.Contains(got.Stderr, "ACTIONLINT_IGNORE_REGEX") {
		t.Fatalf("invalid relevant environment should fail: %+v", got)
	}
	if got := testRunCommand(commandGoodWorkflow, "check", "--no-config", "--ignore-regex=none", "-"); got.Status != 0 {
		t.Fatalf("overridden invalid environment should not be parsed: %+v", got)
	}
}

func TestEnvironmentRejectsNullFilters(t *testing.T) {
	t.Setenv("ACTIONLINT_IGNORE_REGEX", `[null]`)
	got := testRunCommand(commandBadWorkflow, "check", "--no-config", "-")
	if got.Status != 2 || !strings.Contains(got.Stderr, "ACTIONLINT_IGNORE_REGEX") {
		t.Fatalf("null must not become an empty regex that suppresses every finding: %+v", got)
	}
}

func TestEnvironmentDisabledTools(t *testing.T) {
	t.Setenv("ACTIONLINT_TOOL_SHELLCHECK_BIN", "")
	t.Setenv("ACTIONLINT_TOOL_SHELLCHECK_FLAGS", `"unterminated`)
	t.Setenv("ACTIONLINT_TOOL_SHELLCHECK_ENV", `{"INVALID":123}`)
	var out, stderr bytes.Buffer
	cmd := cli.Command{Stdout: &out, Stderr: &stderr}
	if status := cmd.Main([]string{"actionlint", "doctor", "--json", "--no-config"}); status != 0 || strings.Count(out.String(), `"status":"disabled"`) != 1 {
		t.Fatalf("empty executable must disable the tool without parsing its settings: exit %d: %s %s", status, &out, &stderr)
	}
}

type environmentToolReport struct {
	Args  []string
	Input string
	Value string
}

func environmentToolHelper() int {
	// The bundled Ruff provider checks the minimum version first.
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println("ruff 0.17.0")
		return 0
	}
	input, err := io.ReadAll(os.Stdin)
	if err != nil {
		return 1
	}
	report := environmentToolReport{os.Args[1:], string(input), os.Getenv("ACTIONLINT_TEST_CHILD")}
	data, err := json.Marshal(report)
	if err != nil {
		return 1
	}
	if err := os.WriteFile(os.Getenv("ACTIONLINT_TEST_REPORT"), data, 0o600); err != nil {
		return 1
	}
	switch report.Value {
	case "shell":
		fmt.Print(`{"comments":[]}`)
	case "python":
		fmt.Print(`[]`)
	}
	return 0
}

func TestEnvironmentExternalTools(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	tool := filepath.Join(t.TempDir(), "tool with spaces")
	if runtime.GOOS == "windows" {
		tool += ".exe"
	}
	if err := os.WriteFile(tool, data, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ACTIONLINT_TEST_CHILD", "parent")
	reports := map[string]string{}
	ruffArguments := []string{"--exclude", "argument with spaces", "--ignore", "", "--extend-exclude", "$LITERAL"}
	for _, toolName := range []string{"SHELLCHECK", "RUFF"} {
		kind := "shell"
		if toolName == "RUFF" {
			kind = "python"
		}
		path := filepath.Join(t.TempDir(), "report.json")
		reports[kind] = path
		env, err := json.Marshal(map[string]string{"ACTIONLINT_TEST_TOOL_PROCESS": "1", "ACTIONLINT_TEST_REPORT": path, "ACTIONLINT_TEST_CHILD": kind})
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("ACTIONLINT_TOOL_"+toolName+"_BIN", tool)
		t.Setenv("ACTIONLINT_TOOL_"+toolName+"_FLAGS", `["argument with spaces", "", "$LITERAL"]`)
		if toolName == "RUFF" {
			flags, err := json.Marshal(ruffArguments)
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("ACTIONLINT_TOOL_RUFF_FLAGS", string(flags))
		}
		t.Setenv("ACTIONLINT_TOOL_"+toolName+"_ENV", string(env))
	}
	input := strings.TrimSuffix(commandGoodWorkflow, "permissions: {}\n") + `      - shell: python
        run: print('ok')
permissions: {}
`
	for _, args := range [][]string{{"-"}, {"check", "-"}} {
		var out, stderr bytes.Buffer
		cmd := cli.Command{Stdin: strings.NewReader(input), Stdout: &out, Stderr: &stderr}
		status := cmd.Main(append([]string{"actionlint", "--summary=false", "--no-config", "--no-color"}, args...))
		if status != 0 || out.Len()+stderr.Len() != 0 {
			t.Fatalf("exit %d: %s %s", status, &out, &stderr)
		}
		for kind, path := range reports {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var report environmentToolReport
			if err := json.Unmarshal(data, &report); err != nil {
				t.Fatal(err)
			}
			wantArgs := []string{"argument with spaces", "", "$LITERAL"}
			if kind == "python" {
				wantArgs = append([]string{"check"}, ruffArguments...)
			}
			if report.Value != kind || report.Input == "" || len(report.Args) < len(wantArgs) || !reflect.DeepEqual(report.Args[:len(wantArgs)], wantArgs) {
				t.Fatalf("%s did not receive its settings: %+v", kind, report)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}
	}
	if os.Getenv("ACTIONLINT_TEST_CHILD") != "parent" {
		t.Fatal("child overrides changed parent environment")
	}
	var out, stderr bytes.Buffer
	cmd := cli.Command{Stdout: &out, Stderr: &stderr}
	if status := cmd.Main([]string{"actionlint", "doctor", "--json", "--no-config"}); status != 0 {
		t.Fatalf("doctor exit %d: %s", status, &stderr)
	}
	var doctor struct {
		Tools []doctorTool `json:"tools"`
	}
	if err := json.Unmarshal(out.Bytes(), &doctor); err != nil {
		t.Fatal(err)
	}
	for _, tool := range doctor.Tools {
		wantArgs := []string{"argument with spaces", "", "$LITERAL"}
		if tool.Name == "ruff" {
			wantArgs = ruffArguments
		}
		if tool.Status != "available" || !reflect.DeepEqual(tool.Arguments, wantArgs) {
			t.Fatalf("doctor does not describe configured tool: %+v", tool)
		}
	}
	if strings.Contains(out.String(), "ACTIONLINT_TEST_CHILD") {
		t.Fatal("doctor exposed environment overrides")
	}
	for _, path := range reports {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("doctor executed a tool")
		}
	}
	got := testRunCommand("", "doctor", "--json", "--no-config")
	if got.Status != 0 || !strings.Contains(got.Stdout, `"status":"disabled"`) {
		t.Fatalf("explicit empty tool override: %+v", got)
	}
}
