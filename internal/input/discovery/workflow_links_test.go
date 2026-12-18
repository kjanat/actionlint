package discovery

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/files"
)

func TestWorkflowDiscoveryFileLinks(t *testing.T) {
	t.Parallel()
	root, outside := t.TempDir(), t.TempDir()
	writeFixture(t, root, "regular.yml", "on: push\n")
	writeFixture(t, outside, "ci.yml", "on: push\n")
	for name, target := range map[string]string{"linked.yml": filepath.Join(outside, "ci.yml"), "action.yml": filepath.Join(outside, "ci.yml"), "linked-directory": outside} {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	reader := files.New(t.Context(), nil, nil)
	workflows, err := Workflows(t.Context(), root, reader)
	want := []string{filepath.Join(root, "action.yml"), filepath.Join(root, "linked.yml"), filepath.Join(root, "regular.yml")}
	if err != nil || !slices.Equal(workflows, want) {
		t.Fatalf("workflow file links: %v, %v; want %v", workflows, err, want)
	}
	yaml, err := YAML(t.Context(), root, reader)
	if err != nil || !slices.Equal(yaml, []string{filepath.Join(root, "regular.yml")}) {
		t.Fatalf("ordinary directory followed links: %v, %v", yaml, err)
	}
	actions, err := Actions(t.Context(), root, reader)
	if err != nil || len(actions) != 0 {
		t.Fatalf("action discovery followed links: %v, %v", actions, err)
	}
}

func TestWorkflowDiscoverySkipsIgnoredFileLinks(t *testing.T) {
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := t.TempDir()
	gitFixture(t, root)
	writeFixture(t, root, ".gitignore", "ignored.yml\n")
	writeFixture(t, root, "ci.yml", "on: push\n")
	if err := os.Symlink("missing.yml", filepath.Join(root, "ignored.yml")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	paths, err := Workflows(t.Context(), root, files.New(t.Context(), nil, nil))
	if err != nil || !slices.Equal(paths, []string{filepath.Join(root, "ci.yml")}) {
		t.Fatalf("ignored dangling file link affected discovery: %v, %v", paths, err)
	}
}

func TestRepositoryLinkedGitHubWorkflows(t *testing.T) {
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root, shared := t.TempDir(), t.TempDir()
	gitFixture(t, root)
	writeFixture(t, shared, "workflows/ci.yml", "on: push\n")
	writeFixture(t, shared, "actions/example/action.yml", "name: example\n")
	if err := os.Symlink(shared, filepath.Join(root, ".github")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	foreign := t.TempDir()
	gitFixture(t, foreign)
	writeFixture(t, foreign, "foreign.yml", "on: pull_request\n")
	if err := os.Symlink(filepath.Join(foreign, "foreign.yml"), filepath.Join(shared, "workflows", "foreign.yml")); err != nil {
		t.Fatal(err)
	}
	reader := files.New(t.Context(), nil, nil)
	want := []string{filepath.Join(root, ".github", "workflows", "ci.yml")}
	paths, err := Documents(t.Context(), root, reader, Discovery{})
	if err != nil || !slices.Equal(paths, want) {
		t.Fatalf("repository: %v, %v; want %v", paths, err, want)
	}
	writeFixture(t, root, ".gitignore", ".github\n")
	paths, err = Documents(t.Context(), root, reader, Discovery{})
	if err != nil || len(paths) != 0 {
		t.Fatalf("ignored link: %v, %v", paths, err)
	}
	paths, err = Documents(t.Context(), root, reader, Discovery{NoIgnore: true})
	if err != nil || !slices.Equal(paths, want) {
		t.Fatalf("no ignore: %v, %v; want %v", paths, err, want)
	}
	gitFixture(t, shared)
	writeFixture(t, root, "action.yml", "name: local\n")
	paths, err = Documents(t.Context(), root, reader, Discovery{NoIgnore: true})
	if err != nil || !slices.Equal(paths, []string{filepath.Join(root, "action.yml")}) {
		t.Fatalf("want only the local action: %v, %v", paths, err)
	}
}

func TestLinkedWorkflowVerifiesOpenDirectory(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	writeFixture(t, repo, ".git", "gitdir: elsewhere\n")
	writeFixture(t, repo, "ci/workflows/ci.yml", "on: push\n")
	if err := os.Symlink("ci", filepath.Join(repo, ".github")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	links := make(map[string]LinkedWorkflow)
	paths, err := Documents(t.Context(), repo, files.New(t.Context(), nil, nil), Discovery{NoIgnore: true, LinkedWorkflows: links})
	if err != nil || len(paths) != 1 {
		t.Fatalf("selection: %v, %v", paths, err)
	}
	link := links[paths[0]]
	other := t.TempDir()
	// Keep the file identity identical. The handle still has to refer to the
	// selected parent, even if the original path has already been restored.
	if err := os.Link(link.Target, filepath.Join(other, "ci.yml")); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	dir, err := os.OpenRoot(other)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := link.VerifyDestination(dir); err == nil {
		t.Fatal("accepted a different directory containing the same file")
	}
}

type foreignWorkflowProbe struct {
	files.DiskFilesystem
	probed bool
}

func (f *foreignWorkflowProbe) Lstat(path string) (os.FileInfo, error) {
	if filepath.Base(path) == "workflows" {
		f.probed = true
		return nil, os.ErrPermission
	}
	return f.DiskFilesystem.Lstat(path)
}

func TestForeignGitHubSkippedBeforeProbingChildren(t *testing.T) {
	t.Parallel()
	root, other := t.TempDir(), t.TempDir()
	writeFixture(t, root, ".git", "gitdir: elsewhere\n")
	writeFixture(t, other, ".git", "gitdir: elsewhere\n")
	writeFixture(t, root, "action.yml", "name: local\n")
	if err := os.Symlink(other, filepath.Join(root, ".github")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	disk := &foreignWorkflowProbe{}
	paths, err := Documents(t.Context(), root, files.NewFilesystem(t.Context(), disk, nil), Discovery{NoIgnore: true})
	if err != nil || disk.probed || !slices.Equal(paths, []string{filepath.Join(root, "action.yml")}) {
		t.Fatalf("foreign child probed=%v, paths=%v, error=%v", disk.probed, paths, err)
	}
}
