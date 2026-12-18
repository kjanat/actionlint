package cli_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/cli"
	"actionlint.kjanat.dev/v2/internal/cli/exitcode"
)

func TestCompletionProtocolWithFilename(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("__complete", []byte(commandBadWorkflow), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, stderr strings.Builder
	command := cli.Command{Stdout: &out, Stderr: &stderr, Stdin: strings.NewReader("")}
	if code := command.Main([]string{"actionlint", "__complete", "check", "--output-format", ""}); code != 0 || !strings.Contains(out.String(), "json") {
		t.Fatalf("%d: %s %s", code, &out, &stderr)
	}
	got := testRunCommand("", "--", "__complete")
	if got.Status != 1 || !strings.Contains(got.Stdout, "[expression-reference]") {
		t.Fatal(got)
	}
}

func TestCompletionShellBehaviour(t *testing.T) {
	t.Parallel()
	binDir := os.Getenv("ACTIONLINT_TEST_BIN_DIR")
	if binDir == "" {
		binDir = t.TempDir()
		build := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-o", binDir+string(os.PathSeparator), "./cmd/actionlint")
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build CLI: %v\n%s", err, out)
		}
	}
	exe := filepath.Join(binDir, "actionlint")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	if _, err := exec.LookPath(exe); err != nil {
		t.Fatalf("find completion test CLI: %v", err)
	}
	tests := []struct {
		shell  string
		bin    string
		driver string
		args   []string
	}{
		{"powershell", "pwsh", `param($Script)
. $Script
Set-PSReadLineKeyHandler -Key Tab -Function TabCompleteNext
foreach ($Line in @('actionlint --co', 'actionlint --output j', 'actionlint -completion z',
  'actionlint check workflow.yml --output-format j', 'actionlint config show --or',
  'actionlint completion z', 'actionlint rules express', 'actionlint co')) {
  $r = TabExpansion2 -inputScript $Line -cursorColumn $Line.Length
  Write-Output (@($r.CompletionMatches | ForEach-Object { $_.CompletionText }) -join '|')
}
# PowerShell/PowerShell#27398 fixes TabExpansion2 throwing for an empty result.
# Inspect that result directly; PSReadLine suppresses it on older engines.
$Line = 'actionlint --ignore '
$Ast = [System.Management.Automation.Language.Parser]::ParseInput($Line, [ref]$null, [ref]$null)
$CommandAst = $Ast.Find({ param($Node) $Node -is [System.Management.Automation.Language.CommandAst] }, $true)
$EmptyResult = @(& $__actionlintCompleterBlock '' $CommandAst $Line.Length)
if ($EmptyResult.Count -ne 1 -or $EmptyResult[0] -ne '') { throw 'Expected the no-file-completion result' }
Write-Output ''
`, []string{"-NoProfile", "-NonInteractive", "-File"}},
		{"fish", "fish", `source $argv[1]
for line in 'actionlint --co' 'actionlint --output j' 'actionlint -completion z' \
    'actionlint check workflow.yml --output-format j' 'actionlint config show --or' \
    'actionlint completion z' 'actionlint rules express' 'actionlint co' 'actionlint --ignore '
  set results (complete -C "$line" | string split -f1 \t)
  echo (string join -- '|' $results)
end
`, []string{"--no-config"}},
		{"bash", "bash", `source "$BASH_COMPLETION_FILE"
# compopt changes interactive Readline options; the driver checks candidates.
compopt() { :; }
source "$1"
run() {
  COMP_WORDS=("$@")
  COMP_CWORD=$(( ${#COMP_WORDS[@]} - 1 ))
  COMP_LINE="${COMP_WORDS[*]}"
  COMP_POINT=${#COMP_LINE}
  COMPREPLY=()
  __start_actionlint
  local IFS='|'
  printf '%s\n' "${COMPREPLY[*]}"
}
run actionlint --co
run actionlint --output j
run actionlint -completion z
run actionlint check workflow.yml --output-format j
run actionlint config show --or
run actionlint completion z
run actionlint rules express
run actionlint co
run actionlint --ignore ''
`, []string{"--noprofile", "--norc"}},
		{"zsh", "zsh", `
compdef() { :; }
source "$1"
# Capture candidates passed to Zsh's UI; extension filters take a separate path.
_describe() {
  local item
  local -a matches
  matches=("${(@P)2}")
  for item in "${matches[@]}"; do
    [[ "${item%%:*}" == "${words[-1]}"* ]] || continue
    print -r -- "${item%%:*}"
  done
}
_arguments() { print -r -- unexpected-file-filter; }
run() {
  words=("$@")
  CURRENT=${#words}
  local -a values
  values=("${(@f)$( _actionlint )}")
  print -r -- "${(j:|:)values}"
}
run actionlint --co
run actionlint --output j
run actionlint -completion z
run actionlint check workflow.yml --output-format j
run actionlint config show --or
run actionlint completion z
run actionlint rules express
run actionlint co
run actionlint --ignore ''
`, []string{"-f"}},
	}
	want := [][]string{{"--color", "--config"}, {"json", "jsonl"}, {"zsh"}, {"json", "jsonl"}, {"--origin"}, {"zsh"}, {"expression", "expression-call", "expression-reference", "expression-syntax", "expression-type"}, {"completion", "config"}, nil}
	for _, tc := range tests {
		t.Run(tc.shell, func(t *testing.T) {
			t.Parallel()
			if runtime.GOOS == "windows" && tc.shell != "powershell" {
				t.Skip("POSIX shell driver")
			}
			bin, err := exec.LookPath(tc.bin)
			if err != nil {
				t.Skip(tc.bin + " is not installed")
			}
			bashCompletion := os.Getenv("BASH_COMPLETION_FILE")
			if tc.shell == "bash" {
				if bashCompletion == "" {
					bashCompletion = "/usr/share/bash-completion/bash_completion"
				}
				if _, err := os.Stat(bashCompletion); err != nil {
					t.Skip("bash-completion is not installed")
				}
			}
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "unwanted.txt"), []byte(""), 0o600); err != nil {
				t.Fatal(err)
			}
			script := filepath.Join(dir, "completion.ps1")
			driver := filepath.Join(dir, "driver.ps1")
			if err := os.WriteFile(script, []byte(testCompletionScript(t, tc.shell)), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(driver, []byte(tc.driver), 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := runShellCheck(t, bin, func() ([]byte, error) {
				cmd := exec.CommandContext(t.Context(), bin, append(slices.Clone(tc.args), driver, script)...)
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"), "BASH_COMPLETION_FILE="+bashCompletion)
				return cmd.CombinedOutput()
			})
			if err != nil {
				t.Fatalf("shell failed: %v\n%s", err, out)
			}
			lines := strings.Split(strings.TrimSuffix(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n"), "\n")
			if len(lines) != len(want) {
				t.Fatalf("expected %d results, got %q", len(want), lines)
			}
			for i, line := range lines {
				var got []string
				if line != "" {
					got = strings.Split(line, "|")
					slices.Sort(got)
				}
				if !slices.Equal(got, want[i]) {
					t.Errorf("case %d: got %q, want %q", i, got, want[i])
				}
			}
		})
	}
}

func testCheckShellSyntax(t *testing.T, shell, script string) {
	t.Helper()

	var file string
	switch shell {
	case "bash":
		file = "actionlint.bash"
	case "fish":
		file = "actionlint.fish"
	case "powershell":
		file = "actionlint.ps1"
	case "zsh":
		file = "_actionlint"
	default:
		t.Fatalf("unknown shell %q", shell)
	}

	path := filepath.Join(t.TempDir(), file)
	if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}

	// Inherited REPORTTIME makes zsh -n print, and BASH_ENV makes bash -n source a file.
	minimalEnv := []string{"PATH=" + os.Getenv("PATH")}
	var candidates []string
	var args []string
	var env []string
	switch shell {
	case "bash":
		candidates = []string{"bash"}
		args = []string{"-n", path}
		env = minimalEnv
	case "fish":
		candidates = []string{"fish"}
		args = []string{"--no-config", "--no-execute", path}
	case "powershell":
		candidates = []string{"pwsh", "powershell"}
		args = []string{
			"-NoProfile",
			"-NonInteractive",
			"-Command",
			fmt.Sprintf(
				"$e=$null; $null=[System.Management.Automation.Language.Parser]::ParseFile('%s',[ref]$null,[ref]$e); if($e.Count -gt 0){ $e[0].Message; exit 1 }",
				path,
			),
		}
	case "zsh":
		candidates = []string{"zsh"}
		args = []string{"-f", "-n", path}
		env = minimalEnv
	}

	var bin string
	for _, c := range candidates {
		if p, err := exec.LookPath(c); err == nil {
			bin = p
			break
		}
	}
	if bin == "" {
		t.Skipf("none of %v is installed", candidates)
	}

	check := func() ([]byte, error) {
		cmd := exec.CommandContext(t.Context(), bin, args...)
		if env != nil {
			cmd.Env = env
		}
		return cmd.CombinedOutput()
	}
	out, err := runShellCheck(t, bin, check)
	if checkerCrashed(err) {
		t.Fatalf("%s repeatedly crashed while checking the generated script: %v\n%s", bin, err, out)
	}
	if err != nil {
		t.Fatalf(`%s reported a syntax error in the generated script: %v
%s
script:
%s`, bin, err, out, script)
	}
	if len(out) > 0 {
		t.Fatalf(`%s wrote unexpected output while checking the generated script:
%s
script:
%s`, bin, out, script)
	}
}

func runShellCheck(t *testing.T, bin string, check func() ([]byte, error)) ([]byte, error) {
	t.Helper()
	// PowerShell can crash on startup on Arm runners.
	const attempts = 3
	out, err := check()
	for attempt := 1; attempt < attempts && checkerCrashed(err); attempt++ {
		t.Logf("%s crashed (%v); retrying", bin, err)
		out, err = check()
	}
	return out, err
}

func checkerCrashed(err error) bool {
	exit, ok := errors.AsType[*exec.ExitError](err)
	return ok && !exit.Exited()
}

func TestCheckerCrashedSeparatesSignalsFromExitStatus(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows processes do not end by signal")
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh is required")
	}
	for _, tc := range []struct {
		script  string
		crashed bool
	}{
		{"exit 0", false},
		{"exit 1", false},
		{"kill -SEGV $$", true},
	} {
		err := exec.CommandContext(t.Context(), sh, "-c", tc.script).Run()
		if got := checkerCrashed(err); got != tc.crashed {
			t.Errorf("checkerCrashed(%q: %v) = %t, want %t", tc.script, err, got, tc.crashed)
		}
	}
}

