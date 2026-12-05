package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/output"
	"actionlint.kjanat.dev/v2/internal/results"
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

func TestUnusedYAMLAnchorDoesNotMarkWorkflowIncomplete(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	path := filepath.Join(root, "unused-anchor.yml")
	workflow := "on: push\npermissions: {}\nenv:\n  A: &a x\njobs:\n  t:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo\n"
	if err := os.WriteFile(path, []byte(workflow), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, log bytes.Buffer
	command := Command{Stdout: &out, Stderr: &log}
	status := command.MainContext(t.Context(), []string{"actionlint", "check", "--no-config", "--no-tool=shellcheck", "--no-tool=ruff", "--output-format=json", path})
	if status != 1 {
		t.Fatalf("status=%d stdout=%s stderr=%s", status, out.String(), log.String())
	}
	var result struct {
		Completed        bool                     `json:"completed"`
		IncompleteChecks []report.IncompleteCheck `json:"incomplete_checks"`
		Documents        []struct {
			ParseStatus string `json:"parse_status"`
		} `json:"documents"`
		Diagnostics []results.Diagnostic `json:"diagnostics"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !result.Completed || len(result.IncompleteChecks) != 0 {
		t.Fatalf("unused anchor marked check incomplete: completed=%t incomplete=%+v", result.Completed, result.IncompleteChecks)
	}
	if len(result.Documents) != 1 || result.Documents[0].ParseStatus != "complete" {
		t.Fatalf("expected parse_status=complete, got %+v", result.Documents)
	}
	foundAnchor := false
	for _, diag := range result.Diagnostics {
		if diag.Rule == "syntax-check" && strings.Contains(diag.Message, `anchor "a" is defined but not used`) {
			foundAnchor = true
		}
	}
	if !foundAnchor {
		t.Fatalf("missing unused anchor syntax-check finding: %+v", result.Diagnostics)
	}
}
