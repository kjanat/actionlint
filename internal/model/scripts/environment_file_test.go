package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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
		{"PowerShell pipeline", "pwsh", "Write-Output 'A=1' | Out-File -FilePath $env:GITHUB_ENV -Append\n\"B=$(Get-Date)\" | Out-File $env:GITHUB_ENV -Append\n", []string{"A", "B"}},
		{"PowerShell multiline value", "pwsh", "\"A<<EOF\" >> $env:GITHUB_ENV\n\"VERSION=1\" >> $env:GITHUB_ENV\n\"EOF\" >> $env:GITHUB_ENV\n", []string{"A"}},
		{"PowerShell overwrite", "pwsh", "\"VERSION=1\" > $env:GITHUB_ENV\n\"OTHER=2\" > $env:GITHUB_ENV\n\"LAST=>>\" >> $env:GITHUB_ENV\n", []string{"OTHER", "LAST"}},
		{"PowerShell overwrite with a pipeline", "pwsh", "'A=1' >> $env:GITHUB_ENV\n'B=>>' | Out-File $env:GITHUB_ENV\n'C=1' | Add-Content $env:GITHUB_ENV\n'D=1' | Tee-Object -Append -FilePath $env:GITHUB_ENV\n", []string{"B", "C", "D"}},
		{"PowerShell overwrite with Tee-Object", "pwsh", "'A=1' >> $env:GITHUB_ENV\n'B=1' | Tee-Object $env:GITHUB_ENV\n", []string{"B"}},
		{"PowerShell overwrite with other text", "pwsh", "'A=1' >> $env:GITHUB_ENV\nSet-Content $env:GITHUB_ENV 'B=1'\n'C=1' >> $env:GITHUB_ENV\n", []string{"C"}},
		{"PowerShell append of other text", "pwsh", "'A<<EOF' >> $env:GITHUB_ENV\nGet-Date | Out-File $env:GITHUB_ENV -Append\n'EOF' >> $env:GITHUB_ENV\n", []string{"A"}},
		{"PowerShell writes on one line", "pwsh", "'A=1' >> $env:GITHUB_ENV; 'B=1' > $env:GITHUB_ENV\n'C=1' >> $env:GITHUB_ENV\n", []string{"C"}},
		{"PowerShell variable name", "pwsh", "\"$name=1\" >> $env:GITHUB_ENV\n\"${env:NAME}=1\" >> $env:GITHUB_ENV\n", nil},
		{"PowerShell copy of the file", "pwsh", "\"A=1\" >> \"$env:GITHUB_ENV.backup\"\n", nil},
		{"unparsed Bash", "bash", "if\necho VERSION=1 >> \"$GITHUB_ENV\"", nil},
		{"unknown shell", "", "echo VERSION=1 >> \"$GITHUB_ENV\"", nil},
		{"assignment inside a value", "bash", `echo "MESSAGE=Use VERSION=1" >> "$GITHUB_ENV"`, []string{"MESSAGE"}},
		{"assignment inside a multiline value", "bash", "{ echo 'NOTES<<EOF'; echo VERSION=1; echo EOF; echo LAST=1; } >> \"$GITHUB_ENV\"", []string{"NOTES", "LAST"}},
		{"multiline value in separate writes", "bash", "echo 'NOTES<<EOF' >> \"$GITHUB_ENV\"\necho VERSION=1 >> \"$GITHUB_ENV\"\necho EOF >> \"$GITHUB_ENV\"", []string{"NOTES"}},
		{"unknown output inside a value", "bash", "{ echo 'NOTES<<EOF'; git log; echo EOF; } >> \"$GITHUB_ENV\"", []string{"NOTES"}},
		{"unknown output between records", "bash", "{ generate; echo A=1; } >> \"$GITHUB_ENV\"", []string{"A"}},
		{"dynamic delimiter", "bash", "{ echo \"NOTES<<$EOF\"; echo VERSION=1; echo \"$EOF\"; } >> \"$GITHUB_ENV\"", []string{"NOTES"}},
		{"missing delimiter", "bash", "echo 'NOTES<<EOF' >> \"$GITHUB_ENV\"\necho VERSION=1 >> \"$GITHUB_ENV\"", nil},
		{"dynamic name", "bash", `echo "$key=1" >> "$GITHUB_ENV"; echo "A_${key}=1" >> "$GITHUB_ENV"; echo "${{ inputs.key }}=1" >> "$GITHUB_ENV"`, nil},
		{"printf escapes", "bash", `printf 'A=1\nVERSION=2\n' >> "$GITHUB_ENV"`, []string{"A", "VERSION"}},
		{"printf arguments", "bash", `printf '%s\n' A=1 "B=$b" >> "$GITHUB_ENV"`, []string{"A", "B"}},
		{"printf name and value", "bash", `printf -- '%s=%b%%\n' A '1\nB=2' >> "$GITHUB_ENV"`, []string{"A", "B"}},
		{"printf missing argument", "bash", `printf 'A=%s\n' >> "$GITHUB_ENV"`, []string{"A"}},
		{"printf to a variable", "bash", `{ printf -v line 'A=1'; printf; } >> "$GITHUB_ENV"`, nil},
		{"echo options", "bash", `echo -n A= >> "$GITHUB_ENV"; echo -e '1\nB=2' >> "$GITHUB_ENV"`, []string{"A", "B"}},
		{"echo without escapes", "bash", `echo 'A=1\nB=2' >> "$GITHUB_ENV"`, []string{"A"}},
		{"quoting", "bash", `echo $'A=1\nB=2' >> "$GITHUB_ENV"; echo C\=1 >> "$GITHUB_ENV"; echo "D=\"x\"" >> "$GITHUB_ENV"`, []string{"A", "B", "C", "D"}},
		{"indented here-document", "bash", "cat <<-'END' >> \"$GITHUB_ENV\"\n\tA=1\n\tEND\n", []string{"A"}},
		{"empty here-document", "bash", "cat >> \"$GITHUB_ENV\" <<END\nEND\n", nil},
		{"tee with a here-document", "bash", "tee -a \"$GITHUB_ENV\" > /dev/null <<END\nA=1\nEND\n", []string{"A"}},
		{"long option of GNU tee", "sh", `echo A=1 >> "$GITHUB_ENV"; echo B=1 | tee --append "$GITHUB_ENV"`, []string{"A", "B"}},
		{"overwritten file", "bash", `echo A=1 >> "$GITHUB_ENV"; echo B=1 > "$GITHUB_ENV"`, []string{"B"}},
		{"pipe to a command that reads the file", "bash", `echo VERSION=1 | grep "$GITHUB_ENV"`, nil},
		{"copy of the file", "bash", `echo VERSION=1 >> "${GITHUB_ENV}.backup"`, nil},
		{"standard error", "bash", `echo VERSION=1 2>> "$GITHUB_ENV"`, nil},
		{"inner redirect", "bash", `{ echo A=1 > log; echo B=1 >&2; echo C=1; } >> "$GITHUB_ENV"`, []string{"C"}},
		{"loop", "bash", "for name in x y; do echo B=1 >> \"$GITHUB_ENV\"; done", []string{"B"}},
		{"command substitution", "bash", "if [ \"$(echo C=1)\" ]; then :; fi >> \"$GITHUB_ENV\"", nil},
		{"function", "bash", "save() { echo A=1 >> \"$GITHUB_ENV\"; }\nnames() { echo B=1; }\nsave\nnames >> \"$GITHUB_ENV\"", []string{"A", "B"}},
		{"function without a call", "bash", "save() { echo A=1 >> \"$GITHUB_ENV\"; }\necho B=1 >> \"$GITHUB_ENV\"", []string{"B"}},
		{"repeated function call", "bash", "save() { echo A=1 >> \"$GITHUB_ENV\"; }\nsave\nsave", []string{"A"}},
		{"input for the first reader", "bash", "{ echo A=1; cat; cat; } >> \"$GITHUB_ENV\" <<END\nB=1\nEND", []string{"A", "B"}},
		{"assignment only", "bash", `A=1 >> "$GITHUB_ENV"; >> "$GITHUB_ENV"`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := EnvironmentFileNames(tc.text, tc.shell); !slices.Equal(got, tc.want) {
				t.Fatalf("names=%q, want %q", got, tc.want)
			}
			if tc.shell == "bash" && !strings.Contains(tc.text, "${{") {
				if got := slices.Compact(namesWrittenByBash(t, tc.text)); !slices.Equal(got, tc.want) {
					t.Fatalf("Bash wrote %q, want %q", got, tc.want)
				}
			}
		})
	}
}

func namesWrittenByBash(t *testing.T, script string) []string {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("Bash is not installed")
	}
	command := exec.CommandContext(t.Context(), bash, "--noprofile", "--norc", "-c", script)
	command.Dir = t.TempDir()
	command.Env = append(os.Environ(), "GITHUB_ENV=env.txt", "EOF=delimiter")
	file := filepath.Join(command.Dir, "env.txt")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// A script with a syntax error or an unknown command fails and still shows what Bash wrote.
	output, err := command.CombinedOutput()
	t.Logf("Bash: %v\n%s", err, output)
	written, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	names, _ := namedFileCommandRecords(string(written), false)
	return names
}
