package scripts

import (
	"regexp"
	"slices"
	"strings"
)

// unknownText stands for output that only the run knows.
const unknownText = "\uE000"

var expressionInsertion = regexp.MustCompile(`(?s)\$\{\{.*?\}\}`)

// EnvironmentFileNames returns the variables that a script writes to GITHUB_ENV on at least one path. It omits names that only the run knows.
func EnvironmentFileNames(text, shell string) []string {
	if !strings.Contains(text, "GITHUB_ENV") {
		return nil
	}
	text = expressionInsertion.ReplaceAllString(text, unknownText)
	var written string
	switch ShellExecutableName(shell) {
	case "bash", "sh":
		written = shellEnvironmentFile(text)
	case "pwsh", "powershell":
		written = powerShellEnvironmentFile(text)
	}
	records, _ := namedFileCommandRecords(written, false)
	var names []string
	for _, name := range records {
		if !strings.Contains(name, unknownText) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}
