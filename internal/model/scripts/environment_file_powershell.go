package scripts

import (
	"regexp"
	"strings"
)

var (
	powerShellWrite    = regexp.MustCompile(`(?i)^[ \t]*(?:(?:echo|Write-Output)[ \t]+)?(?:"([^"]*)"|'([^']*)')[ \t]*((?:>>?|\|[ \t]*(?:Out-File|Add-Content|Tee-Object)\b[^|;]*?)[ \t]*"?\$env:GITHUB_ENV"?(?:[ \t;].*)?)$`)
	powerShellRead     = regexp.MustCompile(`(?i)^[ \t]*(?:#|(?:Get-Content|gc|cat|type)\b[^|;>]*$)`)
	powerShellAppend   = regexp.MustCompile(`(?i)>>|[ \t]-Append\b|\bAdd-Content\b`)
	powerShellVariable = regexp.MustCompile(`\$(?:\([^)]*\)|\{[^}]*\}|[\w:]+)`)
	powerShellEscapes  = strings.NewReplacer("``", "`", "`n", "\n", "`r", "\r", "`t", "\t", "`$", "$")
)

// powerShellEnvironmentFile takes a line with an unfamiliar use of the file as a write of unknown text.
func powerShellEnvironmentFile(text string) string {
	file := ""
	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, "\r\n")
		uses := strings.Count(strings.ToUpper(line), "GITHUB_ENV")
		if uses == 0 || powerShellRead.MatchString(line) {
			continue
		}
		content, target := unknownText, line
		if write := powerShellWrite.FindStringSubmatch(line); write != nil && uses == 1 {
			content = powerShellEscapes.Replace(powerShellVariable.ReplaceAllString(write[1], unknownText)) + write[2]
			target = write[3]
		}
		if uses != 1 || !powerShellAppend.MatchString(target) {
			file = ""
		}
		file += content + "\n"
	}
	return file
}
