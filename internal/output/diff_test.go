package output

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/integrations/gitcommand"
)

func numberedLines(first, last int) string {
	var b strings.Builder
	for i := first; i <= last; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	return b.String()
}

func TestWriteUnifiedDiff(t *testing.T) {
	t.Parallel()
	ten := numberedLines(1, 10)
	for _, tc := range []struct {
		name, before, after, want string
	}{
		{"identical", ten, ten, ""},
		{
			"one replaced line", ten, strings.Replace(ten, "line 5\n", "line five\n", 1),
			"--- a/f\n+++ b/f\n@@ -2,7 +2,7 @@\n line 2\n line 3\n line 4\n-line 5\n+line five\n line 6\n line 7\n line 8\n",
		},
		{
			"insertion at start", "a\nb\n", "new\na\nb\n",
			"--- a/f\n+++ b/f\n@@ -1,2 +1,3 @@\n+new\n a\n b\n",
		},
		{
			"deletion of the only line", "a\n", "",
			"--- a/f\n+++ b/f\n@@ -1 +0,0 @@\n-a\n",
		},
		{
			"missing final newline", "a\nb", "a\nc\n",
			"--- a/f\n+++ b/f\n@@ -1,2 +1,2 @@\n a\n-b\n\\ No newline at end of file\n+c\n",
		},
		{
			"changes seven lines apart", numberedLines(1, 20), strings.NewReplacer("line 3\n", "", "line 11\n", "").Replace(numberedLines(1, 20)),
			"--- a/f\n+++ b/f\n@@ -1,6 +1,5 @@\n line 1\n line 2\n-line 3\n line 4\n line 5\n line 6\n@@ -8,7 +7,6 @@\n line 8\n line 9\n line 10\n-line 11\n line 12\n line 13\n line 14\n",
		},
		{
			"changes six lines apart share a hunk", numberedLines(1, 20), strings.NewReplacer("line 3\n", "", "line 10\n", "").Replace(numberedLines(1, 20)),
			"--- a/f\n+++ b/f\n@@ -1,13 +1,11 @@\n line 1\n line 2\n-line 3\n line 4\n line 5\n line 6\n line 7\n line 8\n line 9\n-line 10\n line 11\n line 12\n line 13\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var got strings.Builder
			if err := WriteUnifiedDiff(&got, "a/f", "b/f", tc.before, tc.after); err != nil {
				t.Fatal(err)
			}
			if got.String() != tc.want {
				t.Fatalf("got:\n%s\nwant:\n%s", got.String(), tc.want)
			}
		})
	}
}

func TestUnifiedDiffAppliesWithGit(t *testing.T) {
	t.Parallel()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	base := numberedLines(1, 40)
	for _, tc := range []struct{ name, before, after string }{
		{"scattered edits", base, strings.NewReplacer("line 2\n", "two\n", "line 17\n", "", "line 30\n", "line 30\nextra\n", "line 40\n", "forty").Replace(base)},
		{"rewrite", "a\nb\nc\n", "x\ny\n"},
		{"append to empty", "", "first\nsecond\n"},
		{"repeated lines", "x\nx\ny\nx\nx\n", "x\ny\nx\ny\nx\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			path := filepath.Join(dir, "f")
			if err := os.WriteFile(path, []byte(tc.before), 0o600); err != nil {
				t.Fatal(err)
			}
			var patch strings.Builder
			if err := WriteUnifiedDiff(&patch, "a/f", "b/f", tc.before, tc.after); err != nil {
				t.Fatal(err)
			}
			apply := gitcommand.Command(t.Context(), git, dir, "-c", "core.autocrlf=false", "apply", "-")
			apply.Stdin = strings.NewReader(patch.String())
			if output, err := apply.CombinedOutput(); err != nil {
				t.Fatalf("git apply: %v\n%s\npatch:\n%s", err, output, patch.String())
			}
			got, err := os.ReadFile(path)
			if err != nil || string(got) != tc.after {
				t.Fatalf("applied %q, want %q (%v)\npatch:\n%s", got, tc.after, err, patch.String())
			}
		})
	}
}
