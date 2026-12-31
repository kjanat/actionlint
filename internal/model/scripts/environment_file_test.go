package scripts

import (
	"fmt"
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
		{"PowerShell escapes", "pwsh", "\"A=1`nB=2\" >> $env:GITHUB_ENV\n'C=1`nD=2' >> $env:GITHUB_ENV\n", []string{"A", "B", "C"}},
		{"PowerShell lowercase variable on Windows", "pwsh", "\"A=1\" >> $env:github_env\n", []string{"A"}},
		{"PowerShell reads", "pwsh", "'A=1' >> $env:GITHUB_ENV\n# $env:GITHUB_ENV\nGet-Content $env:GITHUB_ENV\n", []string{"A"}},
		{"PowerShell read into the file", "pwsh", "'A=1' >> $env:GITHUB_ENV\nGet-Content names.txt > $env:GITHUB_ENV\n", nil},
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
		{"here-string", "bash", `cat >> "$GITHUB_ENV" <<< "A=1"`, []string{"A"}},
		{"input from a file", "bash", "echo A=1 | { cat < /dev/null; cat; } >> \"$GITHUB_ENV\"", []string{"A"}},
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
		{"repeated function call after another output", "bash", "save() { echo A=1; }\nsave > /dev/null\nsave >> \"$GITHUB_ENV\"", []string{"A"}},
		{"recursive function", "bash", "save() { echo A=1; [ \"$1\" = x ] || save x; }\nsave >> \"$GITHUB_ENV\"", []string{"A"}},
		{"function that returns", "bash", "save() { echo A=1; return; echo B=1; }\n{ save; echo C=1; } >> \"$GITHUB_ENV\"", []string{"A", "C"}},
		{"function that exits", "bash", "stop() { exit 0; }\necho A=1 >> \"$GITHUB_ENV\"\nstop\necho B=1 >> \"$GITHUB_ENV\"", []string{"A"}},
		{"exit", "bash", `exit 0; echo A=1 >> "$GITHUB_ENV"`, nil},
		{"exit in a subshell", "bash", `(echo A=1; exit; echo B=1) >> "$GITHUB_ENV"; echo C=1 >> "$GITHUB_ENV"`, []string{"A", "C"}},
		{"exit in a pipeline", "bash", `{ echo A=1; exit; } | cat >> "$GITHUB_ENV"; echo B=1 >> "$GITHUB_ENV"`, []string{"A", "B"}},
		{"exit in the background", "bash", `exit 0 & echo A=1 >> "$GITHUB_ENV"`, []string{"A"}},
		{"exit on one path", "bash", `if [ "$MISSING" ]; then exit; fi; echo A=1 >> "$GITHUB_ENV"`, []string{"A"}},
		{"exit on both paths", "bash", `if [ "$MISSING" ]; then exit; else exit; fi; echo A=1 >> "$GITHUB_ENV"`, nil},
		{"exit in a known branch", "bash", `if true; then exit; fi; echo A=1 >> "$GITHUB_ENV"`, nil},
		{"exit in a condition", "bash", `exit && echo A=1 >> "$GITHUB_ENV"; echo B=1 >> "$GITHUB_ENV"`, nil},
		{"skipped branch", "bash", "if false; then echo A=1; elif ! true; then echo B=1; else echo C=1; fi >> \"$GITHUB_ENV\"", []string{"C"}},
		{"taken branch", "bash", "if true; then echo A=1; else echo B=1; fi >> \"$GITHUB_ENV\"", []string{"A"}},
		{"known lists", "bash", `{ false && echo A=1; true || echo B=1; true && echo C=1; false || echo D=1; } >> "$GITHUB_ENV"`, []string{"C", "D"}},
		{"known loops", "bash", "{ while false; do echo A=1; done; until true; do echo B=1; done; while true; do echo C=1; break; echo D=1; done; echo E=1; } >> \"$GITHUB_ENV\"", []string{"C", "E"}},
		{"timed command", "bash", `time echo A=1 >> "$GITHUB_ENV"`, []string{"A"}},
		{"later redirect", "bash", "echo A=1 >> \"$GITHUB_ENV\"\necho B=1 > \"$GITHUB_ENV\" > /dev/null", nil},
		{"standard error overwrites the file", "bash", `echo A=1 >> "$GITHUB_ENV"; echo B=1 2> "$GITHUB_ENV"`, nil},
		{"standard output to itself", "bash", `echo A=1 >> "$GITHUB_ENV" >&1`, []string{"A"}},
		{"inner append", "bash", "{ echo 'A<<EOF'; echo B=1 >> \"$GITHUB_ENV\"; echo EOF; } >> \"$GITHUB_ENV\"", []string{"A"}},
		{"echo options in order", "bash", `echo -e -E 'A=1\nB=2' >> "$GITHUB_ENV"; echo -Een 'C=1\nD=2' >> "$GITHUB_ENV"`, []string{"A", "C", "D"}},
		{"printf conversions", "bash", `printf 'A%d=1\nB%i=1\n' 1 -2 >> "$GITHUB_ENV"; printf 'C%d=1\n' >> "$GITHUB_ENV"`, []string{"A1", "B-2", "C0"}},
		{"assignment only", "bash", `A=1 >> "$GITHUB_ENV"; >> "$GITHUB_ENV"`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := EnvironmentFileNames(tc.text, tc.shell); !slices.Equal(got, tc.want) {
				t.Fatalf("names=%q, want %q", got, tc.want)
			}
			if tc.shell == "bash" && !strings.Contains(tc.text, "${{") {
				if got := namesWrittenByBash(t, tc.text); !slices.Equal(got, tc.want) {
					t.Fatalf("Bash wrote %q, want %q", got, tc.want)
				}
			}
		})
	}
}

