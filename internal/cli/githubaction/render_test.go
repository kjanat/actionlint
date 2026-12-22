package githubaction

import (
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/report"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/cli/exitcode"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
	"actionlint.kjanat.dev/v2/internal/model/severity"
	"actionlint.kjanat.dev/v2/internal/output"
)

func analysisForRender(t *testing.T, prefix string) *report.Analysis {
	t.Helper()
	source := prefix + `on: push
jobs:
  test:
    runs-on: "a<b>&c"
    steps: [{run: 'echo ok'}]
permissions: {}
`
	return analysisForRenderSource(t, source)
}

func analysisForRenderSource(t *testing.T, source string) *report.Analysis {
	t.Helper()
	config, err := checking.ConfigurationRules().ParseConfig([]byte("repository: {runners: []}\n"))
	if err != nil {
		t.Fatal(err)
	}
	result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: t.TempDir()}, []workspace.InputFile{{Path: "workflow.yaml", Content: []byte(source), Config: config}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Diagnostics) != 1 {
		t.Fatalf("wanted one finding: %+v", result.Diagnostics)
	}
	result.Diagnostics[0].Message = "label \"a<b>&c\" is unknown"
	return result
}

func TestRenderAnalysisPreservesUnicodeAndLegacyRanges(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name              string
		end               sourcetext.Position
		column, indicator string
	}{
		{"single line", sourcetext.Position{Line: 4, Column: 17}, "16", "^~~~"},
		{"multiple lines", sourcetext.Position{Line: 5, Column: 2}, "17", "^~~~~"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			analysis := analysisForRenderSource(t, `on: push
jobs:
  test:
    runs-on: "é🐚"
    steps: [{run: 'echo ok'}]
permissions: {}
`)
			moved := analysis.Diagnostics[0].Diagnostic
			moved.End = tc.end
			analysis.Diagnostics[0] = results.Publish(moved, analysis.Diagnostics[0].Source)
			for _, format := range []outputFormat{formatDefault, formatGitHub, formatMarkdown} {
				got, err := renderAnalysis(format, analysis, ".", ".")
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(got, "runs-on: \"é🐚\"") || !strings.Contains(got, tc.indicator) || strings.Contains(got, tc.indicator+"~") {
					t.Fatalf("Unicode source or caret width changed: %q", got)
				}
				if format == formatGitHub && !strings.Contains(got, "endColumn="+tc.column+",") {
					t.Fatalf("legacy inclusive column changed: %q", got)
				}
			}
		})
	}
}

func TestCommandEscape(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, want string }{
		{"", ""},
		{"plain", "plain"},
		{"100%", "100%25"},
		{"a\nb", "a%0Ab"},
		{"a\r\nb", "a%0D%0Ab"},
		{"a:b,c", "a:b,c"},
		{"%0A", "%250A"},
	} {
		if got := output.EscapeGitHubCommandData(tc.in); got != tc.want {
			t.Errorf("output.EscapeGitHubCommandData(%q) = %q, wanted %q", tc.in, got, tc.want)
		}
	}
}

func TestNativeAnnotationsIdentifyDependencyFindings(t *testing.T) {
	t.Parallel()
	analysis := analysisForRender(t, "")
	analysis.Diagnostics[0].Origin = results.DependencyOrigin
	if got := actionAnnotations(analysis); !strings.Contains(got, "title=actionlint (dependency%3Arunner-label)") {
		t.Fatalf("missing dependency annotation title: %q", got)
	}
}

func TestNativeAnnotationTitles(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, rule, code string
		origin           results.DiagnosticOrigin
		want             string
	}{
		{"rule and code", "syntax-check", "extra-key", "", "title=actionlint (syntax-check/extra-key)"},
		{"code equal to rule", "expression", "expression", "", "title=actionlint (expression)"},
		{"dependency", "syntax-check", "extra-key", results.DependencyOrigin, "title=actionlint (dependency%3Asyntax-check/extra-key)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			analysis := analysisForRender(t, "")
			finding := &analysis.Diagnostics[0]
			finding.Rule, finding.Code, finding.Origin = tc.rule, tc.code, tc.origin
			if got := actionAnnotations(analysis); !strings.Contains(got, tc.want) {
				t.Fatalf("annotation %q lacks %q", got, tc.want)
			}
		})
	}
}

func TestRenderAnalysisNativeCodeAndSeverity(t *testing.T) {
	t.Parallel()
	analysis := analysisForRender(t, "")
	finding := &analysis.Diagnostics[0]
	finding.Rule, finding.Code, finding.Message = "ruff", "F821", "Undefined name"
	for _, tc := range []struct{ severity, command string }{{"", "error"}, {"error", "error"}, {"warning", "warning"}, {"info", "notice"}} {
		finding.Severity = severity.Severity(tc.severity)
		got, err := renderAnalysis(formatGitHub, analysis, ".", ".")
		if err != nil || !strings.HasPrefix(got, "::"+tc.command+" file=") || !strings.Contains(got, "title=actionlint (ruff/F821)::Undefined name") {
			t.Fatalf("severity=%q lost code or annotation level: %q (%v)", tc.severity, got, err)
		}
	}
	for _, format := range []outputFormat{formatDefault, formatOneline, formatMarkdown} {
		got, err := renderAnalysis(format, analysis, ".", ".")
		if err != nil || !strings.Contains(got, "F821") || !strings.Contains(got, "Undefined name") {
			t.Fatalf("format=%s lost native diagnostic code: %q (%v)", format, got, err)
		}
	}
}

