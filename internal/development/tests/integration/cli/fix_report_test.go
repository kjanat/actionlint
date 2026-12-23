package cli_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/cli"
	"actionlint.kjanat.dev/v2/internal/integrations/gitcommand"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/edits"
)

const fixWorkflow = "on: pull_request\npermissions: {}\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n" +
	"      # ignore-next-line expression-reference\n      - run: echo ok\n      - run: echo \"${{ github.head_ref }}\"\n        shell: bash\n"

const fixedWorkflow = "on: pull_request\npermissions: {}\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n" +
	"      - run: echo ok\n      - run: echo \"${{ github.head_ref }}\"\n        shell: bash\n"

func skippedHeadRef(line int) string {
	return "Skipped 1 fix:\n" +
		fmt.Sprintf("  ci.yml:%d:24 script-injection/untrusted-interpolation: Use the existing GITHUB_HEAD_REF environment variable\n", line) +
		fmt.Sprintf("    replace %d:20-%d:42 with \"${GITHUB_HEAD_REF}\"\n", line, line) +
		"    reason: the fix is suggested and needs review\n" +
		"    preview: actionlint fix --diff --include-suggested ci.yml\n" +
		"    apply: actionlint fix --include-suggested ci.yml\n"
}

func runFix(t *testing.T, args ...string) (status int, stdout, stderr string) {
	t.Helper()
	var out, log bytes.Buffer
	args = append([]string{"actionlint", "fix", "--no-config", "--no-tools", "--offline", "--color=never", "--summary=false"}, args...)
	status = (&cli.Command{Stdout: &out, Stderr: &log}).MainContext(t.Context(), args)
	return status, out.String(), log.String()
}

