package cli_test

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/severity"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

func TestStrictCheckReportsIgnoredEntryPointsAsBuildOutputInformation(t *testing.T) {
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	for _, tc := range []struct {
		name       string
		extra      map[string]string
		wantStatus int
		want       []string
	}{
		{
			"build output only", nil, 0,
			[]string{"info action.yml dist/main.mjs", "info action.yml dist/post.mjs"},
		},
		{
			"build output beside a mistyped entry point",
			map[string]string{"typo/action.yml": "name: Typo\ndescription: Typo\nruns:\n  using: node24\n  main: lib/mian.mjs\n"},
			1,
			[]string{"error typo/action.yml lib/mian.mjs", "info action.yml dist/main.mjs", "info action.yml dist/post.mjs"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			gitRepository(t, dir)
			t.Chdir(dir)
			sources := map[string]string{
				".gitignore":               "dist/\n",
				"action.yml":               "name: Setup Zig Compiler\ndescription: Install Zig\nruns:\n  using: node24\n  main: dist/main.mjs\n  post: dist/post.mjs\n",
				".github/workflows/ci.yml": "on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: ./\n",
			}
			maps.Copy(sources, tc.extra)
			for name, content := range sources {
				path := filepath.FromSlash(name)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got := testRunCommand("", "check", "--strict", "--json", "--no-config")
			var result report.CheckResult
			if err := json.Unmarshal([]byte(got.Stdout), &result); err != nil {
				t.Fatalf("invalid JSON: %v; output=%+v", err, got)
			}
			var findings []string
			for _, diagnostic := range result.Diagnostics {
				if diagnostic.Rule != "missing-file" {
					t.Errorf("unexpected diagnostic %s: %s", diagnostic.Rule, diagnostic.Message)
					continue
				}
				quoted, err := strconv.QuotedPrefix(strings.TrimPrefix(diagnostic.Message, "file "))
				if err != nil {
					t.Fatalf("missing-file message names no file: %s", diagnostic.Message)
				}
				file, err := strconv.Unquote(quoted)
				if err != nil {
					t.Fatal(err)
				}
				findings = append(findings, string(diagnostic.Severity.Effective())+" "+filepath.ToSlash(diagnostic.Path)+" "+filepath.ToSlash(file))
				if diagnostic.Severity == severity.Info && !strings.Contains(diagnostic.Message, "is build output") {
					t.Errorf("information finding lacks the build output explanation: %s", diagnostic.Message)
				}
			}
			slices.Sort(findings)
			if got.Status != tc.wantStatus || !slices.Equal(findings, tc.want) {
				t.Fatalf("status %d, findings %q; want status %d, findings %q; stderr=%s", got.Status, findings, tc.wantStatus, tc.want, got.Stderr)
			}
		})
	}
}
