package output

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/model/outputformat"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

func TestStructuredRenderRanges(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		end        sourcetext.Position
		github     string
		legacySpan string
	}{
		{"single line", sourcetext.Position{Line: 1, Column: 4}, "line=1,endLine=1,col=2,endColumn=3", "1:2-3"},
		{"multiple lines", sourcetext.Position{Line: 2, Column: 4}, "line=1,endLine=2", "1:2-5"},
		{"next line boundary", sourcetext.Position{Line: 2, Column: 1}, "line=1,endLine=1", "1:2-5"},
		{"later line boundary", sourcetext.Position{Line: 3, Column: 1}, "line=1,endLine=2", "1:2-5"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := []byte("abcde\nfghij\n")
			finding := results.Diagnostic{Path: "input.yml", Rule: "expression", Message: "bad range", Start: sourcetext.Position{Line: 1, Column: 2}, End: tc.end}
			result := report.Analysis{Diagnostics: []results.PublishedDiagnostic{results.Publish(finding, results.DiagnosticSource{Content: source})}}

			legacy, err := New("", "{{range .}}{{.Line}}:{{.Column}}-{{.EndColumn}}{{end}}", false, testVersion, nil)
			if err != nil {
				t.Fatal(err)
			}
			var legacyOut bytes.Buffer
			if err := legacy.Render(&legacyOut, FromAnalysis(result)); err != nil {
				t.Fatal(err)
			}
			if legacyOut.String() != tc.legacySpan {
				t.Fatalf("custom-template range changed: want %s, got %s", tc.legacySpan, legacyOut.String())
			}
			for _, format := range []outputformat.Format{outputformat.SARIF, outputformat.GitHub} {
				t.Run(string(format), func(t *testing.T) {
					t.Parallel()
					renderer, err := New(format, "", false, testVersion, nil)
					if err != nil {
						t.Fatal(err)
					}
					var out bytes.Buffer
					if err := renderer.Render(&out, FromAnalysis(result)); err != nil {
						t.Fatal(err)
					}
					if format == outputformat.GitHub {
						want := "::error file=input.yml," + tc.github + ",title=actionlint (expression)::bad range\n"
						if out.String() != want {
							t.Fatalf("want %s, got %s", want, out.String())
						}
						return
					}
					var document struct {
						Runs []struct {
							Results []struct {
								Locations []struct {
									PhysicalLocation struct {
										Region struct{ StartLine, StartColumn, EndLine, EndColumn int }
									}
								}
							}
						}
					}
					if err := json.Unmarshal(out.Bytes(), &document); err != nil {
						t.Fatal(err)
					}
					region := document.Runs[0].Results[0].Locations[0].PhysicalLocation.Region
					if region.StartLine != 1 || region.StartColumn != 2 || region.EndLine != tc.end.Line || region.EndColumn != tc.end.Column {
						t.Fatalf("range lost: %+v, want end %+v", region, tc.end)
					}
				})
			}
		})
	}
}

func TestUnavailablePointNeverInfersRereadTokenExtent(t *testing.T) {
	t.Parallel()
	diagnostic := results.Diagnostic{Path: "reported.sh", Rule: "shellcheck", Message: "unavailable", Start: sourcetext.Position{Line: 1, Column: 6}, End: sourcetext.Position{Line: 1, Column: 6}}
	source := results.DiagnosticSource{Content: []byte("echo long_unverified_token\n"), RawScript: true, Unavailable: results.ReportedSourceUnavailable("tool", "reported.sh", false)}
	result := FromAnalysis(report.Analysis{Diagnostics: []results.PublishedDiagnostic{results.Publish(diagnostic, source)}})
	fields := TemplateFieldsOf(result.Findings[0])
	if fields.EndColumn != diagnostic.Start.Column || fields.Snippet != "echo long_unverified_token\n     ^" {
		t.Fatalf("template inferred an unverified token extent: %+v", fields)
	}
	for _, mode := range []struct {
		format   outputformat.Format
		template string
	}{{format: outputformat.Text}, {template: "{{range .}}{{.Snippet}}{{end}}"}} {
		renderer, err := New(mode.format, mode.template, false, testVersion, nil)
		if err != nil {
			t.Fatal(err)
		}
		var output bytes.Buffer
		if err := renderer.Render(&output, result); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(output.String(), "~") || !strings.Contains(output.String(), "     ^") {
			t.Fatalf("unavailable point inferred text extent: %q", output.String())
		}
	}
	diagnostic.End.Column = 10
	fields = TemplateFieldsOf(results.Publish(diagnostic, source))
	if fields.EndColumn != 9 || !strings.HasSuffix(fields.Snippet, "     ^~~~") {
		t.Fatalf("reported extent was lost: %+v", fields)
	}
}

