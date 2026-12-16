package cli_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/integrations/gitcommand"
)

const baseRevisionWorkflow = `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo ${{ github.event.head_commit.message }}
`

const shiftedBaseRevisionWorkflow = `name: build
on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo ${{ github.event.head_commit.message }}
`

const shiftedWorkflowWithNewFinding = shiftedBaseRevisionWorkflow + "      - run: echo ${{ github.head_ref }}\n"

func baseRevisionRepository(t *testing.T, files map[string]string) (root, base string, git func(...string) string) {
	t.Helper()
	root = t.TempDir()
	gitRepository(t, root)
	git = func(args ...string) string {
		t.Helper()
		args = append([]string{"-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "-c", "core.autocrlf=false"}, args...)
		out, err := gitcommand.Command(t.Context(), "git", root, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	for name, content := range files {
		writeBaseRevisionFile(t, root, name, content)
	}
	git("add", ".")
	git("commit", "--quiet", "--no-verify", "-m", "base")
	return root, git("rev-parse", "HEAD"), git
}

func writeBaseRevisionFile(t *testing.T, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func reportedFindings(t *testing.T, got commandTranscript) []string {
	t.Helper()
	var result struct {
		Diagnostics []struct {
			Rule  string `json:"rule"`
			Path  string `json:"path"`
			Start struct {
				Line int `json:"line"`
			} `json:"start"`
		} `json:"diagnostics"`
	}
	if err := json.Unmarshal([]byte(got.Stdout), &result); err != nil {
		t.Fatalf("decode %+v: %v", got, err)
	}
	findings := []string{}
	for _, d := range result.Diagnostics {
		findings = append(findings, fmt.Sprintf("%s %s:%d", d.Rule, filepath.ToSlash(d.Path), d.Start.Line))
	}
	return findings
}

func assertReportedFindings(t *testing.T, got commandTranscript, status int, want ...string) {
	t.Helper()
	if want == nil {
		want = []string{}
	}
	if findings := reportedFindings(t, got); got.Status != status || !slices.Equal(findings, want) {
		t.Fatalf("status %d, findings %q; want status %d, findings %q\nstderr: %s", got.Status, findings, status, want, got.Stderr)
	}
}

func TestCheckNewFromRevisionHidesFindingsMovedByUnrelatedLines(t *testing.T) {
	root, base, _ := baseRevisionRepository(t, map[string]string{".github/workflows/ci.yml": baseRevisionWorkflow})
	t.Chdir(root)
	writeBaseRevisionFile(t, root, ".github/workflows/ci.yml", shiftedBaseRevisionWorkflow)
	assertReportedFindings(t, testRunCommand("", "check", "--no-config", "--json", "--new-from-rev", base), 0)

	writeBaseRevisionFile(t, root, ".github/workflows/ci.yml", shiftedWorkflowWithNewFinding)
	got := testRunCommand("", "check", "--no-config", "--json", "--log-level", "info", "--new-from-rev", base)
	assertReportedFindings(t, got, 1, "script-injection .github/workflows/ci.yml:8")
	if want := `{"log":"verbose: base revision ` + base + `: 2 existing findings not reported"}`; !strings.Contains(got.Stderr, want) {
		t.Fatalf("stderr lacks %q:\n%s", want, got.Stderr)
	}
	if strings.Contains(got.Stderr, "actionlint-base-revision-") {
		t.Fatalf("stderr logs the base revision check:\n%s", got.Stderr)
	}
}

func TestCheckNewFromRevisionMatchesFindingsThroughSymlinkedWorkingDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating a directory symlink requires a privilege on Windows")
	}
	root, base, _ := baseRevisionRepository(t, map[string]string{".github/workflows/ci.yml": baseRevisionWorkflow})
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	t.Chdir(link)
	writeBaseRevisionFile(t, root, ".github/workflows/ci.yml", shiftedWorkflowWithNewFinding)
	assertReportedFindings(t, testRunCommand("", "check", "--no-config", "--json", "--new-from-rev", base), 1, "script-injection .github/workflows/ci.yml:8")
}

func TestCheckNewFromRevisionFollowsRenamedFiles(t *testing.T) {
	root, base, git := baseRevisionRepository(t, map[string]string{".github/workflows/ci.yml": baseRevisionWorkflow})
	t.Chdir(root)
	git("mv", ".github/workflows/ci.yml", ".github/workflows/build.yml")
	writeBaseRevisionFile(t, root, ".github/workflows/build.yml", shiftedWorkflowWithNewFinding)
	git("commit", "--quiet", "--no-verify", "-am", "rename")
	assertReportedFindings(t, testRunCommand("", "check", "--no-config", "--json", "--new-from-rev", base), 1, "script-injection .github/workflows/build.yml:8")
}

func TestCheckNewFromRevisionReportsEveryFindingOfFilesAbsentFromBase(t *testing.T) {
	root, base, _ := baseRevisionRepository(t, map[string]string{".github/workflows/ci.yml": baseRevisionWorkflow})
	outside := filepath.Join(t.TempDir(), "outside.yml")
	if err := os.WriteFile(outside, []byte(baseRevisionWorkflow), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	writeBaseRevisionFile(t, root, ".github/workflows/release.yml", baseRevisionWorkflow)
	added := []string{"missing-permissions .github/workflows/release.yml:3", "script-injection .github/workflows/release.yml:6"}
	assertReportedFindings(t, testRunCommand("", "check", "--no-config", "--json", "--new-from-rev", base, ".github/workflows/release.yml"), 1, added...)
	assertReportedFindings(t, testRunCommand("", "check", "--no-config", "--json", "--new-from-rev", base), 1, added...)

	got := testRunCommand("", "check", "--no-config", "--json", "--new-from-rev", base, outside, ".github/workflows/ci.yml")
	findings := reportedFindings(t, got)
	if got.Status != 1 || len(findings) != 2 || !strings.HasSuffix(findings[0], "outside.yml:3") || !strings.HasSuffix(findings[1], "outside.yml:6") {
		t.Fatalf("file outside the repository: status %d, findings %q; want only that file's two findings", got.Status, findings)
	}
}

func TestCheckNewFromRevisionChecksBaseWithCurrentConfiguration(t *testing.T) {
	const disableScriptInjection = "lint: {rules: {security: {script-injection: off}}}\n"
	t.Run("deleted configuration", func(t *testing.T) {
		root, base, git := baseRevisionRepository(t, map[string]string{
			".github/workflows/ci.yml": baseRevisionWorkflow,
			".github/actionlint.yaml":  disableScriptInjection,
		})
		t.Chdir(root)
		git("rm", "--quiet", ".github/actionlint.yaml")
		assertReportedFindings(t, testRunCommand("", "check", "--json", "--new-from-rev", base), 0)
	})
	t.Run("changed configuration", func(t *testing.T) {
		root, base, _ := baseRevisionRepository(t, map[string]string{
			".github/workflows/ci.yml": baseRevisionWorkflow,
			".github/actionlint.yaml":  disableScriptInjection,
		})
		t.Chdir(root)
		writeBaseRevisionFile(t, root, ".github/actionlint.yaml", "lint: {rules: {security: {missing-permissions: off}}}\n")
		assertReportedFindings(t, testRunCommand("", "check", "--json", "--new-from-rev", base), 0)
	})
}

func TestCheckNewFromRevisionResolvesRelativePathsFromCurrentDirectory(t *testing.T) {
	root, base, _ := baseRevisionRepository(t, map[string]string{".github/workflows/ci.yml": baseRevisionWorkflow})
	writeBaseRevisionFile(t, root, ".github/workflows/ci.yml", shiftedBaseRevisionWorkflow)
	writeBaseRevisionFile(t, root, "scratch/ci-config.yaml", "{}\n")
	writeBaseRevisionFile(t, root, "scratch/policy.yml", `lint:
  lifecycle:
    policies:
      - id: required-runner
        description: Require supported runners
        match: {subjects: [runners], events: [support-ends]}
        notifications: [{starts: {on: effective-date}, severity: error}]
`)
	t.Chdir(filepath.Join(root, "scratch"))
	got := testRunCommand("", "check", "--json", "--config", "ci-config.yaml", "--enforce-policy", "policy.yml", "--new-from-rev", base, "../.github/workflows/ci.yml")
	assertReportedFindings(t, got, 0)
}

func TestCheckNewFromRevisionRejectsUnusableBase(t *testing.T) {
	root, _, _ := baseRevisionRepository(t, map[string]string{".github/workflows/ci.yml": baseRevisionWorkflow})
	t.Chdir(root)
	for _, tc := range []struct {
		name, input string
		args        []string
		want        string
	}{
		{"missing revision", "", []string{"--new-from-rev", "missing-branch"}, `--new-from-rev: "missing-branch": revision does not name a commit`},
		{"stdin", baseRevisionWorkflow, []string{"--new-from-rev", "HEAD", "-"}, "--new-from-rev requires files from a Git work tree; stdin has no base revision"},
	} {
		got := testRunCommand(tc.input, append([]string{"check", "--no-config"}, tc.args...)...)
		if got.Status != 2 || !strings.Contains(got.Stderr, tc.want) {
			t.Errorf("%s: status %d, stderr %q; want status 2 and %q", tc.name, got.Status, got.Stderr, tc.want)
		}
	}
	outside := t.TempDir()
	writeBaseRevisionFile(t, outside, "ci.yml", baseRevisionWorkflow)
	t.Chdir(outside)
	got := testRunCommand("", "check", "--no-config", "--new-from-rev", "HEAD", "ci.yml")
	if got.Status != 2 || !strings.Contains(got.Stderr, "directory is outside a Git work tree") {
		t.Fatalf("outside a work tree: status %d, stderr %q", got.Status, got.Stderr)
	}
}

func TestCheckNewFromRevisionFailsWithoutGit(t *testing.T) {
	root, base, _ := baseRevisionRepository(t, map[string]string{".github/workflows/ci.yml": baseRevisionWorkflow})
	t.Chdir(root)
	t.Setenv("PATH", t.TempDir())
	got := testRunCommand("", "check", "--no-config", "--new-from-rev", base)
	if got.Status != 3 || !strings.Contains(got.Stderr, "git") {
		t.Fatalf("status %d, stderr %q; want status 3 naming Git", got.Status, got.Stderr)
	}
}

func TestCheckNewFromRevisionFailsWhenBaseCannotBeChecked(t *testing.T) {
	root, base, _ := baseRevisionRepository(t, map[string]string{".github/workflows/ci.yml": baseRevisionWorkflow})
	t.Chdir(root)
	missing := filepath.Join(t.TempDir(), "missing")
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, missing)
	}
	got := testRunCommand("", "check", "--no-config", "--new-from-rev", base)
	if want := "check base revision " + base + ": "; got.Status != 3 || !strings.Contains(got.Stderr, want) {
		t.Fatalf("status %d, stderr %q; want status 3 and %q", got.Status, got.Stderr, want)
	}
}

func TestCheckNewFromRevisionReportsBaseFindingCopiedIntoNewJob(t *testing.T) {
	root, base, _ := baseRevisionRepository(t, map[string]string{".github/workflows/ci.yml": `on: issues
permissions: {}
jobs:
  a:
    runs-on: ubuntu-latest
    steps:
      - run: echo "${{ github.event.issue.title }}"
`})
	t.Chdir(root)
	writeBaseRevisionFile(t, root, ".github/workflows/ci.yml", `on: issues
permissions: {}
jobs:
  a:
    runs-on: ubuntu-latest
    steps:
      - run: echo "$TITLE"
        env:
          TITLE: ${{ github.event.issue.title }}
  b:
    runs-on: ubuntu-latest
    steps:
      - run: echo "${{ github.event.issue.title }}"
`)
	assertReportedFindings(t, testRunCommand("", "check", "--no-config", "--json", "--new-from-rev", base), 1, "script-injection .github/workflows/ci.yml:13")
}

func TestCheckNewFromRevisionReportsNewFindingOnUnchangedLine(t *testing.T) {
	const action = `name: x
description: x
inputs:
  token: {description: t, required: true}
runs:
  using: composite
  steps:
    - run: echo "$T"
      shell: bash
      env: {T: "${{ inputs.token }}"}
`
	root, base, _ := baseRevisionRepository(t, map[string]string{
		".github/workflows/ci.yml": `on: push
permissions: {}
jobs:
  a:
    runs-on: ubuntu-latest
    steps:
      - uses: ./.github/actions/x
`,
		".github/actions/x/action.yml": action,
		".github/workflows/caller.yml": `on: push
permissions: {}
jobs:
  call:
    uses: ./.github/workflows/reusable.yml
`,
		".github/workflows/reusable.yml": `on:
  workflow_call:
    inputs:
      token: {type: string, required: true}
permissions: {}
jobs:
  r:
    runs-on: ubuntu-latest
    steps:
      - run: echo "$T"
        env: {T: "${{ inputs.token }}"}
`,
	})
	t.Chdir(root)
	writeBaseRevisionFile(t, root, ".github/actions/x/action.yml", strings.Replace(action, "  token: {description: t, required: true}\n", "  token: {description: t, required: true}\n  environment: {description: e, required: true}\n", 1))
	reusable, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "reusable.yml"))
	if err != nil {
		t.Fatal(err)
	}
	writeBaseRevisionFile(t, root, ".github/workflows/reusable.yml", strings.ReplaceAll(string(reusable), "token", "environment"))
	got := testRunCommand("", "check", "--no-config", "--json", "--new-from-rev", base)
	assertReportedFindings(t, got, 1, "workflow-call .github/workflows/caller.yml:5", "required-input .github/workflows/ci.yml:7")
	if !strings.Contains(got.Stdout, `missing input \"environment\"`) || !strings.Contains(got.Stdout, `input \"environment\" is required`) {
		t.Fatalf("reported findings are not the new environment inputs:\n%s", got.Stdout)
	}
}

