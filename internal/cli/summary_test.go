package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/output"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

func TestEmptySummaryIsNotAllClear(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	if err := writeCheckSummary(&out, output.ColorNever, report.NewCheckSummary(report.Analysis{})); err != nil {
		t.Fatal(err)
	}
	if out.String() != "No files checked.\n" {
		t.Fatalf("empty summary: %q", out.String())
	}
}

func TestIncompleteActionCheckIsNotAllClear(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	path := filepath.Join(root, "action.yml")
	if err := os.WriteFile(path, []byte("name: test\ndescription: test\nruns: {using: node24, main: \"bad\\u0000.js\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"pretty", "json"} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()
			var out, log bytes.Buffer
			command := Command{Stdout: &out, Stderr: &log}
			args := []string{"actionlint", "check", "--no-config", "--no-tool=shellcheck", "--no-tool=ruff", "--summary", "--output-format=" + format, path}
			if format == "json" {
				args = append(args, "--json")
			}
			status := command.MainContext(t.Context(), args)
			if status != 0 {
				t.Fatalf("status=%d stdout=%s stderr=%s", status, out.String(), log.String())
			}
			if format == "json" {
				var summary struct {
					Summary report.CheckSummary `json:"summary"`
				}
				if err := json.Unmarshal(log.Bytes(), &summary); err != nil {
					t.Fatal(err)
				}
				if len(summary.Summary.IncompleteChecks) != 1 || summary.Summary.IncompleteChecks[0].Rule != "missing-file" {
					t.Fatalf("JSON summary lost incomplete checks: %s", log.String())
				}
			} else if strings.Contains(log.String(), "All clear") || !strings.Contains(log.String(), "could not finish") || !strings.Contains(log.String(), "action.yml") {
				t.Fatalf("incomplete check reported as clean: %s", log.String())
			}
		})
	}
}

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
	status := (&Command{Stdout: &out, Stderr: &log}).MainContext(t.Context(), []string{"actionlint", "check", "--no-config", "--no-tool=shellcheck", "--no-tool=ruff", "--offline", "--output-format=json", unsuppressed})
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
		if got := (&Command{Stdout: &sOut, Stderr: &sErr}).MainContext(t.Context(), args); got != 0 {
			t.Fatalf("expected suppressed status 0 for %v, got %d stdout=%s stderr=%s", args, got, sOut.String(), sErr.String())
		}
	}
}