func TestExplicitTextFormatDisablesOneline(t *testing.T) {
	t.Parallel()
	source := []byte("on: push\n")
	finding := results.Diagnostic{Path: "input.yml", Rule: "expression", Message: "bad text", Start: sourcetext.Position{Line: 1, Column: 1}}
	result := report.Analysis{Diagnostics: []results.PublishedDiagnostic{results.Publish(finding, results.DiagnosticSource{Content: source})}}

	textRenderer, err := New(outputformat.Text, "", true, testVersion, nil)
	if err != nil {
		t.Fatal(err)
	}
	var text bytes.Buffer
	if err := textRenderer.Render(&text, FromAnalysis(result)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(text.Bytes(), []byte("1 | on: push")) {
		t.Fatalf("explicit text format omitted source snippet: %q", text.String())
	}

	onelineRenderer, err := New(outputformat.Oneline, "", false, testVersion, nil)
	if err != nil {
		t.Fatal(err)
	}
	var oneline bytes.Buffer
	if err := onelineRenderer.Render(&oneline, FromAnalysis(result)); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(oneline.Bytes(), []byte("1 | on: push")) {
		t.Fatalf("oneline format included source snippet: %q", oneline.String())
	}
}

func TestOnelineOmitsCapturedSnippet(t *testing.T) {
	t.Parallel()
	finding := results.Diagnostic{
		Path: "input.yml", Rule: "expression", Message: "bad text",
		Start: sourcetext.Position{Line: 1, Column: 1}, Snippet: "on: push",
	}
	for _, format := range []outputformat.Format{"", outputformat.Oneline} {
		t.Run(string(format), func(t *testing.T) {
			t.Parallel()
			renderer, err := New(format, "", true, testVersion, nil)
			if err != nil {
				t.Fatal(err)
			}
			var result RenderedReport
			for _, source := range [][]byte{nil, []byte("on: push\n")} {
				result = FromAnalysis(report.Analysis{Diagnostics: []results.PublishedDiagnostic{results.Publish(finding, results.DiagnosticSource{Content: source})}})
				var out bytes.Buffer
				if err := renderer.Render(&out, result); err != nil {
					t.Fatal(err)
				}
				if bytes.Contains(out.Bytes(), []byte("on: push")) || bytes.Count(out.Bytes(), []byte("\n")) != 1 {
					t.Fatalf("one-line output included captured source: %q", out.String())
				}
			}
			if TemplateFieldsOf(result.Findings[0]).Snippet == "" {
				t.Fatal("rendering discarded the original finding's snippet")
			}
		})
	}
	template, err := New("", "{{range .}}{{.Snippet}}{{end}}", true, testVersion, nil)
	if err != nil {
		t.Fatal(err)
	}
	result := FromAnalysis(report.Analysis{Diagnostics: []results.PublishedDiagnostic{results.Publish(finding, results.DiagnosticSource{})}})
	var out bytes.Buffer
	if err := template.Render(&out, result); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out.Bytes(), []byte("on: push\n^")) {
		t.Fatalf("template lost captured snippet with one-line enabled: %q", out.String())
	}
}