func TestCheckNewFromRevisionUsesCurrentExtendedConfiguration(t *testing.T) {
	root, base, _ := baseRevisionRepository(t, map[string]string{
		".github/workflows/ci.yml": `on: push
permissions: {}
jobs:
  a:
    runs-on: [self-hosted, gpu-box]
    steps:
      - run: echo hi
`,
		".github/actionlint.yaml": "extends: [./shared.yaml]\n",
		".github/shared.yaml":     "repository:\n  runners: [gpu-box]\n",
	})
	t.Chdir(root)
	writeBaseRevisionFile(t, root, ".github/shared.yaml", "repository:\n  runners: []\n")
	if got := reportedFindings(t, testRunCommand("", "check", "--json")); len(got) != 1 {
		t.Fatalf("current check findings = %q, want the unknown gpu-box label", got)
	}
	assertReportedFindings(t, testRunCommand("", "check", "--json", "--new-from-rev", base), 0)
}

func TestCheckNewFromRevisionFetchesBaseFilesOfPartialClone(t *testing.T) {
	source, _, git := baseRevisionRepository(t, map[string]string{".github/workflows/ci.yml": baseRevisionWorkflow})
	writeBaseRevisionFile(t, source, ".github/workflows/ci.yml", shiftedWorkflowWithNewFinding)
	git("commit", "--quiet", "--no-verify", "-am", "change")
	git("config", "uploadpack.allowFilter", "true")
	clone := filepath.Join(t.TempDir(), "clone")
	if out, err := gitcommand.Command(t.Context(), "git", source, "clone", "--quiet", "--filter=blob:none", "file://"+filepath.ToSlash(source), clone).CombinedOutput(); err != nil {
		t.Fatalf("git clone: %v: %s", err, out)
	}
	t.Chdir(clone)
	offline := testRunCommand("", "--offline", "check", "--no-config", "--json", "--new-from-rev", "HEAD~1")
	if offline.Status != 3 || !strings.Contains(offline.Stderr, "check base revision") {
		t.Fatalf("offline: status %d, stderr %q; want status 3 for the unfetched base files", offline.Status, offline.Stderr)
	}
	assertReportedFindings(t, testRunCommand("", "check", "--no-config", "--json", "--new-from-rev", "HEAD~1"), 1, "script-injection .github/workflows/ci.yml:8")
}