func TestRenderAnalysisCompatibility(t *testing.T) {
	t.Parallel()
	analysis := analysisForRender(t, "")
	for _, tc := range []struct {
		format outputFormat
		want   string
	}{
		{formatDefault, "workflow.yaml:4:14: label \"a<b>&c\" is unknown [runner-label]\n  |\n4 |     runs-on: \"a<b>&c\"\n  |              ^~~~~~~~\n"},
		{formatOneline, "workflow.yaml:4:14: label \"a<b>&c\" is unknown [runner-label]\n"},
		{formatGitHub, "::error file=workflow.yaml,line=4,col=14,endColumn=21,title=actionlint (runner-label)::label \"a<b>&c\" is unknown%0A%0A    runs-on: \"a<b>&c\"%0A             ^~~~~~~~\n"},
		{formatMarkdown, `### workflow.yaml:4:14 (runner-label)

label "a<b>&c" is unknown

        runs-on: "a<b>&c"
                 ^~~~~~~~

`},
	} {
		t.Run(string(tc.format), func(t *testing.T) {
			t.Parallel()
			got, err := renderAnalysis(tc.format, analysis, ".", ".")
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("wanted\n%q\nbut got\n%q", tc.want, got)
			}
		})
	}
}

func TestRenderAnalysisEscapesCommandsAndRebasesPaths(t *testing.T) {
	t.Parallel()
	analysis := analysisForRender(t, "")
	finding := &analysis.Diagnostics[0]
	finding.Path = "work,flow:1.yaml"
	finding.Message = "100%\r\n::warning::spoof"
	got, err := renderAnalysis(formatGitHub, analysis, "sub", ".")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, "::error file=sub/work%2Cflow%3A1.yaml,") || !strings.Contains(got, "::100%25%0D%0A::warning::spoof%0A%0A") {
		t.Fatalf("command escaping or path rebasing lost: %q", got)
	}
	if finding.Path != "work,flow:1.yaml" {
		t.Fatal("annotation rendering mutated canonical path")
	}
	finding.Path = "::odd.yaml"
	for _, format := range []outputFormat{formatDefault, formatOneline} {
		got, err := renderAnalysis(format, analysis, ".", ".")
		if err != nil || !strings.HasPrefix(got, "./::odd.yaml:4:14:") {
			t.Fatalf("command-like filename must be escaped: %q, %v", got, err)
		}
	}
}

func TestRenderAnalysisWideLinesAndAbsentSource(t *testing.T) {
	t.Parallel()
	analysis := analysisForRender(t, strings.Repeat("\n", 1230))
	got, err := renderAnalysis(formatDefault, analysis, ".", ".")
	if err != nil || !strings.Contains(got, "\n     |\n1234 |     runs-on:") {
		t.Fatalf("wide line number gutter: %q, %v", got, err)
	}
	moved := analysis.Diagnostics[0].Diagnostic
	moved.Start.Line, moved.End.Line = 2000, 2000
	analysis.Diagnostics[0] = results.Publish(moved, analysis.Diagnostics[0].Source)
	for _, format := range []outputFormat{formatDefault, formatOneline, formatGitHub, formatMarkdown} {
		got, err := renderAnalysis(format, analysis, ".", ".")
		if err != nil || strings.Contains(got, "runs-on:") || strings.Contains(got, "^") {
			t.Fatalf("missing source should omit snippet: %q, %v", got, err)
		}
	}
}

func TestRenderAnalysisEmptyAndUnknownFormat(t *testing.T) {
	t.Parallel()
	analysis := &report.Analysis{}
	for _, format := range []outputFormat{formatDefault, formatOneline, formatGitHub, formatMarkdown} {
		got, err := renderAnalysis(format, analysis, ".", ".")
		if err != nil || got != "" {
			t.Fatalf("empty analysis: %q, %v", got, err)
		}
	}
	if _, err := renderAnalysis(formatSARIF, analysis, ".", "."); err == nil {
		t.Fatal("wanted error for unsupported compatibility format")
	}
}

func TestRenderOutcomeUsesTypedDiagnostics(t *testing.T) {
	t.Parallel()
	analysis := analysisForRender(t, "")
	for _, serialized := range []string{"workflow.yaml:4:14: finding\n", "{\"runs\":[{\"results\":[{}]}]}\n"} {
		result := &lintResult{lintOutcome: &lintOutcome{serialized, "", exitcode.ExitSuccessProblemFound}, report: exitcode.AnalysisResult(*analysis, false)}
		o, count, rendered := renderOutcome(result)
		if o.code != exitcode.ExitSuccessProblemFound || count != "1" || rendered != serialized {
			t.Fatalf("typed finding count/rendered output changed: %+v, %q, %q", o, count, rendered)
		}
	}
}

func TestRenderOutcomeKeepsFailureOutput(t *testing.T) {
	t.Parallel()
	result := &lintResult{lintOutcome: &lintOutcome{"partial", "boom\n", exitcode.ExitFailure}}
	o, count, rendered := renderOutcome(result)
	if o.code != exitcode.ExitFailure || count != "" || rendered != "boom\npartial" {
		t.Fatalf("failure output changed: %+v, %q, %q", o, count, rendered)
	}
	result.stderr = ""
	_, _, rendered = renderOutcome(result)
	if rendered != "partial" {
		t.Errorf("wanted partial output, got %q", rendered)
	}
}
