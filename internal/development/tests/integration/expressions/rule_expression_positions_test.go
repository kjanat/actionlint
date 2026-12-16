package expressions_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
)

func TestWorkflowExpressionScalarPositions(t *testing.T) {
	t.Parallel()
	for _, scalar := range []string{
		`"é\t${{ missing }}"`,
		`'é ''quote'' ${{ missing }}'`,
		"prefix\n      ${{ missing }}",
		">-\n      é prefix\n      ${{ missing }}",
		"|-\n      é prefix\n      ${{ missing }}",
		"\"é\\n${{ github.event_name }} ${{ missing }}\"",
		"${{ github.actor &&\n      missing }}",
		`"${{ \u006dissing }}"`,
	} {
		for _, field := range []string{"env", "run"} {
			t.Run(field+"/"+scalar, func(t *testing.T) {
				t.Parallel()
				src := "on: push\nenv:\n  VALUE: " + scalar + "\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ok\n" + "\npermissions: {}\n"
				if field == "run" {
					src = "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: " + strings.ReplaceAll(scalar, "\n", "\n    ") + "\n" + "\npermissions: {}\n"
				}
				result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: t.TempDir()}, []workspace.InputFile{{Path: "ci.yml", Content: []byte(src)}})
				if err != nil {
					t.Fatal(err)
				}
				token := "missing"
				if strings.Contains(scalar, `\u006dissing`) {
					token = `\u006dissing`
				}
				offset := strings.Index(src, token)
				line := strings.Count(src[:offset], "\n") + 1
				column := utf8.RuneCountInString(src[strings.LastIndexByte(src[:offset], '\n')+1:offset]) + 1
				if len(result.Diagnostics) != 1 {
					t.Fatalf("got %+v", result.Diagnostics)
				}
				d := result.Diagnostics[0]
				if d.Rule != "expression-reference" || d.Start.Line != line || d.Start.Column != column {
					t.Fatalf("want %d:%d, got %+v", line, column, d)
				}
				if d.End.Line != line || d.End.Column != column+len(token) {
					t.Fatalf("wrong token end: %+v", d)
				}
			})
		}
	}
}

func TestWorkflowConditionScalarPositions(t *testing.T) {
	t.Parallel()
	for _, scalar := range []string{
		`"github.actor == 'é' && missing"`,
		"github.actor &&\n      missing",
		">-\n      github.actor &&\n      missing",
		"|-\n      github.actor &&\n      missing",
		`"github.actor == 'é' &&\n missing"`,
	} {
		t.Run(scalar, func(t *testing.T) {
			t.Parallel()
			src := "on: push\njobs:\n  test:\n    if: " + scalar + "\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ok\n" + "\npermissions: {}\n"
			result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: t.TempDir()}, []workspace.InputFile{{Path: "ci.yml", Content: []byte(src)}})
			if err != nil {
				t.Fatal(err)
			}
			offset := strings.Index(src, "missing")
			line := strings.Count(src[:offset], "\n") + 1
			column := utf8.RuneCountInString(src[strings.LastIndexByte(src[:offset], '\n')+1:offset]) + 1
			if len(result.Diagnostics) != 1 {
				t.Fatalf("got %+v", result.Diagnostics)
			}
			d := result.Diagnostics[0]
			if d.Start.Line != line || d.Start.Column != column || d.End.Line != line || d.End.Column != column+len("missing") {
				t.Fatalf("want %d:%d, got %+v", line, column, d)
			}
		})
	}
}

func TestWorkflowExpressionThatEndsTooEarlyIsReportedAtItsLastToken(t *testing.T) {
	t.Parallel()
	for _, field := range []string{
		"    if: |\n      github.actor &&\n",
		"    if: >\n      github.actor &&\n",
		"    if: \"github.actor &&\"\n",
	} {
		src := "on: push\njobs:\n  test:\n" + field + "    runs-on: ubuntu-latest\n    steps:\n      - run: echo ok\n" + "\npermissions: {}\n"
		result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: t.TempDir()}, []workspace.InputFile{{Path: "ci.yml", Content: []byte(src)}})
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Diagnostics) != 1 {
			t.Fatalf("got %+v", result.Diagnostics)
		}
		d := result.Diagnostics[0]
		line := strings.Split(src, "\n")[d.Start.Line-1]
		if d.End.Line != d.Start.Line || d.End.Column > utf8.RuneCountInString(line)+1 {
			t.Fatalf("range exceeds its line: %+v", d)
		}
		if got := line[d.Start.Column-1 : d.End.Column-1]; got != "&&" {
			t.Fatalf("range %q, want %q: %+v", got, "&&", d)
		}
	}
}

func TestWorkflowExpressionSourceScopeAndAliases(t *testing.T) {
	t.Parallel()
	src := `on: push
env:
  CONDITION: &condition >-
    github.actor &&
    missingCondition
  FIRST: "${{ missingFirst && missingSecond }}"
  SECOND: >-
    ${{ missingThird }}
jobs:
  test:
    if: *condition
    runs-on: ubuntu-latest
    steps:
      - run: echo ok
permissions: {}
`
	result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: t.TempDir()}, []workspace.InputFile{{Path: "ci.yml", Content: []byte(src)}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Diagnostics) != 4 {
		t.Fatalf("got %+v", result.Diagnostics)
	}
	for _, token := range []string{"missingCondition", "missingFirst", "missingSecond", "missingThird"} {
		offset := strings.Index(src, token)
		line := strings.Count(src[:offset], "\n") + 1
		column := utf8.RuneCountInString(src[strings.LastIndexByte(src[:offset], '\n')+1:offset]) + 1
		found := false
		for _, d := range result.Diagnostics {
			if strings.Contains(d.Message, `"`+token+`"`) {
				found = true
				if d.Start.Line != line || d.Start.Column != column || d.End.Line != line || d.End.Column != column+len(token) {
					t.Fatalf("%s want %d:%d, got %+v", token, line, column, d)
				}
			}
		}
		if !found {
			t.Fatalf("missing %s diagnostic: %+v", token, result.Diagnostics)
		}
	}
}

func TestWorkflowExpressionUnknownPropertyRanges(t *testing.T) {
	t.Parallel()
	for _, scalar := range []string{
		`${{ github.missing }}`,
		`"${{ github.\u006dissing }}"`,
		">-\n      ${{ github.\n      missing }}",
		"|-\n      ${{ github.\n      missing }}",
		"${{ github.\n      missing }}",
		`${{ github . missing }}`,
	} {
		t.Run(scalar, func(t *testing.T) {
			t.Parallel()
			src := "on: push\nenv:\n  VALUE: " + scalar + "\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ok\n" + "\npermissions: {}\n"
			result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: t.TempDir()}, []workspace.InputFile{{Path: "ci.yml", Content: []byte(src)}})
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Diagnostics) != 1 {
				t.Fatalf("got %+v", result.Diagnostics)
			}
			start := strings.Index(src, "missing")
			if start < 0 {
				start = strings.Index(src, `\u006dissing`)
			}
			end := strings.Index(src, "issing") + len("issing")
			position := func(offset int) (int, int) {
				return strings.Count(src[:offset], "\n") + 1, utf8.RuneCountInString(src[strings.LastIndexByte(src[:offset], '\n')+1:offset]) + 1
			}
			startLine, startCol := position(start)
			endLine, endCol := position(end)
			d := result.Diagnostics[0]
			if d.Start.Line != startLine || d.Start.Column != startCol || d.End.Line != endLine || d.End.Column != endCol {
				t.Fatalf("want %d:%d-%d:%d, got %+v", startLine, startCol, endLine, endCol, d)
			}
		})
	}
}
