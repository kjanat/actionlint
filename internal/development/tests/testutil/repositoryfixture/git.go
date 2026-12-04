package repositoryfixture

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/files"
)

// NewGitFileListingQueryCounter returns a PATH value that routes Git through
// a shim recording ls-files calls. The caller applies it with t.Setenv.
func NewGitFileListingQueryCounter(t *testing.T) (pathWithGitShim string, countGitFileListingQueries func() int) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the Git shim requires a POSIX shell")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "ls-files.log")
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'" }
	shim := fmt.Sprintf(`#!/bin/sh
if [ "$5" = ls-files ]; then
	printf 'ls-files\n' >> %s || exit 1
fi
exec %s "$@"
`, quote(log), quote(git))
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(shim), 0o700); err != nil {
		t.Fatal(err)
	}
	reader := files.New(t.Context(), nil, nil)
	return dir + string(os.PathListSeparator) + os.Getenv("PATH"), func() int {
		t.Helper()
		content, err := reader.ReadFile(log)
		if errors.Is(err, os.ErrNotExist) {
			return 0
		}
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(content), "\n")
	}
}
