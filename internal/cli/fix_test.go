package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/integrations/gitcommand"
	"actionlint.kjanat.dev/v2/internal/model/applicability"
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
	status = (&Command{Stdout: &out, Stderr: &log}).MainContext(t.Context(), args)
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
		Fix *fixOutcome `json:"fix"`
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

func TestSkippedFixReasons(t *testing.T) {
	t.Parallel()
	position := func(line, column int) sourcetext.Position { return sourcetext.Position{Line: line, Column: column} }
	const remote = "https://github.com/owner/action/blob/v1/action.yml"
	root := t.TempDir()
	file := filepath.Join(root, "dir", "my file.yml")
	display := filepath.Join("dir", "my file.yml")
	var b strings.Builder
	writeSkippedFixes(&b, root, []edits.Skipped{
		{
			Rule: "rule", Path: "ci.yml", Start: position(2, 3), Reason: edits.SkipRemoteSource, Applicability: applicability.Safe, Description: "Rename the input",
			Edits: []results.Edit{{Path: remote, Start: position(4, 5), End: position(4, 9), Replacement: "new\n"}},
		},
		{
			Rule: "rule", Code: "code", Path: file, Start: position(1, 1), Reason: edits.SkipReviewRequired, Applicability: applicability.Unsafe, Description: "Delete the key",
			Edits: []results.Edit{{Path: file, Start: position(1, 1), End: position(2, 1)}},
		},
	})
	want := "Skipped 2 fixes:\n" +
		"  ci.yml:2:3 rule: Rename the input\n" +
		"    replace " + remote + ":4:5-4:9 with \"new\\n\"\n" +
		"    reason: the fix edits a remote source\n" +
		"  " + display + ":1:1 rule/code: Delete the key\n" +
		"    replace 1:1-2:1 with \"\"\n" +
		"    reason: the fix is unsafe and needs review\n" +
		"    preview: actionlint fix --diff --include-suggested '" + display + "'\n" +
		"    apply: actionlint fix --include-suggested '" + display + "'\n"
	if b.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", b.String(), want)
	}
}

func TestFixHelpShowsFixControlsAndExitStatus(t *testing.T) {
	t.Parallel()
	help := func(args ...string) string {
		var out, log bytes.Buffer
		if status := (&Command{Stdout: &out, Stderr: &log}).MainContext(t.Context(), append([]string{"actionlint"}, args...)); status != 0 {
			t.Fatalf("%v: status=%d", args, status)
		}
		return out.String() + log.String()
	}
	fix := help("fix", "--help", "--color=never")
	for _, want := range []string{
		"\nFixes:\n      --diff                Print edits as a unified diff and write no files\n      --include-suggested   Include fixes that need review\n",
		"\nExamples:\n  actionlint fix ",
		"actionlint fix --diff --json ",
		"\n  0  No findings remain   1  Findings remain   2  Invalid arguments   3  Could not complete\n",
	} {
		if !strings.Contains(fix, want) {
			t.Fatalf("fix help lacks %q:\n%s", want, fix)
		}
	}
	if strings.Contains(fix, "--apply") {
		t.Fatalf("fix help lists the deprecated --apply:\n%s", fix)
	}
	if check := help("check", "--help", "--color=never"); !strings.Contains(check, "\n  0  No findings   1  Findings   2  Invalid arguments   3  Could not complete\n") || strings.Contains(check, "\nFixes:") {
		t.Fatalf("check help:\n%s", check)
	}
	var description commandDescription
	if err := json.Unmarshal([]byte(help("fix", "--help", "--json")), &description); err != nil || description.ExitCodes[0] != "no findings remain" || description.ExitCodes[1] != "findings remain" {
		t.Fatalf("fix help JSON: %+v err=%v", description.ExitCodes, err)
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
			status := (&Command{Stdout: &out, Stderr: &log}).MainContext(t.Context(), []string{"actionlint", "fix", "--no-config", "--no-tools", "--offline", "--summary=false", link})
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
