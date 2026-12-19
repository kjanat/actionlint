package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/input/configuration"
)

func TestProjectDiscoveryStopsWithSessionContext(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeShellcheckFixture(t, root, ".git", "gitdir: elsewhere\n")
	writeShellcheckFixture(t, root, ".github/actionlint.yaml", "{}\n")
	ctx, cancel := context.WithCancel(t.Context())
	session, err := New(ctx, Options{WorkingDir: root})
	if err != nil {
		t.Fatal(err)
	}
	if project, err := session.ProjectAt(root); err != nil || project == nil {
		t.Fatalf("initial discovery = %v, %v", project, err)
	}
	cancel()
	if _, err := session.ProjectAt(root); !errors.Is(err, context.Canceled) {
		t.Fatalf("cached discovery after cancellation = %v", err)
	}
}

func TestSelectionPreparesSourcesWithoutParsing(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeShellcheckFixture(t, root, ".git", "gitdir: elsewhere\n")
	writeShellcheckFixture(t, root, ".github/actionlint.yaml", "files: {excludes: ['excluded.yml']}\n")
	var reads []string
	session, err := New(t.Context(), Options{WorkingDir: root, ReadFile: func(path string) ([]byte, error) {
		reads = append(reads, path)
		if filepath.Base(path) == "broken.yml" {
			return []byte("[invalid yaml"), nil
		}
		if filepath.Base(path) == "excluded.yml" {
			t.Fatal("excluded input was read")
		}
		return os.ReadFile(path)
	}})
	if err != nil {
		t.Fatal(err)
	}
	selected, err := session.SelectedFiles(FileSelection{Files: []File{{Path: filepath.Join(root, "excluded.yml")}, {Path: filepath.Join(root, "broken.yml")}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(selected.Sources) != 1 || selected.Sources[0].Path != "broken.yml" || string(selected.Sources[0].Content) != "[invalid yaml" {
		t.Fatalf("selection=%+v", selected)
	}
	if len(selected.Configurations) != 1 || selected.Configurations[0].Project != root {
		t.Fatalf("configurations=%+v", selected.Configurations)
	}
	for _, path := range []string{filepath.Join(root, "broken.yml"), filepath.Join(root, ".github/actionlint.yaml")} {
		if !slices.Contains(selected.Inputs, path) {
			t.Errorf("input %q missing from selected config: %v", path, selected.Inputs)
		}
	}
	if !slices.Contains(reads, filepath.Join(root, "broken.yml")) {
		t.Fatal("selected source was not read")
	}
}

func TestSelectionProvenanceDoesNotLeakAcrossBatches(t *testing.T) {
	t.Parallel()
	session, err := New(t.Context(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	roots := []string{t.TempDir(), t.TempDir()}
	for _, root := range roots {
		writeShellcheckFixture(t, root, ".git", "gitdir: elsewhere\n")
		writeShellcheckFixture(t, root, ".github/actionlint.yaml", "config-variables: [LOCAL]\n")
		writeShellcheckFixture(t, root, "workflow.yml", "[not parsed here")
		selected, err := session.Files([]string{filepath.Join(root, "workflow.yml")}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(selected.Configurations) != 1 || selected.Configurations[0].Project != root {
			t.Fatalf("configurations=%+v", selected.Configurations)
		}
		for _, path := range selected.Inputs {
			if !strings.HasPrefix(path, root+string(filepath.Separator)) {
				t.Errorf("previous batch input leaked: %s", path)
			}
		}
	}
}

func TestNamedContentTracksPathRelativeToWorkingDirectory(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	session, err := New(t.Context(), Options{WorkingDir: root, SkipProjectConfig: true})
	if err != nil {
		t.Fatal(err)
	}
	selected, err := session.Content("named-input.yml", []byte("on: push"), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if selected.Sources[0].Path != "named-input.yml" {
		t.Fatalf("display path=%q", selected.Sources[0].Path)
	}
	if !slices.Equal(selected.Inputs, []string{filepath.Join(root, "named-input.yml")}) {
		t.Fatalf("inputs=%v", selected.Inputs)
	}
}

func TestOptionsConfigReplacesRepositoryConfiguration(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeShellcheckFixture(t, root, ".git", "gitdir: elsewhere\n")
	writeShellcheckFixture(t, root, ".github/actionlint.yaml", "files: {excludes: ['workflow.yml']}\n")
	config := &configuration.Config{}
	session, err := New(t.Context(), Options{WorkingDir: root, Config: config})
	if err != nil {
		t.Fatal(err)
	}
	selected, err := session.Content(filepath.Join(root, "workflow.yml"), []byte("on: push"), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := selected.Sources[0].Config; got != config {
		t.Fatalf("source config=%p, want the Options.Config %p", got, config)
	}
	if _, err := New(t.Context(), Options{WorkingDir: root, Config: config, ConfigFile: "actionlint.yaml"}); err == nil {
		t.Fatal("Config together with ConfigFile was accepted")
	}
}

func TestLinkedWorkflowKeepsSelectingRepository(t *testing.T) {
	t.Parallel()
	root, shared, foreign := t.TempDir(), t.TempDir(), t.TempDir()
	writeShellcheckFixture(t, root, ".git", "gitdir: elsewhere\n")
	writeShellcheckFixture(t, foreign, ".git", "gitdir: elsewhere\n")
	writeShellcheckFixture(t, shared, "workflows/ci.yml", "on: push\n")
	writeShellcheckFixture(t, foreign, "workflows/ci.yml", "on: pull_request\n")
	link := filepath.Join(root, ".github")
	if err := os.Symlink(shared, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	found, err := FindRepositoryFiles(t.Context(), root, true)
	if err != nil || len(found.Files) != 1 {
		t.Fatalf("selection: %+v, %v", found.Files, err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(foreign, link); err != nil {
		t.Fatal(err)
	}
	session, err := New(t.Context(), Options{WorkingDir: root, SkipProjectConfig: true})
	if err != nil {
		t.Fatal(err)
	}
	selected, err := session.SelectedFiles(found, nil)
	if err != nil {
		t.Fatal(err)
	}
	physical, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(selected.Sources) != 1 || string(selected.Sources[0].Content) != "on: push\n" || selected.Sources[0].Project.RootDir() != physical {
		t.Fatalf("workflow or repository changed: %+v", selected.Sources)
	}
	original := filepath.Join(shared, "workflows", "ci.yml")
	if err := os.Rename(original, original+".old"); err != nil {
		t.Fatal(err)
	}
	writeShellcheckFixture(t, shared, "workflows/ci.yml", "on: pull_request\n")
	if _, err := session.SelectedFiles(found, nil); err == nil {
		t.Fatal("read replacement file")
	}
}

func TestLinkedWorkflowUsesLogicalPathForFiltersAndOverlays(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeShellcheckFixture(t, root, ".git", "gitdir: elsewhere\n")
	writeShellcheckFixture(t, root, "ci/actionlint.yaml", "files: {includes: ['.github/workflows/**']}\n")
	writeShellcheckFixture(t, root, "ci/workflows/ci.yml", "on: push\n")
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink("ci", filepath.Join(root, ".github")); err != nil {
		t.Fatal(err)
	}
	found, err := FindRepositoryFiles(t.Context(), alias, true)
	if err != nil || len(found.Files) != 1 {
		t.Fatalf("selection: %+v, %v", found.Files, err)
	}
	logical := filepath.Join(alias, ".github", "workflows", "ci.yml")
	const overlay = "on: pull_request\n"
	session, err := New(t.Context(), Options{WorkingDir: alias, ReadFile: func(path string) ([]byte, error) {
		if path == logical {
			return []byte(overlay), nil
		}
		return os.ReadFile(path)
	}})
	if err != nil {
		t.Fatal(err)
	}
	selected, err := session.SelectedFiles(found, nil)
	if err != nil || len(selected.Sources) != 1 || string(selected.Sources[0].Content) != overlay {
		t.Fatalf("overlay: %+v, %v", selected, err)
	}
	original := filepath.Join(root, "ci", "workflows", "ci.yml")
	if err := os.Rename(original, original+".old"); err != nil {
		t.Fatal(err)
	}
	writeShellcheckFixture(t, root, "ci/workflows/ci.yml", "on: workflow_dispatch\n")
	if _, err := session.SelectedFiles(found, nil); err == nil {
		t.Fatal("accepted a replacement through a custom reader")
	}
}
