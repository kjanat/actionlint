package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/cli"
	"actionlint.kjanat.dev/v2/internal/integrations/gitcommand"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

type unusedYAMLAnchorCheckResult struct {
	Completed        bool                     `json:"completed"`
	IncompleteChecks []report.IncompleteCheck `json:"incomplete_checks"`
	Documents        []struct {
		ParseStatus string `json:"parse_status"`
	} `json:"documents"`
	Diagnostics []results.Diagnostic `json:"diagnostics"`
}

func checkWorkflowsWithAnUnusedYAMLAnchor(t *testing.T, paths ...string) unusedYAMLAnchorCheckResult {
	t.Helper()
	var out, log bytes.Buffer
	command := cli.Command{Stdout: &out, Stderr: &log}
	status := command.MainContext(t.Context(), append([]string{"actionlint", "check", "--no-config", "--no-tool=shellcheck", "--no-tool=ruff", "--output-format=json"}, paths...))
	if status != 1 {
		t.Fatalf("status=%d stdout=%s stderr=%s", status, out.String(), log.String())
	}
	var result unusedYAMLAnchorCheckResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestUnusedYAMLAnchorDoesNotMarkWorkflowIncomplete(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	path := filepath.Join(root, "unused-anchor.yml")
	workflow := "on: push\npermissions: {}\nenv:\n  A: &a x\njobs:\n  t:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo\n"
	if err := os.WriteFile(path, []byte(workflow), 0o600); err != nil {
		t.Fatal(err)
	}
	result := checkWorkflowsWithAnUnusedYAMLAnchor(t, path)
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

func TestWorkflowRunNamesResolveAProducerWithAnUnusedYAMLAnchor(t *testing.T) {
	t.Parallel()
	const producer = "name: Build\non: push\npermissions: {}\nenv:\n  A: &a x\njobs:\n  t:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo\n"
	const consumer = "on:\n  workflow_run:\n    workflows: [%s]\n    types: [completed]\npermissions: {}\njobs:\n  t:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo\n"
	for _, tc := range []struct {
		name, producerName   string
		wantsUnknownProducer bool
	}{
		{"consumer names the producer", "Build", false},
		{"consumer names no workflow", "Missing", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			directory := filepath.Join(root, ".github", "workflows")
			if err := os.MkdirAll(directory, 0o755); err != nil {
				t.Fatal(err)
			}
			producerPath, consumerPath := filepath.Join(directory, "producer.yml"), filepath.Join(directory, "consumer.yml")
			if err := os.WriteFile(producerPath, []byte(producer), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(consumerPath, []byte(strings.Replace(consumer, "%s", tc.producerName, 1)), 0o600); err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{{"init", "--quiet"}, {"add", "--", ".github"}} {
				if output, err := gitcommand.Command(t.Context(), "git", root, args...).CombinedOutput(); err != nil {
					t.Fatalf("prepare repository index: %v: %s", err, output)
				}
			}
			result := checkWorkflowsWithAnUnusedYAMLAnchor(t, producerPath, consumerPath)
			if !result.Completed || len(result.IncompleteChecks) != 0 {
				t.Fatalf("unused anchor in the producer left a check incomplete: completed=%t incomplete=%+v", result.Completed, result.IncompleteChecks)
			}
			reportsUnknownProducer := false
			for _, diagnostic := range result.Diagnostics {
				reportsUnknownProducer = reportsUnknownProducer || diagnostic.Rule == "workflow-run-names"
			}
			if reportsUnknownProducer != tc.wantsUnknownProducer {
				t.Fatalf("workflow-run-names reported=%t, want %t: %+v", reportsUnknownProducer, tc.wantsUnknownProducer, result.Diagnostics)
			}
		})
	}
}
