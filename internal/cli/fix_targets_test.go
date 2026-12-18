package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/input/discovery"
	"actionlint.kjanat.dev/v2/internal/results/edits"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

func TestFixInputThroughAnotherSpelling(t *testing.T) {
	t.Parallel()
	const before = "name: example\ndescription: example\nruns:\n  using: composite\n  steps:\n    - shell: bash\n      run: echo \"${{ github.head_ref }}\"\n"
	const after = "name: example\ndescription: example\nruns:\n  using: composite\n  steps:\n    - shell: bash\n      run: echo \"${GITHUB_HEAD_REF}\"\n"
	for _, spelling := range []string{"symlinked directory", "symlinked file"} {
		t.Run(spelling, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			physical := filepath.Join(root, "physical")
			if err := os.Mkdir(physical, 0o700); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(physical, "action.yml")
			if err := os.WriteFile(target, []byte(before), 0o600); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(root, "alias", "action.yml")
			link, destination := filepath.Join(root, "alias"), physical
			if spelling == "symlinked file" {
				path = filepath.Join(root, "action.yml")
				link, destination = path, target
			}
			if err := os.Symlink(destination, link); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			args := []string{"actionlint", "fix", "--no-config", "--no-tool=shellcheck", "--no-tool=ruff", "--offline", "--include-suggested", path}
			var out, log bytes.Buffer
			if status := (&Command{Stdout: &out, Stderr: &log}).MainContext(t.Context(), append(args, "--diff", "--json")); status != 1 {
				t.Fatalf("preview status=%d stderr=%s stdout=%s", status, &log, &out)
			}
			var plan edits.Plan
			if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
				t.Fatalf("preview: %v: %s", err, &out)
			}
			if len(plan.Changes) != 1 || plan.Changes[0].After != after {
				t.Fatalf("plan=%+v", plan)
			}
			if filepath.Clean(plan.Changes[0].Path) != filepath.Clean(path) {
				t.Fatalf("preview path = %q, want supplied path %q", plan.Changes[0].Path, path)
			}
			out.Reset()
			log.Reset()
			if status := (&Command{Stdout: &out, Stderr: &log}).MainContext(t.Context(), append(args, "--quiet")); status != 0 {
				t.Fatalf("apply status=%d stderr=%s stdout=%s", status, &log, &out)
			}
			written, err := os.ReadFile(target)
			if err != nil || string(written) != after {
				t.Fatalf("written=%q error=%v", written, err)
			}
			info, err := os.Lstat(link)
			if err != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Fatalf("fix replaced the symlink: %v %v", info, err)
			}
		})
	}
}

func TestFixTargetReaderRejectsOtherFiles(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	input := filepath.Join(root, "input.yml")
	other := filepath.Join(root, "other.yml")
	for _, path := range []string{input, other} {
		if err := os.WriteFile(path, []byte("on: push\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	alias := filepath.Join(root, "alias.yml")
	if err := os.Symlink(other, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	reader := fixTargets{}.reader(t.Context(), []string{input, root})
	if _, err := reader.ReadFile(input); err != nil {
		t.Fatalf("analysis input rejected: %v", err)
	}
	for _, path := range []string{other, alias, filepath.Join(root, "missing.yml")} {
		if _, err := reader.ReadFile(path); err == nil || !strings.Contains(err.Error(), "was not an analysis input") {
			t.Fatalf("%s: error=%v", path, err)
		}
	}
}

func TestFixRejectsRetargetedWorkflow(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	original := filepath.Join(root, "original", "workflows", "ci.yml")
	replacement := filepath.Join(root, "other", "workflows", "ci.yml")
	for _, path := range []string{original, replacement} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("on: push\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(root, ".github")
	if err := os.Symlink("original", link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	path := filepath.Join(link, "workflows", "ci.yml")
	physical, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(physical, "original", "workflows", "ci.yml")
	targets := linkedFixTargets([]report.LintedFile{{Path: path, LinkedWorkflow: discovery.LinkedWorkflow{Repository: physical, Target: target}}})
	if got, err := targets.resolve(path); err != nil || got != target || targets.target(path).ReadOnly {
		t.Fatalf("original target: %q, %v", got, err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", link); err != nil {
		t.Fatal(err)
	}
	if _, err := targets.resolve(path); err == nil || !strings.Contains(err.Error(), "changed since discovery") {
		t.Fatalf("retargeted workflow: %v", err)
	}
}

func TestExplicitFixKeepsNestedCheckout(t *testing.T) {
	t.Parallel()
	outer := t.TempDir()
	inner := filepath.Join(outer, ".github", "tools", "inner")
	for _, root := range []string{outer, inner} {
		if err := os.MkdirAll(filepath.Join(root, ".git"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "target.yml"), []byte("name: action\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(inner, "action.yml")
	if err := os.Symlink(filepath.Join(outer, "target.yml"), link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	targets := fixTargets{}
	if _, err := targets.resolve(link); err == nil || !strings.Contains(err.Error(), "outside the repository") {
		t.Fatalf("target in outer checkout: %v", err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target.yml", link); err != nil {
		t.Fatal(err)
	}
	if _, err := targets.resolve(link); err != nil {
		t.Fatalf("target in nested checkout: %v", err)
	}
}
