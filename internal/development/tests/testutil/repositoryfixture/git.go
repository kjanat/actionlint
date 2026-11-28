package repositoryfixture

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// CountGitFileQueries records Git ls-files calls for the lifetime of the test.
func CountGitFileQueries(t *testing.T) func() int {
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
	const shim = `#!/bin/sh
if [ "$5" = ls-files ]; then
	printf 'ls-files\n' >> "$ACTIONLINT_TEST_GIT_FILE_LOG" || exit 1
fi
exec "$ACTIONLINT_TEST_REAL_GIT" "$@"
`
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(shim), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ACTIONLINT_TEST_REAL_GIT", git)
	t.Setenv("ACTIONLINT_TEST_GIT_FILE_LOG", log)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() int {
		t.Helper()
		content, err := os.ReadFile(log)
		if errors.Is(err, os.ErrNotExist) {
			return 0
		}
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(content), "\n")
	}
}