func writeFixWorkflow(t *testing.T, content string) {
	t.Helper()
	if err := os.WriteFile("ci.yml", []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFixWorkflow(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestFixWritesSafeFixesAndListsSkippedFixes(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFixWorkflow(t, fixWorkflow)
	status, stdout, stderr := runFix(t, "ci.yml")
	if got := readFixWorkflow(t); got != fixedWorkflow {
		t.Fatalf("written source:\n%s", got)
	}
	if want := "Fixed ci.yml\n" + skippedHeadRef(8); status != 1 || stderr != want {
		t.Fatalf("status=%d\nstderr:\n%s\nwant:\n%s", status, stderr, want)
	}
	if !strings.Contains(stdout, "--> ci.yml:8:24") || strings.Contains(stdout, "unused-suppression") {
		t.Fatalf("remaining findings:\n%s", stdout)
	}
	status, stdout, stderr = runFix(t, "ci.yml")
	if want := "No fixes written.\n" + skippedHeadRef(8); status != 1 || stderr != want || !strings.Contains(stdout, "--> ci.yml:8:24") {
		t.Fatalf("second run: status=%d\nstderr:\n%s\nstdout:\n%s", status, stderr, stdout)
	}
}

func TestFixDiffWritesNothing(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFixWorkflow(t, fixWorkflow)
	status, stdout, stderr := runFix(t, "--diff", "ci.yml")
	const diff = "--- a/ci.yml\n+++ b/ci.yml\n@@ -4,7 +4,6 @@\n   build:\n     runs-on: ubuntu-latest\n     steps:\n" +
		"-      # ignore-next-line expression-reference\n       - run: echo ok\n       - run: echo \"${{ github.head_ref }}\"\n         shell: bash\n"
	if status != 1 || stdout != diff || stderr != skippedHeadRef(9) {
		t.Fatalf("status=%d\nstdout:\n%s\nstderr:\n%s", status, stdout, stderr)
	}
	if got := readFixWorkflow(t); got != fixWorkflow {
		t.Fatalf("--diff wrote the source:\n%s", got)
	}
	status, stdout, stderr = runFix(t, "--diff", "--include-suggested", "ci.yml")
	if status != 1 || !strings.Contains(stdout, "+      - run: echo \"${GITHUB_HEAD_REF}\"\n") || stderr != "" {
		t.Fatalf("include suggested: status=%d\nstdout:\n%s\nstderr:\n%s", status, stdout, stderr)
	}
}

func TestFixDiffWithoutFixes(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFixWorkflow(t, fixedWorkflow)
	status, stdout, stderr := runFix(t, "--diff", "--include-suggested", "--ignore", "script-injection", "ci.yml")
	if status != 0 || stdout != "" || stderr != "No fixes to preview.\n" {
		t.Fatalf("status=%d\nstdout:\n%s\nstderr:\n%s", status, stdout, stderr)
	}
}

func TestFixJSON(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFixWorkflow(t, fixWorkflow)
	status, stdout, _ := runFix(t, "--diff", "--json", "--json-pretty=false", "ci.yml")
	var plan edits.Plan
	if err := json.Unmarshal([]byte(stdout), &plan); err != nil || status != 1 || len(plan.Changes) != 1 || plan.Changes[0].After != fixedWorkflow || len(plan.Skipped) != 1 || plan.Skipped[0].Start.Line != 9 {
		t.Fatalf("status=%d plan=%+v err=%v\n%s", status, plan, err, stdout)
	}
	status, stdout, stderr := runFix(t, "--json", "--json-pretty=false", "ci.yml")
	var record struct {
		Fix *struct {
			Written []string        `json:"written"`
			Skipped []edits.Skipped `json:"skipped"`
		} `json:"fix"`
	}
	if err := json.Unmarshal([]byte(stderr), &record); err != nil || record.Fix == nil || len(record.Fix.Written) != 1 || !strings.HasSuffix(record.Fix.Written[0], "ci.yml") || len(record.Fix.Skipped) != 1 || record.Fix.Skipped[0].Start.Line != 8 {
		t.Fatalf("fix record: %+v err=%v\n%s", record.Fix, err, stderr)
	}
	var findings struct {
		ExitCode    int                  `json:"exit_code"`
		Diagnostics []results.Diagnostic `json:"diagnostics"`
	}
	if err := json.Unmarshal([]byte(stdout), &findings); err != nil || status != 1 || findings.ExitCode != 1 || len(findings.Diagnostics) != 1 {
		t.Fatalf("status=%d findings=%+v err=%v\n%s", status, findings, err, stdout)
	}
	status, _, stderr = runFix(t, "--json", "--json-pretty=false", "ci.yml")
	if err := json.Unmarshal([]byte(stderr), &record); err != nil || status != 1 || record.Fix.Written == nil || len(record.Fix.Written) != 0 {
		t.Fatalf("second run record: %+v err=%v\n%s", record.Fix, err, stderr)
	}
}

func TestFixQuietOmitsReport(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFixWorkflow(t, fixWorkflow)
	status, _, stderr := runFix(t, "--quiet", "ci.yml")
	if status != 1 || stderr != "" || readFixWorkflow(t) != fixedWorkflow {
		t.Fatalf("status=%d stderr=%q", status, stderr)
	}
	writeFixWorkflow(t, fixWorkflow)
	status, stdout, stderr := runFix(t, "--quiet", "--diff", "ci.yml")
	if status != 1 || stderr != "" || !strings.HasPrefix(stdout, "--- a/ci.yml\n") {
		t.Fatalf("diff: status=%d stdout=%q stderr=%q", status, stdout, stderr)
	}
}

func TestFixDeprecatedApply(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFixWorkflow(t, fixWorkflow)
	status, _, stderr := runFix(t, "--apply", "ci.yml")
	if status != 1 || !strings.HasPrefix(stderr, "warning: --apply is deprecated; fix writes edits by default\nFixed ci.yml\n") || readFixWorkflow(t) != fixedWorkflow {
		t.Fatalf("status=%d stderr=%q", status, stderr)
	}
	status, _, stderr = runFix(t, "--apply", "--diff", "ci.yml")
	if status != 2 || stderr != "--apply cannot be combined with --diff\n" {
		t.Fatalf("status=%d stderr=%q", status, stderr)
	}
}

func TestFixRefusesTargetsOutsideTheRepository(t *testing.T) {
	t.Parallel()
	const before = "on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ok # ignore[expression-reference] -- obsolete\n"
	const after = "on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ok\n"
	write := func(t *testing.T, path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, target, link, error string
		repository                bool
	}{
		{"outside the repository", "outside.yml", "repository/.github/workflows/link.yml", "outside the repository", true},
		{"inside Git metadata", "repository/.git/target.yml", "repository/.github/workflows/link.yml", "inside Git metadata", true},
		{"inside Git metadata without a repository", "other/.git/target.yml", "link.yml", "inside Git metadata", false},
		{"inside the repository", "repository/target.yml", "repository/.github/workflows/link.yml", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			if tc.repository {
				if err := os.Mkdir(filepath.Join(root, "repository"), 0o700); err != nil {
					t.Fatal(err)
				}
				if output, err := gitcommand.Command(t.Context(), "git", filepath.Join(root, "repository"), "init", "-q").CombinedOutput(); err != nil {
					t.Skipf("git init: %v: %s", err, output)
				}
			}
			target, link := filepath.Join(root, filepath.FromSlash(tc.target)), filepath.Join(root, filepath.FromSlash(tc.link))
			write(t, target)
			if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			var out, log bytes.Buffer
			status := (&cli.Command{Stdout: &out, Stderr: &log}).MainContext(t.Context(), []string{"actionlint", "fix", "--no-config", "--no-tools", "--offline", "--summary=false", link})
			got, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			if tc.error == "" {
				if status != 0 || string(got) != after {
					t.Fatalf("status=%d stderr=%s target=%q", status, &log, got)
				}
				return
			}
			if status != 3 || !strings.Contains(log.String(), tc.error) || string(got) != before {
				t.Fatalf("status=%d stderr=%s target=%q", status, &log, got)
			}
		})
	}
}

func TestFixSkipsSharedWorkflows(t *testing.T) {
	root, shared := t.TempDir(), t.TempDir()
	gitRepository(t, root)
	t.Chdir(root)
	local := filepath.Join(root, "action.yml")
	const action = "name: example\ndescription: example\nruns:\n  using: composite\n  steps:\n    - shell: bash\n      run: echo \"${{ github.head_ref }}\"\n"
	if err := os.WriteFile(local, []byte(action), 0o600); err != nil {
		t.Fatal(err)
	}
	workflow := filepath.Join(shared, "workflows", "ci.yml")
	if err := os.MkdirAll(filepath.Dir(workflow), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(workflow, []byte(fixWorkflow), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(shared, filepath.Join(root, ".github")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	args := []string{"fix", "--no-config", "--no-tools", "--offline", "--include-suggested"}
	preview := testRunCommand("", append(args, "--diff", "--json")...)
	var plan edits.Plan
	if err := json.Unmarshal([]byte(preview.Stdout), &plan); err != nil || preview.Status != 1 || len(plan.Changes) != 1 || filepath.Base(plan.Changes[0].Path) != "action.yml" || len(plan.Skipped) == 0 {
		t.Fatalf("preview: %+v, %v", preview, err)
	}
	for _, skip := range plan.Skipped {
		if skip.Reason != edits.SkipSharedWorkflow {
			t.Fatalf("skipped: %+v", skip)
		}
	}
	applied := testRunCommand("", args...)
	if applied.Status != 1 || !strings.Contains(applied.Stderr, "shared workflow outside the repository") {
		t.Fatalf("apply: %+v", applied)
	}
	if data, err := os.ReadFile(local); err != nil || !strings.Contains(string(data), "${GITHUB_HEAD_REF}") {
		t.Fatalf("local action: %s, %v", data, err)
	}
	gitRepository(t, shared)
	if checked := testRunCommand("", "check", "--no-config", "--no-tools", "--offline"); checked.Status != 0 {
		t.Fatalf("local check: %+v", checked)
	}
	explicit := testRunCommand("", append(args, ".github/workflows/ci.yml")...)
	if explicit.Status != 3 || !strings.Contains(explicit.Stderr, "outside the repository") {
		t.Fatalf("explicit: %+v", explicit)
	}
	if data, err := os.ReadFile(workflow); err != nil || string(data) != fixWorkflow {
		t.Fatalf("shared workflow: %s, %v", data, err)
	}
}

func TestFixCombinesLinkedWorkflowAliases(t *testing.T) {
	root := t.TempDir()
	gitRepository(t, root)
	t.Chdir(root)
	dir := filepath.Join(root, "ci", "workflows")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("ci", filepath.Join(root, ".github")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	file := filepath.Join(dir, "one.yml")
	if err := os.WriteFile(file, []byte(fixWorkflow), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("one.yml", filepath.Join(dir, "two.yml")); err != nil {
		t.Fatal(err)
	}
	args := []string{"fix", "--no-config", "--no-tools", "--offline"}
	preview := testRunCommand("", append(args, "--diff", "--json")...)
	var plan edits.Plan
	if err := json.Unmarshal([]byte(preview.Stdout), &plan); err != nil || preview.Status != 1 || len(plan.Changes) != 1 || plan.Changes[0].After != fixedWorkflow {
		t.Fatalf("preview: %+v, %v", preview, err)
	}
	applied := testRunCommand("", args...)
	if applied.Status != 1 || strings.Count(applied.Stderr, "Fixed ") != 1 {
		t.Fatalf("apply: %+v", applied)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != fixedWorkflow {
		t.Fatalf("target: %q, %v", data, err)
	}
}

func TestFixReportsWritesOnSubsequentFailure(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		level string
		shown bool
	}{
		{"info", true},
		{"warn", true},
		{"error", true},
		{"silent", false},
	} {
		t.Run(tc.level, func(t *testing.T) {
			t.Parallel()
			file := filepath.Join(t.TempDir(), "workflow.yml")
			if err := os.WriteFile(file, []byte(fixWorkflow), 0o600); err != nil {
				t.Fatal(err)
			}
			got := testRunCommand("", "fix", "--no-config", "--no-tools", "--offline", "--log-level="+tc.level, "--template", "{{ index . 999 }}", file)
			if shown := strings.Contains(got.Stderr, "Fixed ") && strings.Contains(got.Stderr, "workflow.yml"); got.Status != 3 || shown != tc.shown {
				t.Fatalf("written file shown=%t want %t: %+v", shown, tc.shown, got)
			}
			if data, err := os.ReadFile(file); err != nil || string(data) != fixedWorkflow {
				t.Fatalf("target: %q, %v", data, err)
			}
		})
	}
}

type fileCreatingWriter struct {
	bytes.Buffer
	path string
}

func (w *fileCreatingWriter) Write(data []byte) (int, error) {
	if err := os.WriteFile(w.path, []byte("another process"), 0o600); err != nil {
		return 0, err
	}
	return w.Buffer.Write(data)
}

func TestFixNamesWrittenFilesWhenTheReportCannotBePublished(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		level string
		named int
	}{
		{"info", 1},
		{"warn", 1},
		{"error", 1},
		{"silent", 0},
	} {
		t.Run(tc.level, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			workflow, report := filepath.Join(root, "workflow.yml"), filepath.Join(root, "report.json")
			if err := os.WriteFile(workflow, []byte(fixWorkflow), 0o600); err != nil {
				t.Fatal(err)
			}
			log := &fileCreatingWriter{path: report}
			command := cli.Command{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: log}
			status := command.MainContext(t.Context(), []string{"actionlint", "fix", "--no-config", "--no-tools", "--offline", "--verbose", "--log-level=" + tc.level, "--output-file", report, workflow})
			if got := strings.Count(log.String(), "Fixed "); status != 3 || got != tc.named {
				t.Fatalf("status=%d written file named %d times, want %d: %s", status, got, tc.named, log.String())
			}
			if data, err := os.ReadFile(workflow); err != nil || string(data) != fixedWorkflow {
				t.Fatalf("target: %q, %v", data, err)
			}
			if data, err := os.ReadFile(report); err != nil || string(data) != "another process" {
				t.Fatalf("report: %q, %v", data, err)
			}
		})
	}
}
