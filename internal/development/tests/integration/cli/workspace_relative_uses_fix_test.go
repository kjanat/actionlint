package cli_test

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspaceRelativeUsesFixKeepsTheWorkflowValid(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, directory, wantUses string
	}{
		{"plain directory", "packages/acme/build", "$/packages/acme/build"},
		{"directory with an at sign", "packages/@acme/build", "./packages/@acme/build"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for _, directory := range []string{".git", ".github/workflows", tc.directory} {
				if err := os.MkdirAll(filepath.Join(dir, directory), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			action := "name: build\ndescription: build\nruns:\n  using: composite\n  steps:\n    - run: echo\n      shell: bash\n"
			if err := os.WriteFile(filepath.Join(dir, tc.directory, "action.yml"), []byte(action), 0o600); err != nil {
				t.Fatal(err)
			}
			workflow := func(uses string) string {
				return "on: push\npermissions: {}\njobs:\n  build:\n    runs-on: self-hosted\n    steps:\n      - uses: " + uses + "\n"
			}
			path := filepath.Join(dir, ".github", "workflows", "build.yml")
			if err := os.WriteFile(path, []byte(workflow("./"+tc.directory)), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := testRunCommand("", "--offline", path); got.Status != 0 {
				t.Fatalf("check before the fix: %+v", got)
			}
			if got := testRunCommand("", "fix", "--offline", "--include-suggested", "--quiet", path); got.Status != 0 {
				t.Fatalf("fix: %+v", got)
			}
			written, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(written) != workflow(tc.wantUses) {
				t.Fatalf("fixed workflow:\n%s\nwant:\n%s", written, workflow(tc.wantUses))
			}
			if got := testRunCommand("", "--offline", path); got.Status != 0 {
				t.Fatalf("check after the fix: %+v", got)
			}
		})
	}
}
