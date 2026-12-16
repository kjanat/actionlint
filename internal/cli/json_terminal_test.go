package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"actionlint.kjanat.dev/v2/internal/output"

	"golang.org/x/sys/execabs"
)

func TestJSONHelpUsesInvocationContext(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"actionlint", "--json", "--help"},
		{"actionlint", "check", "--json", "--help"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			var out, stderr bytes.Buffer
			command := Command{Stdout: &out, Stderr: &stderr}
			if status := command.MainContext(t.Context(), args); status != 0 || !json.Valid(out.Bytes()) {
				t.Fatalf("help: exit %d, stdout %q, stderr %q", status, &out, &stderr)
			}
			out.Reset()
			stderr.Reset()
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if status := command.MainContext(ctx, args); status != 3 || out.Len() != 0 {
				t.Fatalf("canceled help: exit %d, stdout %q, stderr %q", status, &out, &stderr)
			}
		})
	}
}

func TestTerminalJSONKeepsRedirectedBytes(t *testing.T) {
	t.Parallel()
	data := []byte("{\"unicode\":\"résumé\",\"count\":2}\n")
	var out bytes.Buffer
	if err := writePrettyJSON(t.Context(), &out, output.ColorAlways, data, false); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), data) {
		t.Fatalf("buffer output changed: %q", &out)
	}
	file, err := os.Create(filepath.Join(t.TempDir(), "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	if err := writePrettyJSON(t.Context(), file, output.ColorAlways, data, false); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(file.Name())
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("file output changed: %q, %v", got, err)
	}
	if err := writePrettyJSON(t.Context(), commandFailingIO{}, output.ColorAuto, data, false); err == nil {
		t.Fatal("lost output error")
	}
}

func TestTerminalJSONJQ(t *testing.T) {
	jq, err := execabs.LookPath("jq")
	if err != nil {
		t.Skip("jq not installed")
	}
	version, err := exec.CommandContext(t.Context(), jq, "--version").CombinedOutput()
	if err != nil {
		t.Fatalf("jq version: %s: %v", version, err)
	}
	t.Logf("jq: %s (%s)", jq, bytes.TrimSpace(version))
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	data := []byte(`{"name":"actionlint","list":[true,"résumé"]}`)
	plain, err := formatJSONWithJQ(ctx, jq, data, false)
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(plain) || bytes.Count(plain, []byte("\n")) < 4 || bytes.ContainsRune(plain, '\x1b') {
		t.Fatalf("jq did not pretty-print plain JSON: %q", plain)
	}
	t.Setenv("NO_COLOR", "1")
	colored, err := formatJSONWithJQ(ctx, jq, data, true)
	if err != nil || !bytes.Contains(colored, []byte("\x1b[")) {
		t.Fatalf("explicit color not honored: %q, %v", colored, err)
	}
	canceled, stop := context.WithCancel(t.Context())
	stop()
	if _, err := formatJSONWithJQ(canceled, jq, data, false); !errors.Is(err, context.Canceled) {
		t.Fatal("jq ignored cancellation")
	}
}

func TestJSONFormatterCallerDeadline(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ACTIONLINT_TEST_JSON_FORMATTER", "slow")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	output, err := formatJSONWithJQ(ctx, executable, []byte("{}"), true)
	if err != nil || !bytes.Contains(output, []byte("\x1b[")) {
		t.Fatalf("caller deadline was replaced: %q, %v", output, err)
	}

	expired, stop := context.WithTimeout(t.Context(), time.Millisecond)
	defer stop()
	if _, err := formatJSONWithJQ(expired, executable, []byte("{}"), true); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("formatter deadline cause lost: %v", err)
	}
}

func TestJSONFormatterFailureDetails(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ACTIONLINT_TEST_JSON_FORMATTER", "error")
	_, err = formatJSONWithJQ(t.Context(), executable, []byte("{}"), true)
	if err == nil || !strings.Contains(err.Error(), "formatter fixture failed") {
		t.Fatalf("formatter stderr lost: %v", err)
	}
}

func TestJSONFormatterAcceptsOutputPipeClosingAfterFormatterExits(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ACTIONLINT_TEST_JSON_FORMATTER", "exit-while-descendant-holds-output-pipe")
	output, err := formatJSONWithJQ(t.Context(), executable, []byte("{}"), false)
	if err != nil || string(output) != "{}\n" {
		t.Fatalf("formatter output: %q, %v", output, err)
	}
}

func jsonFormatterHelper(mode string) int {
	switch mode {
	case "error":
		fmt.Fprintln(os.Stderr, "formatter fixture failed")
		return 1
	case "exit-while-descendant-holds-output-pipe":
		return exitWhileDescendantHoldsOutputPipe()
	case "hold-output-pipe-after-formatter-exits":
		fmt.Fprintln(os.Stderr, "ready")
		time.Sleep(400 * time.Millisecond)
		return 0
	}
	if len(os.Args) != 3 || os.Args[1] != "--color-output" || os.Args[2] != "." {
		return 2
	}
	time.Sleep(2100 * time.Millisecond)
	fmt.Print("\x1b[32m{}\x1b[0m\n")
	return 0
}

func exitWhileDescendantHoldsOutputPipe() int {
	executable, err := os.Executable()
	if err != nil {
		return 3
	}
	descendant := exec.CommandContext(context.Background(), executable)
	descendant.Env = append(os.Environ(), "ACTIONLINT_TEST_JSON_FORMATTER=hold-output-pipe-after-formatter-exits")
	descendant.Stdout = os.Stdout
	ready, err := descendant.StderrPipe()
	if err != nil {
		return 3
	}
	if err := descendant.Start(); err != nil {
		return 3
	}
	if _, err := bufio.NewReader(ready).ReadString('\n'); err != nil {
		return 3
	}
	fmt.Println("{}")
	return 0
}
