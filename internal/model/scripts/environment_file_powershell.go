package scripts

import (
	"regexp"
	"strings"
)

var (
	powerShellWrite    = regexp.MustCompile(`(?mi)^[ \t]*(?:(?:echo|Write-Output)[ \t]+)?(?:"([^"\n]*)"|'([^'\n]*)')[ \t]*(?:>>?|\|[ \t]*(?:Out-File|Add-Content|Tee-Object)\b[^|;\n]*?)[ \t]*"?\$env:GITHUB_ENV"?(?:[ \t\r;]|$)`)
	powerShellVariable = regexp.MustCompile(`\$(?:\([^)]*\)|\{[^}]*\}|[\w:]+)`)
	powerShellEscapes  = strings.NewReplacer("``", "`", "`n", "\n", "`r", "\r", "`t", "\t", "`$", "$")
)

func powerShellEnvironmentFile(text string) string {
	var file strings.Builder
	for _, write := range powerShellWrite.FindAllStringSubmatch(text, -1) {
		file.WriteString(powerShellEscapes.Replace(powerShellVariable.ReplaceAllString(write[1], unknownText)))
		file.WriteString(write[2])
		file.WriteString("\n")
	}
	return file.String()
}
