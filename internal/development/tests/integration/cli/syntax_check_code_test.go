package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"actionlint.kjanat.dev/v2/internal/cli"
)

func TestSyntaxCheckFindingPreservesCodeAndSupportsCodeIgnores(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	unsuppressed := filepath.Join(root, "unsuppressed.yml")
	inlineIgnored := filepath.Join(root, "inline-ignored.yml")
	if err := os.WriteFile(unsuppressed, []byte("on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    bogus: 1\n    steps:\n      - run: echo ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inlineIgnored, []byte("on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    bogus: 1 # ignore[syntax-check/unknown-key]\n    steps:\n      - run: echo ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, log bytes.Buffer
	status := (&cli.Command{Stdout: &out, Stderr: &log}).MainContext(t.Context(), []string{"actionlint", "check", "--no-config", "--no-tool=shellcheck", "--no-tool=ruff", "--offline", "--output-format=json", unsuppressed})
	if status != 1 {
		t.Fatalf("unsuppressed status=%d stdout=%s stderr=%s", status, out.String(), log.String())
	}
	var result struct {
		Diagnostics []struct {
			Rule    string `json:"rule"`
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"diagnostics"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Diagnostics) != 1 || result.Diagnostics[0].Rule != "syntax-check" || result.Diagnostics[0].Code != "unknown-key" {
		t.Fatalf("expected syntax-check/unknown-key diagnostic, got %+v", result.Diagnostics)
	}

	for _, args := range [][]string{
		{"actionlint", "check", "--no-config", "--no-tool=shellcheck", "--no-tool=ruff", "--offline", inlineIgnored},
		{"actionlint", "check", "--no-config", "--no-tool=shellcheck", "--no-tool=ruff", "--offline", "--ignore", "syntax-check/unknown-key", unsuppressed},
	} {
		var sOut, sErr bytes.Buffer
		if got := (&cli.Command{Stdout: &sOut, Stderr: &sErr}).MainContext(t.Context(), args); got != 0 {
			t.Fatalf("expected suppressed status 0 for %v, got %d stdout=%s stderr=%s", args, got, sOut.String(), sErr.String())
		}
	}
}
