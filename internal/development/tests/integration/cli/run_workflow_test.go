package cli_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/cli"
	"actionlint.kjanat.dev/v2/internal/integrations/gitcommand"
	"actionlint.kjanat.dev/v2/internal/workflowrun"
)

func TestRunLocalLinuxWorkflow(t *testing.T) {
	kernel := os.Getenv("ACTIONLINT_TEST_KERNEL")
	if kernel == "" {
		kernel = "libraries/browser-lsp/node_modules/unkernel/dist/unkernel.wasm"
		if _, err := os.Stat(kernel); os.IsNotExist(err) {
			t.Skip("install browser workspace dependencies or set ACTIONLINT_TEST_KERNEL")
		}
	}
	kernel, err := filepath.Abs(kernel)
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	cmd := gitcommand.Command(t.Context(), "git", repo, "init", "-q")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %s: %v", output, err)
	}
	for src, dst := range map[string]string{"job.yml": ".github/workflows/test.yml", "action.yml": ".github/actions/emit/action.yml"} {
		data, err := os.ReadFile(filepath.Join("internal/workflowrun/testdata", src))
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

func TestCachedOfficialWorkflowResults(t *testing.T) {
	if os.Getenv("ACTIONLINT_TEST_CACHED_RESULTS") == "" {
		t.Skip("requires cached actions/cache@v6, upload-artifact@v7, download-artifact@v8 and guest runtime assets")
	}
	repo := t.TempDir()
	if out, err := gitcommand.Command(t.Context(), "git", repo, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %s: %v", out, err)
	}
	src, err := os.ReadFile("internal/workflowrun/testdata/results.yml")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "results.yml"), src, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	app := cli.Command{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr}
	t.Chdir(repo)
	args := []string{"actionlint", "run", "results.yml", "--job", "consume", "--timeout", "15m", "--offline", "--json"}
	if kernel := os.Getenv("ACTIONLINT_TEST_KERNEL"); kernel != "" {
		args = append(args, "--kernel", kernel)
	}
	code := app.MainContext(t.Context(), args)
	var report workflowrun.Report
	if code != 0 || json.Unmarshal(stdout.Bytes(), &report) != nil || len(report.Steps) == 0 || report.Steps[len(report.Steps)-1].Stdout != "both round trips passed\n" {
		t.Fatalf("status %d, stdout %s, stderr %s", code, &stdout, &stderr)
	}
	if len(report.Artifacts) != 1 || report.Artifacts[0].Filename != "payload.zip" {
		t.Fatalf("unexpected artifacts: %+v", report.Artifacts)
	}
	z, err := zip.OpenReader(report.Artifacts[0].Location)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	f, err := z.Open("note")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil || string(b) != "artifact-payload\n" {
		t.Fatalf("exported note %q: %v", b, err)
	}
}
