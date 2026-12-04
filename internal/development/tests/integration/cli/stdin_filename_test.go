package cli_test

import (
	"bytes"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/cli"
)

func TestStdinFilenameRequiresStdinInput(t *testing.T) {
	t.Chdir(t.TempDir())
	const validAction = "name: From stdin\ndescription: Valid action\nruns:\n  using: composite\n  steps:\n    - shell: bash\n      run: echo stdin\n"
	for _, tc := range []struct {
		name   string
		args   []string
		status int
		stderr string
	}{
		{"check without inputs", []string{"check", "--stdin-filename", "action.yml"}, 2, "--stdin-filename names stdin input; add - to read stdin: actionlint check --stdin-filename action.yml -\n"},
		{"check with a file", []string{"check", "--stdin-filename", "action.yml", "other.yml"}, 2, "add - to read stdin: actionlint check --stdin-filename action.yml -\n"},
		{"root flag before check", []string{"--stdin-filename", "action.yml", "check"}, 2, "add - to read stdin: actionlint check --stdin-filename action.yml -\n"},
		{"legacy", []string{"--stdin-filename", "my action's.yml"}, 2, `add - to read stdin: actionlint --stdin-filename 'my action'\''s.yml' -` + "\n"},
		{"fix", []string{"fix", "--stdin-filename", "action.yml", "action.yml"}, 2, "fix edits files; remove --stdin-filename\n"},
		{"pre-commit", []string{"pre-commit", "--stdin-filename", "action.yml"}, 2, "pre-commit checks the repository; remove --stdin-filename\n"},
		{"check with stdin", []string{"check", "--stdin-filename", "action.yml", "-"}, 0, ""},
		{"legacy with stdin", []string{"--stdin-filename", "action.yml", "-"}, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			args := append([]string{"actionlint"}, tc.args...)
			args = append(args, "--no-config", "--no-tools", "--offline", "--summary=false")
			status := (&cli.Command{Stdin: strings.NewReader(validAction), Stdout: &stdout, Stderr: &stderr}).MainContext(t.Context(), args)
			if status != tc.status || !strings.HasSuffix(stderr.String(), tc.stderr) {
				t.Fatalf("status=%d, want %d\nstderr=%q, want suffix %q\nstdout=%q", status, tc.status, stderr.String(), tc.stderr, stdout.String())
			}
			if tc.status == 2 && stdout.Len() != 0 {
				t.Fatalf("rejected invocation wrote stdout %q", stdout.String())
			}
		})
	}
}
