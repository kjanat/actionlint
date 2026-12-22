package output

import (
	"io"
	"strconv"
	"strings"

	"actionlint.kjanat.dev/v2/internal/model/severity"
	"actionlint.kjanat.dev/v2/internal/results"
)

// Match @actions/core workflow-command escaping. Property values additionally
// escape the separators between properties and between the header and body.
var (
	githubCommandData     = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A")
	githubCommandProperty = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", ":", "%3A", ",", "%2C")
)

type GitHubCommandProperty struct{ Name, Value string }

// FormatGitHubCommand escapes property values and the message the way @actions/core does.
func FormatGitHubCommand(command string, properties []GitHubCommandProperty, message string) string {
	var line strings.Builder
	line.WriteString("::")
	line.WriteString(command)
	for i, property := range properties {
		if i == 0 {
			line.WriteByte(' ')
		} else {
			line.WriteByte(',')
		}
		line.WriteString(property.Name)
		line.WriteByte('=')
		line.WriteString(githubCommandProperty.Replace(property.Value))
	}
	line.WriteString("::")
	line.WriteString(githubCommandData.Replace(message))
	line.WriteByte('\n')
	return line.String()
}

// EscapeGitHubCommandData keeps text on one line in a stream the runner scans
// for workflow commands.
func EscapeGitHubCommandData(text string) string { return githubCommandData.Replace(text) }

func GitHubAnnotationCommand(level severity.Severity) string {
	switch level.Effective() {
	case severity.Warning:
		return "warning"
	case severity.Info:
		return "notice"
	case severity.Error:
	}
	return "error"
}

func WriteGitHub(out io.Writer, diagnostics []results.Diagnostic) error {
	for _, diagnostic := range diagnostics {
		endLine := diagnostic.End.Line
		if endLine > diagnostic.Start.Line && diagnostic.End.Column == 1 {
			endLine--
		}
		properties := []GitHubCommandProperty{
			{"file", diagnostic.Path},
			{"line", strconv.Itoa(diagnostic.Start.Line)},
			{"endLine", strconv.Itoa(endLine)},
		}
		if diagnostic.Start.Line == diagnostic.End.Line {
			properties = append(properties,
				GitHubCommandProperty{"col", strconv.Itoa(diagnostic.Start.Column)},
				GitHubCommandProperty{"endColumn", strconv.Itoa(max(diagnostic.Start.Column, diagnostic.End.Column-1))},
			)
		}
		title := diagnostic.Code
		if title == "" {
			title = diagnostic.Rule
		}
		if diagnostic.Origin == results.DependencyOrigin {
			title = "dependency:" + title
		}
		properties = append(properties, GitHubCommandProperty{"title", "actionlint (" + title + ")"})
		if _, err := io.WriteString(out, FormatGitHubCommand(GitHubAnnotationCommand(diagnostic.Severity), properties, diagnostic.Message)); err != nil {
			return err
		}
	}
	return nil
}
