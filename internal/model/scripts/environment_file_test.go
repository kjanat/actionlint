package scripts_test

import (
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/scripts"
)

func TestEnvironmentFileNames(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, shell, text string
		want              []string
	}{
		{"append", "bash", `echo "VERSION=1" >> "$GITHUB_ENV"`, []string{"VERSION"}},
		{"unquoted", "sh", `echo VERSION=1 >> $GITHUB_ENV`, []string{"VERSION"}},
		{"custom options", "bash -e {0}", `echo 'VERSION=1' >> "${GITHUB_ENV}"`, []string{"VERSION"}},
		{"expression value", "bash", `echo "VERSION=${{ inputs.version }}" >> "$GITHUB_ENV"`, []string{"VERSION"}},
		{"group", "bash", "{\n  echo 'A=1'\n  echo 'B<<END'\n  echo END\n} >> \"$GITHUB_ENV\"", []string{"A", "B"}},
		{"here-document", "bash", "cat >> \"$GITHUB_ENV\" <<END\nA=1\nB=2\nEND", []string{"A", "B"}},
		{"tee", "bash", `echo VERSION=1 | tee -a "$GITHUB_ENV"`, []string{"VERSION"}},
		{"nested", "bash", `if true; then echo VERSION=1 >> "$GITHUB_ENV"; fi`, []string{"VERSION"}},
		{"other statements", "bash", "LOCAL=1\necho VERSION=1 >> \"$GITHUB_ENV\"\necho OUT=1 >> \"$GITHUB_OUTPUT\"", []string{"VERSION"}},
		{"pipe to another command", "bash", `echo VERSION=1 | grep "$GITHUB_REF"; cat "$GITHUB_ENV"`, nil},
		{"pipe to a group", "bash", `echo VERSION=1 | { cat; }; cat "$GITHUB_ENV"`, nil},
		{"read only", "bash", `cat "$GITHUB_ENV"; VERSION=1`, nil},
		{"no environment file", "bash", `echo VERSION=1 >> "$GITHUB_OUTPUT"`, nil},
		{"PowerShell", "pwsh", "$version = 1\n\"VERSION=$version\" >> $env:GITHUB_ENV\n", []string{"VERSION"}},
		{"unparsed Bash", "bash", "if\necho VERSION=1 >> \"$GITHUB_ENV\"", []string{"VERSION"}},
		{"unknown shell", "", "echo VERSION=1 >> \"$GITHUB_ENV\"\nOTHER=1", []string{"VERSION"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := scripts.EnvironmentFileNames(tc.text, tc.shell); !slices.Equal(got, tc.want) {
				t.Fatalf("names=%q, want %q", got, tc.want)
			}
		})
	}
}
