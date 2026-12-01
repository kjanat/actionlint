package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/cli"
	"actionlint.kjanat.dev/v2/internal/workflowrun"
)

func TestRunLocalLinuxWorkflow(t *testing.T) {
	kernel := os.Getenv("ACTIONLINT_TEST_KERNEL")
	if kernel == "" {
		kernel = "../../../../../libraries/browser-lsp/node_modules/unkernel/dist/unkernel.wasm"
		if _, err := os.Stat(kernel); os.IsNotExist(err) {
			t.Skip("install browser workspace dependencies or set ACTIONLINT_TEST_KERNEL")
		}
	}
	kernel, err := filepath.Abs(kernel)
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	cmd := exec.CommandContext(t.Context(), "git", "init", "-q", repo)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %s: %v", output, err)
	}
	for src, dst := range map[string]string{"job.yml": ".github/workflows/test.yml", "action.yml": ".github/actions/emit/action.yml"} {
		data, err := os.ReadFile(filepath.Join("../../../../workflowrun/testdata", src))
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(repo, dst)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("ACTIONLINT_PROBE_HOST_SECRET", "host-only")
	var stdout, stderr bytes.Buffer
	app := cli.Command{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr}
	code := app.MainContext(t.Context(), []string{"actionlint", "-C", repo, "run", ".github/workflows/test.yml", "--kernel", kernel, "--offline", "--json"})
	var report workflowrun.Report
	if code != 7 || json.Unmarshal(stdout.Bytes(), &report) != nil || report.Code != 7 || len(report.Steps) != 5 {
		t.Fatalf("status %d, stdout %s, stderr %s", code, &stdout, &stderr)
	}
	if report.Steps[2].Stdout != "dist:shared:built:aarch64\n" || report.Steps[3].Stderr != "deliberate-failure\n" || report.Steps[4].Status != "skipped" {
		t.Fatalf("unexpected report: %+v", report)
	}
	if _, err := os.Stat(filepath.Join(repo, "product", "marker.txt")); !os.IsNotExist(err) {
		t.Fatalf("guest write reached workspace: %v", err)
	}
}