func TestCommandCompletionAuto(t *testing.T) {
	t.Run("shell from environment", func(t *testing.T) {
		t.Setenv("SHELL", "/usr/bin/fish")
		stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
		cmd := &cli.Command{Stdin: bytes.NewReader(nil), Stdout: stdout, Stderr: stderr}
		if status := cmd.Main([]string{"actionlint", "-completion", "auto"}); status != exitcode.ExitSuccessNoProblem {
			t.Fatalf("exit status is %d. stderr:\n%s", status, stderr)
		}
		if !strings.Contains(stdout.String(), "# fish completion for actionlint") {
			t.Errorf("stdout is not the fish script:\n%s", stdout)
		}
	})

	t.Run("no signal", func(t *testing.T) {
		t.Setenv("SHELL", "")
		t.Setenv("PSModulePath", "")
		if err := os.Unsetenv("PSModulePath"); err != nil {
			t.Fatal(err)
		}
		stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
		cmd := &cli.Command{Stdin: bytes.NewReader(nil), Stdout: stdout, Stderr: stderr}
		if status := cmd.Main([]string{"actionlint", "-completion", "auto"}); status != exitcode.ExitInvalidCommandOption {
			t.Fatalf("exit status is %d. stdout:\n%s", status, stdout)
		}
		if !strings.Contains(stderr.String(), "cannot detect the current shell") {
			t.Errorf("stderr does not explain the detection failure:\n%s", stderr)
		}
	})
}

