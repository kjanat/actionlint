package cli_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/results/edits"
)

func previewFix(t *testing.T, args ...string) (edits.Plan, commandTranscript) {
	t.Helper()
	got := testRunCommand("", append(args, "--diff", "--json")...)
	var plan edits.Plan
	if err := json.Unmarshal([]byte(got.Stdout), &plan); err != nil {
		t.Fatalf("preview: %+v: %v", got, err)
	}
	return plan, got
}

func TestFixPreviewAndApplyRechecks(t *testing.T) {
	t.Parallel()
	shellcheck, err := exec.LookPath("shellcheck")
	if err != nil {
		t.Skip("ShellCheck is not installed")
	}
	// Resolve version-manager shims before changing directory.
	probe := exec.CommandContext(t.Context(), shellcheck, "--version")
	if err := probe.Run(); err != nil {
		t.Skipf("ShellCheck unavailable: %v", err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "workflow.yml")
	content := "on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - shell: bash\n        run: |\n          echo $HOME\npermissions: {}\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"fix", "--no-config", "--no-tool=ruff", "--tool=shellcheck=" + shellcheck, "--include-suggested", path}
	plan, result := previewFix(t, args...)
	if want := testRunCommand("", "check", "--no-config", "--no-tool=ruff", "--tool=shellcheck="+shellcheck, path).Status; result.Status != want {
		t.Fatalf("preview status %d, want the check status %d: %+v", result.Status, want, result)
	}
	if len(plan.Changes) != 1 || !strings.Contains(plan.Changes[0].After, `echo "$HOME"`) {
		t.Fatalf("no quoting fix: %+v", plan)
	}
	original, _ := os.ReadFile(path)
	if string(original) != content {
		t.Fatal("preview modified source")
	}
	result = testRunCommand("", append(args, "--quiet")...)
	if result.Status != 0 {
		t.Fatalf("post-apply check failed: %+v", result)
	}
	written, _ := os.ReadFile(path)
	if string(written) != plan.Changes[0].After {
		t.Fatalf("unexpected edits: %s", written)
	}
}

func TestFixUnusedSuppressions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, before, after string }{
		{"all unused", "      - run: echo ok # ignore[expression-reference, script-interpolation] -- obsolete\n", "      - run: echo ok\n"},
		{"partially used", "      - run: echo '::set-output name=x::y' # actionlint:ignore deprecated-commands, script-interpolation -- keep reason\n", "      - run: echo '::set-output name=x::y' # actionlint:ignore deprecated-commands -- keep reason\n"},
		{"next line", "      # ignore-next-line expression-reference\n      - run: echo ok\n", "      - run: echo ok\n"},
		{"script all unused", "      - shell: node {0}\n        run: |\n          f(); // ignore[expression-reference, script-interpolation] -- obsolete\n", "      - shell: node {0}\n        run: |\n          f();\n"},
		{"script partially used", "      - shell: node {0}\n        run: |\n          f('${{ github.ref_name }}'); // actionlint:ignore script-interpolation, expression-reference -- keep reason\n", "      - shell: node {0}\n        run: |\n          f('${{ github.ref_name }}'); // actionlint:ignore script-interpolation -- keep reason\n"},
		{"script next line", "      - shell: node {0}\n        run: |\n          // ignore-next-line expression-reference\n          f();\n", "      - shell: node {0}\n        run: |\n          f();\n"},
	} {
		for _, ending := range []string{"\n", "\r\n"} {
			t.Run(tc.name+ending, func(t *testing.T) {
				t.Parallel()
				const prefix = "on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n"
				before := strings.ReplaceAll(prefix+tc.before+"permissions: {}\n", "\n", ending)
				after := strings.ReplaceAll(prefix+tc.after+"permissions: {}\n", "\n", ending)
				path := filepath.Join(t.TempDir(), "ci.yml")
				if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
					t.Fatal(err)
				}
				plan, got := previewFix(t, "fix", "--norc", path)
				if got.Status != 0 || len(plan.Changes) != 1 || len(plan.Skipped) != 0 || plan.Changes[0].After != after {
					t.Fatalf("unsafe or overlapping suppression cleanup: %+v, %+v", got, plan)
				}
				data, err := os.ReadFile(path)
				if err != nil || string(data) != before {
					t.Fatalf("preview modified source: %q, %v", data, err)
				}
				got = testRunCommand("", "fix", "--norc", path)
				data, err = os.ReadFile(path)
				if got.Status != 0 || err != nil || string(data) != after {
					t.Fatalf("cleanup did not apply and recheck cleanly: %+v; bytes=%q, err=%v", got, data, err)
				}
			})
		}
	}
}

func TestFixMisspelledKeys(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		file, source string
		changes      []string
	}{
		{"ci.yml", "on: push\r\npermissions: {}\r\njobs:\r\n  test:\r\n    runs-no: ubuntu-latest\r\n    steps:\r\n      - {run: 'echo café', 'working-dir': '${{ runner.temp }}'} # keep\r\n", []string{"runs-no:", "runs-on:", "'working-dir':", "'working-directory':"}},
		{"action.yml", "name: Test\ndescription: Test\nruns:\n  using: composite\n  steps:\n    - run: pwd\n      shell: bash\n      working-dir: /tmp\n", []string{"working-dir:", "working-directory:"}},
	} {
		t.Run(tc.file, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), tc.file)
			if err := os.WriteFile(path, []byte(tc.source), 0o600); err != nil {
				t.Fatal(err)
			}
			got := testRunCommand("", "fix", "--norc", path)
			content, err := os.ReadFile(path)
			if err != nil || got.Status != 0 || string(content) != strings.NewReplacer(tc.changes...).Replace(tc.source) {
				t.Fatalf("apply: %+v, file: %q, err: %v", got, content, err)
			}
		})
	}
}