func TestEnvironmentFileNamesOmitUnknownNames(t *testing.T) {
	t.Parallel()
	var calls strings.Builder
	for i := range 40 {
		fmt.Fprintf(&calls, "f%d() { f%d; f%d; }\n", i, i+1, i+1)
	}
	for _, tc := range []struct {
		name, text string
		want       []string
	}{
		{"printf width", `printf 'A%02d=1\nB=1\n' 1 >> "$GITHUB_ENV"`, []string{"B"}},
		{"printf octal number", `printf 'A%d=1\nB=1\n' 010 >> "$GITHUB_ENV"`, []string{"B"}},
		{"paths", `if [ -f x ]; then echo A=1; else echo B=1; fi >> "$GITHUB_ENV"`, []string{"A", "B"}},
		{"case paths", `case "$x" in a) echo A=1; exit ;; *) echo B=1 ;; esac >> "$GITHUB_ENV"`, []string{"A", "B"}},
		{"overwrite on one path", `echo A=1 >> "$GITHUB_ENV"; if [ -f x ]; then echo B=1 > "$GITHUB_ENV"; fi`, []string{"B", "A"}},
		{"unfinished names on two paths", `if [ -f x ]; then printf RELEASE_; else printf DEV_; fi >> "$GITHUB_ENV"; echo VERSION=1 >> "$GITHUB_ENV"`, []string{"RELEASE_VERSION", "DEV_VERSION"}},
		{"unfinished names in a pipeline", `{ if [ -f x ]; then printf RELEASE_; fi; echo VERSION=1; } | tee -a "$GITHUB_ENV"`, []string{"RELEASE_VERSION", "VERSION"}},
		{"unfinished names in a case", `{ case "$x" in a) printf A ;; b) printf B ;; *) printf C ;; esac; echo _V=1; } >> "$GITHUB_ENV"`, []string{"A_V", "B_V", "C_V"}},
		{"unfinished name in a loop", `{ for x in *; do printf A; done; echo V=1; } >> "$GITHUB_ENV"`, []string{"V"}},
		{"unfinished name before an exit", `{ if [ -f x ]; then printf A=; exit; fi; echo V=1; } >> "$GITHUB_ENV"`, []string{"A", "V"}},
		{"unfinished name before a return", `f() { if [ -f x ]; then printf A; return; fi; echo V=1; }; f >> "$GITHUB_ENV"`, []string{"V"}},
		{"multiline value on one path", `{ if [ -f x ]; then echo 'A<<EOF'; fi; echo V=1; echo EOF=1; } >> "$GITHUB_ENV"`, []string{"V", "EOF"}},
		{"invalid record on one path", `{ if [ -f x ]; then echo text; fi; echo V=1; } >> "$GITHUB_ENV"`, []string{"V"}},
		{"input that one path reads", `echo A=1 | { if [ -f x ]; then cat > log; fi; cat; } >> "$GITHUB_ENV"; echo B=1 >> "$GITHUB_ENV"`, []string{"B"}},
		{"input that both paths read", `echo A=1 | { if [ -f x ]; then cat; else cat; fi; cat; } >> "$GITHUB_ENV"`, []string{"A"}},
		{"input that no path reads", `echo A=1 | { if [ -f x ]; then echo B=1; fi; cat; } >> "$GITHUB_ENV"`, []string{"B", "A"}},
		{"many readers of one input", "echo A=1 " + strings.Repeat("| { if [ -f x ]; then cat; fi; cat; } ", 200) + `>> "$GITHUB_ENV"`, []string{"A"}},
		{"private characters", "echo A\uE001=1 >> \"$GITHUB_ENV\"", nil},
		{"overwrite on both paths", `if [ -f x ]; then echo A=1 > "$GITHUB_ENV"; else echo B=1 > "$GITHUB_ENV"; fi`, []string{"A", "B"}},
		{"overlapping writes", `{ echo A=1; echo B=1 > "$GITHUB_ENV"; } > "$GITHUB_ENV"`, nil},
		{"calls without a bound", calls.String() + `f0 >> "$GITHUB_ENV"; echo A=1 >> "$GITHUB_ENV"`, []string{"A"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := EnvironmentFileNames(tc.text, "bash"); !slices.Equal(got, tc.want) {
				t.Fatalf("names=%q, want %q", got, tc.want)
			}
		})
	}
}

func TestEnvironmentFileNamesBoundPaths(t *testing.T) {
	t.Parallel()
	script := strings.Repeat(`[ -f x ] && printf A >> "$GITHUB_ENV"; `, 200) + `echo B=1 >> "$GITHUB_ENV"`
	if got := EnvironmentFileNames(script, "bash"); len(got) != maximumPaths {
		t.Fatalf("%d names, want %d", len(got), maximumPaths)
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
	reader := pathReader{rest: string(written)}
	reader.finish(reader.read([]recordState{{}}))
	return reader.names
}