func testCompletionScript(t *testing.T, shell string) string {
	t.Helper()
	result := testRunCommand("", "completion", shell)
	if result.Status != 0 || result.Stderr != "" {
		t.Fatalf("completion %s: %+v", shell, result)
	}
	return result.Stdout
}

func TestCompletionScriptSyntax(t *testing.T) {
	t.Parallel()
	for _, shell := range []string{"bash", "fish", "powershell", "zsh"} {
		t.Run(shell, func(t *testing.T) {
			t.Parallel()
			testCheckShellSyntax(t, shell, testCompletionScript(t, shell))
		})
	}
}

func TestCommandCompletionFlag(t *testing.T) {
	t.Parallel()
	for _, flag := range []string{"-completion", "--completion", "-completions", "--completions"} {
		for _, shell := range []string{"bash", "fish", "powershell", "zsh"} {
			t.Run(flag+"/"+shell, func(t *testing.T) {
				t.Parallel()
				var out, errout bytes.Buffer
				cmd := cli.Command{Stdout: &out, Stderr: &errout}
				if status := cmd.Main([]string{"actionlint", flag, shell, "missing.yml"}); status != 0 {
					t.Fatalf("status=%d, stderr=%s", status, &errout)
				}
				if errout.Len() != 0 || out.String() != testCompletionScript(t, shell) {
					t.Fatalf("completion alias changed generated output: stderr=%s", &errout)
				}
			})
		}
	}
}

