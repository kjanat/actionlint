package gitcommand_test

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"actionlint.kjanat.dev/v2/internal/integrations/gitcommand"
)

func TestParseRenamedPathsMapsCommitPathsToCurrentPaths(t *testing.T) {
	t.Parallel()
	got, err := gitcommand.ParseRenamedPaths("M\x00edited.yml\x00R087\x00old.yml\x00new.yml\x00C100\x00source.yml\x00copy.yml\x00A\x00added.yml\x00")
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"old.yml": "new.yml"}; !maps.Equal(got, want) {
		t.Fatalf("renames = %q, want %q", got, want)
	}
	empty, err := gitcommand.ParseRenamedPaths("")
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty diff = %q, %v", empty, err)
	}
	for _, malformed := range []string{"R100\x00old.yml\x00", "M\x00", "\x00edited.yml\x00", "M\x00edited.yml", "M\x00\x00"} {
		if _, err := gitcommand.ParseRenamedPaths(malformed); err == nil {
			t.Errorf("malformed diff %q was accepted", malformed)
		}
	}
}

func TestReadCurrentPathsOfFilesRenamedSinceCommitFollowsStagedRename(t *testing.T) {
	t.Parallel()
	root, git := worktreeFixture(t)
	writeWorktreeFile(t, root, ".github/workflows/ci.yml", "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ok\n")
	git("add", ".")
	git("commit", "--quiet", "--no-verify", "-m", "base")
	base := git("rev-parse", "HEAD")
	git("mv", ".github/workflows/ci.yml", ".github/workflows/build.yml")
	got, err := gitcommand.ReadCurrentPathsOfFilesRenamedSinceCommit(t.Context(), root, base)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{".github/workflows/ci.yml": ".github/workflows/build.yml"}; !maps.Equal(got, want) {
		t.Fatalf("renames = %q, want %q", got, want)
	}
}

func TestResolveRevisionToCommitRejectsMissingRevisions(t *testing.T) {
	t.Parallel()
	root, git := worktreeFixture(t)
	writeWorktreeFile(t, root, "README.md", "base\n")
	git("add", ".")
	git("commit", "--quiet", "--no-verify", "-m", "base")
	got, err := gitcommand.ResolveRevisionToCommit(t.Context(), root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if want := git("rev-parse", "HEAD"); got != want {
		t.Fatalf("HEAD resolved to %q, want %q", got, want)
	}
	for _, revision := range []string{"missing-branch", "--all", ""} {
		if _, err := gitcommand.ResolveRevisionToCommit(t.Context(), root, revision); !errors.Is(err, gitcommand.ErrRevisionDoesNotNameACommit) {
			t.Errorf("revision %q: err = %v, want ErrRevisionDoesNotNameACommit", revision, err)
		}
	}
}

func TestWorkTreeTopLevelDirectoryFindsRootFromSubdirectory(t *testing.T) {
	t.Parallel()
	root, _ := worktreeFixture(t)
	writeWorktreeFile(t, root, "nested/file.txt", "x\n")
	got, err := gitcommand.WorkTreeTopLevelDirectory(t.Context(), filepath.Join(root, "nested"))
	if err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("top level = %q, want %q", got, want)
	}
	if _, err := gitcommand.WorkTreeTopLevelDirectory(t.Context(), t.TempDir()); !errors.Is(err, gitcommand.ErrDirectoryOutsideWorkTree) {
		t.Fatalf("directory outside a work tree: err = %v, want ErrDirectoryOutsideWorkTree", err)
	}
}

func TestCheckOutCommitIntoSeparateRepositoryLeavesSourceUntouched(t *testing.T) {
	t.Parallel()
	root, git := worktreeFixture(t)
	git("config", "core.autocrlf", "false")
	writeWorktreeFile(t, root, ".github/workflows/ci.yml", "on: push\n")
	git("add", ".")
	git("commit", "--quiet", "--no-verify", "-m", "base")
	base := git("rev-parse", "HEAD")
	writeWorktreeFile(t, root, ".github/workflows/ci.yml", "on: pull_request\n")
	git("commit", "--quiet", "--no-verify", "-am", "change")
	writeWorktreeFile(t, root, ".github/workflows/ci.yml", "on: workflow_dispatch\n")
	worktreesBefore := git("worktree", "list", "--porcelain")

	destination := t.TempDir()
	if err := gitcommand.CheckOutCommitIntoSeparateRepository(t.Context(), root, base, destination); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(destination, ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "on: push\n" {
		t.Fatalf("checked-out content = %q, want the base commit's content", content)
	}
	if _, err := os.Stat(filepath.Join(destination, ".git")); err != nil {
		t.Fatalf("checkout is not a Git repository: %v", err)
	}
	modes, err := gitcommand.ReadIndex(t.Context(), destination)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{".github/workflows/ci.yml": "100644"}; !maps.Equal(modes.Modes, want) {
		t.Fatalf("checkout index modes = %q, want %q", modes.Modes, want)
	}
	if got := git("worktree", "list", "--porcelain"); got != worktreesBefore {
		t.Fatalf("source worktrees changed from %q to %q", worktreesBefore, got)
	}
	if got := git("status", "--porcelain"); got != "M .github/workflows/ci.yml" {
		t.Fatalf("source status = %q, want only the uncommitted edit", got)
	}
}

func TestCheckOutCommitIntoSeparateRepositoryConvertsLineEndingsLikeSource(t *testing.T) {
	t.Parallel()
	root, git := worktreeFixture(t)
	writeWorktreeFile(t, root, ".github/workflows/ci.yml", "on: push\n")
	git("add", ".")
	git("commit", "--quiet", "--no-verify", "-m", "base")
	git("config", "core.autocrlf", "true")
	destination := t.TempDir()
	if err := gitcommand.CheckOutCommitIntoSeparateRepository(t.Context(), root, git("rev-parse", "HEAD"), destination); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(destination, ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "on: push\r\n" {
		t.Fatalf("checked-out content = %q, want CRLF line endings from the source's core.autocrlf", content)
	}
}
