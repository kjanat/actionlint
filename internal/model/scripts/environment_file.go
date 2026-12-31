package scripts

import (
	"regexp"
	"slices"
	"strings"
)

// unknownText stands for output that only the run knows.
const unknownText = "\uE000"

var expressionInsertion = regexp.MustCompile(`(?s)\$\{\{.*?\}\}`)

// EnvironmentFileNames returns the variables that the statements of a script write to GITHUB_ENV.
// It reads the statements in source order without following the script, and omits names that only the run knows.
func EnvironmentFileNames(text, shell string) []string {
	text = expressionInsertion.ReplaceAllString(text, unknownText)
	var written string
	switch ShellExecutableName(shell) {
	case "bash", "sh":
		written = shellEnvironmentFile(text)
	case "pwsh", "powershell":
		written = powerShellEnvironmentFile(text)
	}
	return environmentRecordNames(written)
}

func environmentRecordNames(text string) []string {
	var names []string
	var state recordState
	for line := range strings.Lines(text) {
		var name string
		state, name, _ = state.readLine(strings.TrimSuffix(line, "\n"))
		if name != "" && !strings.Contains(name, unknownText) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}
