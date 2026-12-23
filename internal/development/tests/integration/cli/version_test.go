package cli_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/cli"
	"actionlint.kjanat.dev/v2/internal/cli/exitcode"
	"actionlint.kjanat.dev/v2/internal/integrations/buildinfo"
)

func TestVersionShorthand(t *testing.T) {
	t.Parallel()
	for _, tail := range [][]string{nil, {"--json"}} {
		want := testRunCommand("", append([]string{"--version"}, tail...)...)
		got := testRunCommand("", append([]string{"-V"}, tail...)...)
		if want != got || got.Status != 0 {
			t.Fatalf("-V differs from --version: %+v / %+v", got, want)
		}
	}
	if got := testRunCommand(commandGoodWorkflow, "-v", "-"); got.Status != 0 || got.Stdout != "" || !strings.Contains(got.Stderr, "verbose: Linting") {
		t.Fatalf("-v stopped enabling verbose checks: %+v", got)
	}
	if got := testRunCommand(commandGoodWorkflow, "-V=false", "-"); got != (commandTranscript{}) {
		t.Fatalf("-V=false did not run the check: %+v", got)
	}
}

func TestQuietVersionPrintsOnlyTheVersionNumber(t *testing.T) {
	want := commandTranscript{Stdout: buildinfo.Version() + "\n"}
	quietArguments := [][]string{{"-q", "--version"}, {"--version", "--quiet"}, {"-q", "version"}, {"version", "-q"}, {"-q", "-version"}}
	for _, args := range quietArguments {
		if got := testRunCommandDefaults("", args...); got != want {
			t.Errorf("%q = %+v, want %+v", args, got, want)
		}
	}

	if full, got := testRunCommandDefaults("", "--version", "--json"), testRunCommandDefaults("", "-q", "--version", "--json"); got != full {
		t.Errorf("-q changed the JSON version: %+v, want %+v", got, full)
	}

	t.Setenv("ACTIONLINT_QUIET", "true")
	for _, args := range [][]string{{"--version"}, {"version"}} {
		if got := testRunCommandDefaults("", args...); got != want {
			t.Errorf("ACTIONLINT_QUIET=true %q = %+v, want %+v", args, got, want)
		}
	}
	if got := testRunCommandDefaults("", "--quiet=false", "--version"); got.Status != 0 || !strings.Contains(got.Stdout, "built with ") {
		t.Errorf("--quiet=false kept the environment's quiet version: %+v", got)
	}
}

func TestCommandVersionNamesTheModule(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	cmd := cli.Command{Stdin: os.Stdin, Stdout: &output, Stderr: &output}

	if status := cmd.Main([]string{"actionlint", "-version"}); status != exitcode.ExitSuccessNoProblem {
		t.Fatal("exit status should be 0 but got", status)
	}

	lines := strings.Split(strings.TrimSuffix(output.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("version output should have 3 lines but has %d: %q", len(lines), output.String())
	}
	if !strings.HasPrefix(lines[0], "actionlint.kjanat.dev/v2 ") {
		t.Errorf("first line should start with the module path: %q", lines[0])
	}
}