func TestMisspelledKeyHintSurvivesFixCollision(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ file, source string }{
		{"ci.yml", `on: push
permissions: {}
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: pwd
        working-dir: /tmp
        working-directory: /opt
`},
		{"action.yml", `name: Test
description: Test
runs:
  using: composite
  steps:
    - run: pwd
      shell: bash
      working-dir: /tmp
      working-directory: /opt
`},
	} {
		t.Run(tc.file, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), tc.file)
			if err := os.WriteFile(path, []byte(tc.source), 0o600); err != nil {
				t.Fatal(err)
			}
			report := testRunCommand("", "check", "--norc", "--diagnostic-width", "180", path)
			if report.Status != 1 || !strings.Contains(report.Stdout, `did you mean "working-directory"?`) {
				t.Fatalf("expected the spelling hint: %+v", report)
			}
			plan, preview := previewFix(t, "fix", "--norc", path)
			if preview.Status != 1 || len(plan.Changes) != 0 {
				t.Fatalf("expected an empty fix plan: %+v, %+v", preview, plan)
			}
			applied := testRunCommand("", "fix", "--norc", path)
			if applied.Status != 1 || !strings.Contains(strings.Join(strings.Fields(applied.Stdout), " "), `did you mean "working-directory"?`) {
				t.Fatalf("expected the diagnostic after apply: %+v", applied)
			}
			data, err := os.ReadFile(path)
			if err != nil || string(data) != tc.source {
				t.Fatalf("fix changed a colliding key: %q, %v", data, err)
			}
		})
	}
}

func TestFixMisspelledLooseActionMetadataKeyNeedsReview(t *testing.T) {
	t.Parallel()
	const source = "name: Probe\ndescription: Audit\noutputz: {}\ninputs:\n  probe:\n    description: test\n    defaut: go\n    x-internal: true\nruns: {using: composite, steps: []}\n"
	path := filepath.Join(t.TempDir(), "action.yml")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	report := testRunCommand("", "check", "--norc", "--diagnostic-width", "180", path)
	if report.Status != 0 || strings.Count(report.Stdout, "warning[misspelled-action-metadata-key]") != 2 ||
		!strings.Contains(report.Stdout, `GitHub ignores key "defaut" at "inputs.probe" in action metadata. did you mean "default"?`) ||
		strings.Contains(report.Stdout, "x-internal") {
		t.Fatalf("expected two warnings: %+v", report)
	}
	if plan, preview := previewFix(t, "fix", "--norc", path); len(plan.Changes) != 0 || len(plan.Skipped) != 2 {
		t.Fatalf("expected two skipped renames: %+v, %+v", preview, plan)
	}
	applied := testRunCommand("", "fix", "--norc", path)
	data, err := os.ReadFile(path)
	if err != nil || applied.Status != 0 || string(data) != source {
		t.Fatalf("fix applied a suggested rename without review: %+v, %q, %v", applied, data, err)
	}
	applied = testRunCommand("", "fix", "--include-suggested", "--norc", path)
	data, err = os.ReadFile(path)
	want := strings.NewReplacer("outputz:", "outputs:", "defaut:", "default:").Replace(source)
	if err != nil || applied.Status != 0 || string(data) != want {
		t.Fatalf("suggested renames: %+v, %q, %v", applied, data, err)
	}
}

func TestFixScriptCommentSuppressions(t *testing.T) {
	t.Parallel()
	const prefix = "on: issues\npermissions: {}\njobs:\n  t:\n    runs-on: ubuntu-latest\n    steps:\n      - shell: node {0}\n        run: |\n"
	before := prefix + "          f('http://x/#a', '${{ github.event.issue.title }}'); // ignore[expression-reference, script-injection] -- keep\n" +
		"          // ignore-next-line expression-reference\n" +
		"          g('é'); // actionlint:ignore script-injection, expression-reference\n"
	after := prefix + "          f('http://x/#a', '${{ github.event.issue.title }}'); // ignore[script-injection] -- keep\n" +
		"          g('é');\n"
	path := filepath.Join(t.TempDir(), "ci.yml")
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	got := testRunCommand("", "fix", "--norc", path)
	data, err := os.ReadFile(path)
	if got.Status != 0 || err != nil || string(data) != after {
		t.Fatalf("cleanup did not apply and recheck cleanly: %+v; bytes=%q, err=%v", got, data, err)
	}
}

func TestFixScriptCommentKeepsBlockIndentation(t *testing.T) {
	t.Parallel()
	const prefix = "on: issues\npermissions: {}\njobs:\n  t:\n    runs-on: ubuntu-latest\n    steps:\n      - shell: node {0}\n        run: |\n"
	for _, tc := range []struct{ name, before, after string }{
		{"deeper next line", "          // ignore-next-line expression-reference\n            f();\n          g();\n", "          //\n            f();\n          g();\n"},
		{"leading blank line", "\n          // ignore-next-line expression-reference\n            f();\n          g();\n", "\n          //\n            f();\n          g();\n"},
		{"same indentation", "          // ignore-next-line expression-reference\n          f();\n", "          f();\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "ci.yml")
			if err := os.WriteFile(path, []byte(prefix+tc.before), 0o600); err != nil {
				t.Fatal(err)
			}
			got := testRunCommand("", "fix", "--norc", path)
			data, err := os.ReadFile(path)
			if got.Status != 0 || err != nil || string(data) != prefix+tc.after {
				t.Fatalf("fix: %+v; bytes=%q, err=%v", got, data, err)
			}
			if recheck := testRunCommand("", "check", "--norc", path); recheck.Status != 0 {
				t.Fatalf("recheck: %+v", recheck)
			}
		})
	}
}
