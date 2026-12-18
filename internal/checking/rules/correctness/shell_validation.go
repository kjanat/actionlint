package correctness

import (
	"fmt"
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/model/commands"

	"actionlint.kjanat.dev/v2/internal/languages/messages"
	"actionlint.kjanat.dev/v2/internal/model/contexts/value"
	"actionlint.kjanat.dev/v2/internal/model/runners"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/results"
)

// writtenAsPlainText reports whether each character of the value takes one column of its source line.
func writtenAsPlainText(declared *definition.String) bool {
	return declared != nil && !declared.Quoted && !declared.ContainsExpression() && !strings.ContainsAny(declared.Value, "\n\r")
}

func declaredDefaultShell(defaults *definition.Defaults) *definition.String {
	if defaults == nil || defaults.Run == nil {
		return nil
	}
	return defaults.Run.Shell
}

func checkShell(shell value.Value, declared *definition.String, platform runners.Platform, registries ...*commands.Registry) []results.Diagnostic {
	node, known := shell.ScalarString()
	if !known {
		return nil
	}

	registry := commands.BuiltinShells()
	if len(registries) > 0 && registries[0] != nil {
		registry = registries[0]
	}
	arguments := commands.UnknownArguments
	if platform == runners.MacOrLinux {
		arguments = commands.UnixArguments
	}
	if platform == runners.Windows {
		arguments = commands.WindowsArguments
	}
	invocation := registry.AnalyzeFor(node, false, arguments)
	if len(invocation.Issues) != 0 {
		var findings []results.Diagnostic
		span := shell.Origin().Span
		plainOnOneLine := writtenAsPlainText(declared) && declared.Value == node
		for _, issue := range invocation.Issues {
			start, end := span.Start, span.End
			if plainOnOneLine && issue.Start >= 0 && issue.Start < issue.End && issue.End <= len(node) {
				end = span.Start
				end.Column += len([]rune(node[:issue.End]))
				start.Column += len([]rune(node[:issue.Start]))
			}
			findings = append(findings, results.Diagnostic{Code: issue.Code, Severity: issue.Severity, Start: start, End: end, Message: issue.Message})
		}
		return findings
	}
	// Custom interpreters can supply their own definition. An unregistered
	// executable supplies no language or option-validity conclusion.
	if strings.Contains(node, "{0}") {
		return nil
	}

	name := strings.ToLower(node)
	available := getAvailableShellNames(platform)

	if slices.Contains(available, name) {
		return nil
	}

	onPlatform := ""
	switch platform {
	case runners.Windows:
		for _, p := range getAvailableShellNames(runners.Any) {
			if name == p {
				onPlatform = " on Windows"
			}
		}
	case runners.MacOrLinux:
		for _, p := range getAvailableShellNames(runners.Any) {
			if name == p {
				onPlatform = " on macOS or Linux"
			}
		}
	case runners.Any:
	}

	position := shell.Origin().Span.Start
	return []results.Diagnostic{{Start: position, Message: fmt.Sprintf("shell name %q is invalid%s. available names are %s", node, onPlatform, messages.SortedQuotes(available))}}
}

func getAvailableShellNames(kind runners.Platform) []string {
	// https://docs.github.com/en/actions/learn-github-actions/workflow-syntax-for-github-actions#using-a-specific-shell
	switch kind {
	case runners.Any:
		return []string{
			"bash",
			"pwsh",
			"python",
			"sh",
			"cmd",
			"powershell",
		}
	case runners.Windows:
		return []string{
			"bash",
			"pwsh",
			"python",
			"cmd",
			"powershell",
		}
	case runners.MacOrLinux:
		return []string{
			"bash",
			"pwsh",
			"python",
			"sh",
		}
	default:
		panic("unreachable")
	}
}
