package lsp

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/repositoryfixture"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
	"actionlint.kjanat.dev/v2/internal/integrations/gitcommand"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

func TestEditorConfiguredIgnoresDoNotScanRepository(t *testing.T) {
	root := t.TempDir()
	if out, err := gitcommand.Command(t.Context(), "git", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	pathWithGitShim, countQueries := repositoryfixture.NewGitFileListingQueryCounter(t)
	t.Setenv("PATH", pathWithGitShim)
	fixturefiles.Write(t, root, ".github/actionlint.yaml", `lint:
  rules:
    preset: none
    correctness:
      script-interpolation: error
      unused-suppression: info
ignores: [{rule: script-interpolation, file: 'action/**'}]
`)
	path := filepath.Join(root, ".github/workflows/unsaved.yaml")
	result, err := analyzeDocuments(t.Context(), checking.Options{WorkingDir: root}, map[string]Document{
		path: {URI: sourcetext.FileURI(path), Text: "on: push\njobs:\n  demo:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ${{ github.event.head_commit.message }}\n"},
	})
	if got := countQueries(); got != 0 {
		t.Fatalf("editor analysis made %d Git file queries, want 0", got)
	}
	if err != nil || len(result.Diagnostics) != 1 || result.Diagnostics[0].Rule != "script-interpolation" {
		t.Fatalf("editor analysis = %+v, %v", result, err)
	}

	path = fixturefiles.Write(t, root, ".github/workflows/saved.yaml", "on: push\njobs:\n  demo:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ok\n")
	if _, err := checking.Check(t.Context(), checking.Options{WorkingDir: root},
		checkrequest.Request{Kind: checkrequest.Files, Paths: []string{path}}); err != nil {
		t.Fatal(err)
	}
	if got := countQueries(); got == 0 {
		t.Fatal("explicit file analysis made no Git file queries")
	}
}

func TestEditorConfiguredIgnoresDoNotWalkFilesystem(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if out, err := gitcommand.Command(t.Context(), "git", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	fixturefiles.Write(t, root, ".github/actionlint.yaml", `lint:
  rules:
    preset: none
    correctness:
      script-interpolation: error
      unused-suppression: info
ignores: [{rule: script-interpolation, file: 'action/**'}]
`)
	const workflow = "on: push\njobs:\n  demo:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ${{ github.event.head_commit.message }}\n"
	path := fixturefiles.Write(t, root, ".github/workflows/saved.yaml", workflow)
	blocked := filepath.Join(root, "unreadable")
	if err := os.Mkdir(blocked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(blocked, 0o000); err != nil {
		t.Skipf("cannot restrict directory permissions: %v", err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(blocked, 0o700); err != nil {
			t.Error(err)
		}
	})
	if _, err := os.ReadDir(blocked); !errors.Is(err, fs.ErrPermission) {
		t.Skipf("directory read did not fail with a permission error: %v", err)
	}

	options := checking.Options{WorkingDir: root, NoIgnore: true}
	disk, err := checking.Check(t.Context(), options, checkrequest.Request{Kind: checkrequest.Files, Paths: []string{path}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(disk.IncompleteChecks, func(check report.IncompleteCheck) bool {
		return check.Rule == "unused-suppression" &&
			strings.Contains(check.Reason, "could not list files for configured ignores") &&
			strings.Contains(check.Reason, blocked)
	}) {
		t.Fatalf("disk analysis did not report the blocked inventory: %+v", disk.IncompleteChecks)
	}

	editor, err := analyzeEditorDocuments(t.Context(), options, map[string]Document{
		path: {URI: sourcetext.FileURI(path), Text: workflow},
	}, func(ctx context.Context, options checking.Options, sources []workspace.InputFile) (*report.Analysis, error) {
		result, err := checkEditorDocuments(ctx, options, sources)
		if result != nil && len(result.IncompleteChecks) != 0 {
			t.Errorf("editor analysis reported incomplete checks: %+v", result.IncompleteChecks)
		}
		return result, err
	})
	if err != nil || len(editor.Diagnostics) != 1 || editor.Diagnostics[0].Rule != "script-interpolation" {
		t.Fatalf("editor analysis = %+v, %v", editor, err)
	}
}