func TestCheckNewFromRevisionIdentifiesStepsByIDOrName(t *testing.T) {
	root, base, _ := baseRevisionRepository(t, map[string]string{".github/workflows/ci.yml": `on: issues
permissions: {}
jobs:
  a:
    runs-on: ubuntu-latest
    steps:
      - id: greet
        run: echo "${{ github.event.issue.title }}"
      - name: report
        run: echo "${{ github.event.issue.body }}"
`})
	t.Chdir(root)
	writeBaseRevisionFile(t, root, ".github/workflows/ci.yml", `on: issues
permissions: {}
jobs:
  a:
    runs-on: ubuntu-latest
    steps:
      - run: echo setup
      - id: greet
        run: echo "${{ github.event.issue.title }}"
      - name: report
        run: echo "$BODY"
        env:
          BODY: ${{ github.event.issue.body }}
      - name: announce
        run: echo "${{ github.event.issue.body }}"
`)
	assertReportedFindings(t, testRunCommand("", "check", "--no-config", "--json", "--new-from-rev", base), 1, "script-injection .github/workflows/ci.yml:15")
}

func TestCheckNewFromRevisionUsesNewlyExtendedConfiguration(t *testing.T) {
	root, base, _ := baseRevisionRepository(t, map[string]string{
		".github/workflows/ci.yml": `on: issues
permissions: {}
jobs:
  a:
    runs-on: [self-hosted, gpu-box]
    steps:
      - run: echo "${{ github.event.issue.title }}"
`,
		".github/actionlint.yaml": "{}\n",
	})
	t.Chdir(root)
	writeBaseRevisionFile(t, root, ".github/actionlint.yaml", "extends: [./shared.yaml]\n")
	writeBaseRevisionFile(t, root, ".github/shared.yaml", "repository:\n  runners: [gpu-box]\n")
	assertReportedFindings(t, testRunCommand("", "check", "--json"), 1, "script-injection .github/workflows/ci.yml:7")
	assertReportedFindings(t, testRunCommand("", "check", "--json", "--new-from-rev", base), 0)
}