func TestCompletionProtocol(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		args   []string
		want   []string
		absent []string
	}{
		{"flags", []string{"--j"}, []string{"--json", ":4"}, nil},
		{"commands", []string{"co"}, []string{"completion\t", "config\t", ":4"}, []string{":8"}},
		{"version shorthand", []string{"-V"}, []string{"-V", ":4"}, nil},
		{"output choices", []string{"--output", "j"}, []string{"text", "oneline", "json", "jsonl", "sarif", ":4"}, nil},
		{"legacy flag values", []string{"-completion", ""}, []string{"bash", "fish", "powershell", "zsh"}, nil},
		{"plural alias values", []string{"--completions", ""}, []string{"bash", "powershell"}, nil},
		{"config files", []string{"--config-file", ""}, []string{"yaml", "yml", ":8"}, nil},
		{"opaque templates", []string{"--format", ""}, []string{":4"}, []string{"--json"}},
		{"flags after files", []string{"workflow.yml", "--j"}, []string{":4", "--json"}, nil},
		{"flags after stdin", []string{"-", "--j"}, []string{":4", "--json"}, nil},
		{"legacy values after files", []string{"workflow.yml", "-completion", ""}, []string{"bash", "powershell", ":4"}, nil},
		{"subcommand legacy values", []string{"check", "-output-format", "j"}, []string{"json", "jsonl", ":4"}, nil},
		{"subcommand shorthand group", []string{"check", "-qv", "--output-format", "j"}, []string{"json", "jsonl", ":4"}, nil},
		{"bare linter before command", []string{"-tool=shellcheck", "check", "--output-format", "j"}, []string{"json", "jsonl", ":4"}, nil},
		{"bare linter after command", []string{"check", "-tool=shellcheck", "--output-format", "j"}, []string{"json", "jsonl", ":4"}, nil},
		{"nested legacy flags", []string{"config", "show", "-origin", "--j"}, []string{"--json", ":4"}, nil},
		{"flags after delimiter", []string{"workflow.yml", "--", "--j"}, []string{":8"}, []string{"--json"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var out, errout bytes.Buffer
			cmd := cli.Command{Stdout: &out, Stderr: &errout}
			args := append([]string{"actionlint", "__complete"}, tc.args...)
			if code := cmd.Main(args); code != 0 {
				t.Fatalf("exit=%d, stderr=%s", code, &errout)
			}
			for _, want := range tc.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("completion missing %q: %s", want, &out)
				}
			}
			for _, absent := range tc.absent {
				if strings.Contains(out.String(), absent) {
					t.Errorf("unexpected completion %q: %s", absent, &out)
				}
			}
		})
	}
}
