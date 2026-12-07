package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFixTrailingZeroFloats(t *testing.T) {
	t.Parallel()
	fixtures := filepath.Join("internal", "development", "tests", "integration", "cli", "testdata", "numeric-values")
	for _, name := range []string{"fix", "fix-compact"} {
		before, err := os.ReadFile(filepath.Join(fixtures, name+".yml"))
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(filepath.Join(fixtures, name+"-applied.yml"))
		if err != nil {
			t.Fatal(err)
		}
		for _, ending := range []string{"\n", "\r\n"} {
			t.Run(name+strings.ReplaceAll(ending, "\r", "\\r"), func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				config := filepath.Join(dir, "only.yml")
				if err := os.WriteFile(config, []byte("lint: { rules: { preset: none, correctness: { numeric-values: on } } }\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(dir, "workflow.yml")
				if err := os.WriteFile(path, []byte(strings.ReplaceAll(string(before), "\n", ending)), 0o600); err != nil {
					t.Fatal(err)
				}
				args := []string{"fix", "--config", config, "--include-suggested", path}
				if got := testRunCommand("", append(args, "--quiet")...); got.Status != 0 {
					t.Fatalf("fix: %+v", got)
				}
				written, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if expected := strings.ReplaceAll(string(want), "\n", ending); string(written) != expected {
					t.Fatalf("fixed source:\n%q\nwant:\n%q", written, expected)
				}
				if plan, got := previewFix(t, args...); got.Status != 0 || len(plan.Changes) != 0 {
					t.Fatalf("second application changed the source: %+v; plan=%+v", got, plan)
				}
			})
		}
	}
}
