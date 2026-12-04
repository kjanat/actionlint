package cli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/model/applicability"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/edits"
)

func TestSkippedFixReasons(t *testing.T) {
	t.Parallel()
	position := func(line, column int) sourcetext.Position { return sourcetext.Position{Line: line, Column: column} }
	const remote = "https://github.com/owner/action/blob/v1/action.yml"
	root := t.TempDir()
	file := filepath.Join(root, "dir", "my file.yml")
	display := filepath.Join("dir", "my file.yml")
	var b strings.Builder
	writeSkippedFixes(&b, root, []edits.Skipped{
		{
			Rule: "rule", Path: "ci.yml", Start: position(2, 3), Reason: edits.SkipRemoteSource, Applicability: applicability.Safe, Description: "Rename the input",
			Edits: []results.Edit{{Path: remote, Start: position(4, 5), End: position(4, 9), Replacement: "new\n"}},
		},
		{
			Rule: "rule", Code: "code", Path: file, Start: position(1, 1), Reason: edits.SkipReviewRequired, Applicability: applicability.Unsafe, Description: "Delete the key",
			Edits: []results.Edit{{Path: file, Start: position(1, 1), End: position(2, 1)}},
		},
	})
	want := "Skipped 2 fixes:\n" +
		"  ci.yml:2:3 rule: Rename the input\n" +
		"    replace " + remote + ":4:5-4:9 with \"new\\n\"\n" +
		"    reason: the fix edits a remote source\n" +
		"  " + display + ":1:1 rule/code: Delete the key\n" +
		"    replace 1:1-2:1 with \"\"\n" +
		"    reason: the fix is unsafe and needs review\n" +
		"    preview: actionlint fix --diff --include-suggested '" + display + "'\n" +
		"    apply: actionlint fix --include-suggested '" + display + "'\n"
	if b.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", b.String(), want)
	}
}

func TestFixHelpShowsFixControlsAndExitStatus(t *testing.T) {
	t.Parallel()
	help := func(args ...string) string {
		var out, log bytes.Buffer
		if status := (&Command{Stdout: &out, Stderr: &log}).MainContext(t.Context(), append([]string{"actionlint"}, args...)); status != 0 {
			t.Fatalf("%v: status=%d", args, status)
		}
		return out.String() + log.String()
	}
	fix := help("fix", "--help", "--color=never")
	for _, want := range []string{
		"\nFixes:\n      --diff                Print edits as a unified diff and write no files\n      --include-suggested   Include fixes that need review\n",
		"\nExamples:\n  actionlint fix ",
		"actionlint fix --diff --json ",
		"\n  0  No findings remain   1  Findings remain   2  Invalid arguments   3  Could not complete\n",
	} {
		if !strings.Contains(fix, want) {
			t.Fatalf("fix help lacks %q:\n%s", want, fix)
		}
	}
	if strings.Contains(fix, "--apply") {
		t.Fatalf("fix help lists the deprecated --apply:\n%s", fix)
	}
	if check := help("check", "--help", "--color=never"); !strings.Contains(check, "\n  0  No findings   1  Findings   2  Invalid arguments   3  Could not complete\n") || strings.Contains(check, "\nFixes:") {
		t.Fatalf("check help:\n%s", check)
	}
	var description commandDescription
	if err := json.Unmarshal([]byte(help("fix", "--help", "--json")), &description); err != nil || description.ExitCodes[0] != "no findings remain" || description.ExitCodes[1] != "findings remain" {
		t.Fatalf("fix help JSON: %+v err=%v", description.ExitCodes, err)
	}
}
