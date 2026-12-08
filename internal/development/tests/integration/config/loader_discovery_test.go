package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"github.com/google/go-cmp/cmp"
)

func repositoryConfigDirectory(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	github := filepath.Join(root, ".github")
	if err := os.Mkdir(github, 0o755); err != nil {
		t.Fatal(err)
	}
	return root, github
}

func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

func loadedVariableNames(t *testing.T, root string) (string, []string) {
	t.Helper()
	loaded, path, err := checking.ConfigurationRules().LoadRepository(root, os.ReadFile)
	if err != nil {
		t.Fatal(err)
	}
	if loaded == nil {
		return path, nil
	}
	return path, configuration.VariableNames(loaded.Config.Facts())
}

func TestLoadRepositoryIgnoresLaterCandidates(t *testing.T) {
	t.Parallel()
	root, github := repositoryConfigDirectory(t)
	want := writeConfig(t, github, "actionlint.yaml", "config-variables: [YAML]\n")
	writeConfig(t, github, "actionlint.toml", "config-variables = [\n")
	path, names := loadedVariableNames(t, root)
	if path != want || !cmp.Equal(names, []string{"YAML"}) {
		t.Fatalf("path=%q variables=%v, want %q with [YAML]", path, names, want)
	}
}

func TestLoadRepositoryStopsAtInvalidFirstCandidate(t *testing.T) {
	t.Parallel()
	root, github := repositoryConfigDirectory(t)
	invalid := writeConfig(t, github, "actionlint.yaml", "config-variables: [\n")
	writeConfig(t, github, "actionlint.toml", "config-variables = [\"TOML\"]\n")
	loaded, path, err := checking.ConfigurationRules().LoadRepository(root, os.ReadFile)
	if err == nil || loaded != nil || path != "" || !strings.Contains(err.Error(), strconv.Quote(invalid)) {
		t.Fatalf("loaded=%v path=%q error=%v, want an error naming %q", loaded, path, err, invalid)
	}
}

func TestLoadRepositoryStopsAtDirectoryCandidate(t *testing.T) {
	t.Parallel()
	root, github := repositoryConfigDirectory(t)
	directory := filepath.Join(github, "actionlint.yaml")
	if err := os.Mkdir(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	writeConfig(t, github, "actionlint.toml", "config-variables = [\"TOML\"]\n")
	loaded, path, err := checking.ConfigurationRules().LoadRepository(root, os.ReadFile)
	if err == nil || loaded != nil || path != "" || !strings.Contains(err.Error(), strconv.Quote(directory)) {
		t.Fatalf("loaded=%v path=%q error=%v, want an error naming %q", loaded, path, err, directory)
	}
}

func TestLoadRepositoryStopsAtUnreadableCandidate(t *testing.T) {
	t.Parallel()
	root, github := repositoryConfigDirectory(t)
	unreadable := writeConfig(t, github, "actionlint.yaml", "config-variables: [YAML]\n")
	writeConfig(t, github, "actionlint.toml", "config-variables = [\"TOML\"]\n")
	if err := os.Chmod(unreadable, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(unreadable, 0o644); err != nil {
			t.Error(err)
		}
	})
	if file, err := os.Open(unreadable); err == nil {
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		t.Skip("file permissions do not restrict reads for this user or platform")
	}
	loaded, path, err := checking.ConfigurationRules().LoadRepository(root, os.ReadFile)
	if !errors.Is(err, os.ErrPermission) || loaded != nil || path != "" || !strings.Contains(err.Error(), strconv.Quote(unreadable)) {
		t.Fatalf("loaded=%v path=%q error=%v, want a permission error naming %q", loaded, path, err, unreadable)
	}
}

func TestLoadRepositorySkipsDanglingSymlink(t *testing.T) {
	t.Parallel()
	root, github := repositoryConfigDirectory(t)
	symlinkOrSkip(t, filepath.Join(root, "missing.yaml"), filepath.Join(github, "actionlint.yaml"))
	want := writeConfig(t, github, "actionlint.toml", "config-variables = [\"TOML\"]\n")
	path, names := loadedVariableNames(t, root)
	if path != want || !cmp.Equal(names, []string{"TOML"}) {
		t.Fatalf("path=%q variables=%v, want %q with [TOML]", path, names, want)
	}
}

func TestLoadRepositoryFollowsSymlinkedConfig(t *testing.T) {
	t.Parallel()
	root, github := repositoryConfigDirectory(t)
	shared := t.TempDir()
	target := writeConfig(t, shared, "leaf.yaml", "extends: [base.yaml]\n")
	writeConfig(t, shared, "base.yaml", "config-variables: [BESIDE_TARGET]\n")
	writeConfig(t, github, "base.yaml", "config-variables: [BESIDE_LINK]\n")
	link := filepath.Join(github, "actionlint.yaml")
	symlinkOrSkip(t, target, link)
	path, names := loadedVariableNames(t, root)
	if path != link || !cmp.Equal(names, []string{"BESIDE_LINK"}) {
		t.Fatalf("path=%q variables=%v, want %q with [BESIDE_LINK]", path, names, link)
	}
}

func TestLoadRepositoryFileNameCase(t *testing.T) {
	t.Parallel()
	root, github := repositoryConfigDirectory(t)
	writeConfig(t, github, "ActionLint.YAML", "config-variables: [MIXED_CASE]\n")
	_, err := os.Stat(filepath.Join(github, "actionlint.yaml"))
	caseInsensitive := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	path, names := loadedVariableNames(t, root)
	if caseInsensitive {
		if want := filepath.Join(github, "actionlint.yaml"); path != want || !cmp.Equal(names, []string{"MIXED_CASE"}) {
			t.Fatalf("case-insensitive file system: path=%q variables=%v, want %q with [MIXED_CASE]", path, names, want)
		}
		return
	}
	if path != "" || names != nil {
		t.Fatalf("case-sensitive file system: path=%q variables=%v, want no configuration", path, names)
	}
}