func TestCheckNewFromRevisionUsesCurrentToolBackend(t *testing.T) {
	module, err := os.ReadFile(filepath.Join(componentTestdata, "..", "..", "module", "testdata", "engines", "echo.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	module, err = testutil.ReplaceWasmDataString(module, []byte(`"engine":{"name":"echo"`), []byte(`"engine":{"name":"ruff"`))
	if err != nil {
		t.Fatal(err)
	}
	root, base, _ := baseRevisionRepository(t, map[string]string{
		".github/workflows/ci.yml": pythonWorkflow,
		".github/actionlint.yaml":  "tools:\n  ruff:\n    backend:\n      wasm: {path: ../engines/ruff.wasm}\n",
	})
	if err := os.MkdirAll(filepath.Join(root, "engines"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "engines", "ruff.wasm"), module, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	if got := runWithDefaultRuff(""); got.Status != 1 || !strings.Contains(got.Stdout, "F821") {
		t.Fatalf("current check: status %d, stdout %q, stderr %q; want the engine's F821 finding", got.Status, got.Stdout, got.Stderr)
	}
	if got := runWithDefaultRuff("", "--new-from-rev", base); got.Status != 0 || got.Stdout != "" {
		t.Fatalf("status %d, stdout %q, stderr %q; want the base check to run the current engine", got.Status, got.Stdout, got.Stderr)
	}
}

func TestCheckNewFromRevisionLeavesFilesBehindBaseSymlinksUntouched(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating a symlink requires a privilege on Windows")
	}
	outside := t.TempDir()
	writeBaseRevisionFile(t, outside, "actionlint.yaml", "# outside\n{}\n")
	root, _, git := baseRevisionRepository(t, map[string]string{"README.md": "base\n"})
	if err := os.Symlink(outside, filepath.Join(root, ".github")); err != nil {
		t.Fatal(err)
	}
	git("add", ".github")
	git("commit", "--quiet", "--no-verify", "-m", "link")
	base := git("rev-parse", "HEAD")
	git("rm", "--quiet", ".github")
	writeBaseRevisionFile(t, root, ".github/workflows/ci.yml", baseRevisionWorkflow)
	writeBaseRevisionFile(t, root, ".github/actionlint.yaml", "{}\n")
	t.Chdir(root)
	testRunCommand("", "check", "--json", "--new-from-rev", base)
	if content, err := os.ReadFile(filepath.Join(outside, "actionlint.yaml")); err != nil || string(content) != "# outside\n{}\n" {
		t.Fatalf("file behind the base revision's .github symlink: content %q, err %v; want it unchanged", content, err)
	}
}
