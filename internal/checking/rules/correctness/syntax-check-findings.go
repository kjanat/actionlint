package correctness

import (
	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/languages/yaml/sourcemap"
	"actionlint.kjanat.dev/v2/internal/model/applicability"
	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/finding"
)

func SyntaxCheckDiagnostic(issue *parser.SyntaxError, source []byte) results.Diagnostic {
	snippet, _ := sourcemap.SourceLine(string(source), issue.Position.Line)
	return results.Diagnostic{
		Fixes: syntaxFixes(issue.Replacement),
		Rule:  issue.Kind, Code: string(issue.Code), Message: issue.Message, Severity: issue.Severity,
		Start:   issue.Position,
		End:     sourcetext.Position{Line: issue.Position.Line, Column: sourcetext.TokenEndColumn(snippet, issue.Position.Column)},
		Snippet: snippet,
	}
}

func SyntaxCheckFindings(issues []*parser.SyntaxError) []*finding.Finding {
	findings := make([]*finding.Finding, 0, len(issues))
	for _, issue := range issues {
		f := &finding.Finding{Fixes: syntaxFixes(issue.Replacement), Message: issue.Message, Start: issue.Position, Rule: issue.Kind}
		f.Code = string(issue.Code)
		f.Severity = issue.Severity
		findings = append(findings, f)
	}
	return findings
}

func syntaxFixes(replacement *sourcetext.Replacement) []results.Fix {
	if replacement == nil {
		return nil
	}
	return []results.Fix{results.ReplacementFix("Rename key to "+replacement.Text, applicability.Safe, *replacement)}
}
