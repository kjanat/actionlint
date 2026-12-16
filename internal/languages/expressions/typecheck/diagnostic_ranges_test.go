package typecheck

import (
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/evaluate"

	"actionlint.kjanat.dev/v2/internal/model/contexts"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
)

func TestSemanticDiagnosticSpans(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ expression, message, want string }{
		{`fromJSON('{"a":1}')['b']`, `property "b"`, `'b'`},
		{`steps.foo.outputs['bar']`, `property "foo"`, `foo`},
		{`startWith('a', 'b').x`, `undefined function`, `startWith`},
		{`contains('a')[0]`, `number of arguments`, `contains`},
		{`env[fromJSON('{}')]`, `index must be type of`, `fromJSON('{}')`},
		{`(fromJSON('{"a":1}'))['b']`, `property "b"`, `'b'`},
		{`env[(github)]`, `index must be type of`, `(github)`},
	} {
		t.Run(tc.expression, func(t *testing.T) {
			t.Parallel()
			node, err := syntax.NewParser().ParseExpression(syntax.NewLexer(tc.expression + "}}"))
			if err != nil {
				t.Fatal(err)
			}
			checker := NewChecker(contexts.DefaultExpressionScope(), nil)
			checker.SetContextAvailability([]string{"env", "github", "steps"})
			_, findings := checker.Check(evaluate.EvaluateSubexpressions(node))
			for _, finding := range findings {
				if !strings.Contains(finding.Message, tc.message) {
					continue
				}
				if finding.Offset < 0 || finding.EndOffset < finding.Offset || finding.EndOffset > len(tc.expression) {
					t.Fatalf("invalid span: %+v", finding)
				}
				if got := tc.expression[finding.Offset:finding.EndOffset]; got != tc.want {
					t.Fatalf("span %q; want %q: %s", got, tc.want, finding.Message)
				}
				return
			}
			t.Fatalf("missing %q: %v", tc.message, findings)
		})
	}
}

func FuzzExpressionParserSpans(f *testing.F) {
	for _, source := range []string{`foo.bar[0]`, `format('x', 1)`, `(foo).bar`, `!foo && env['x']`, `fromJSON('{"x":1}').x`, "foo\n .bar", `env['é']`} {
		f.Add(source)
	}
	f.Fuzz(func(t *testing.T, source string) {
		if len(source) > 4096 {
			t.Skip()
		}
		node, err := syntax.NewParser().ParseExpression(syntax.NewLexer(source + "}}"))
		if err != nil {
			return
		}
		syntax.Visit(node, func(node, parent syntax.Node, entering bool) {
			if !entering {
				return
			}
			span := syntax.ExpressionSpan(node)
			if span.Start < 0 || span.End < span.Start || span.End > len(source) {
				t.Fatalf("invalid %T span %+v", node, span)
			}
			if parent != nil {
				outer := syntax.ExpressionSpan(parent)
				if span.Start < outer.Start || span.End > outer.End {
					t.Fatalf("%T %+v outside %T %+v", node, span, parent, outer)
				}
			}
			parsed, err := syntax.NewParser().ParseExpression(syntax.NewLexer(source[span.Start:span.End] + "}}"))
			if err != nil || parsed == nil {
				t.Fatalf("%T span %q cannot be parsed: %v", node, source[span.Start:span.End], err)
			}
		})
	})
}

func TestExpressionSyntaxErrorSpans(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ source, want string }{
		{`foo + bar}}`, `+`},
		{`foo § bar}}`, `§`},
		{`foo.}}`, `.`},
		{`github.sha == }}`, `==`},
		{`toJson(hashFiles('a') }}`, `)`},
		{` }}`, `}}`},
		{`contains('a', )}}`, `)`},
		{`'unclosed`, ``},
	} {
		t.Run(tc.source, func(t *testing.T) {
			t.Parallel()
			_, err := syntax.NewParser().ParseExpression(syntax.NewLexer(tc.source))
			if err == nil {
				t.Fatal("expected syntax error")
			}
			if err.Offset < 0 || err.EndOffset < err.Offset || err.EndOffset > len(tc.source) {
				t.Fatalf("invalid span: %+v", err)
			}
			if got := tc.source[err.Offset:err.EndOffset]; got != tc.want {
				t.Fatalf("range %q, want %q (%s)", got, tc.want, err.Message)
			}
		})
	}
}

func TestBareConditionSyntheticDelimiterSpans(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"'unclosed", "'unclosed\n", "contains('é"} {
		t.Run(source, func(t *testing.T) {
			t.Parallel()
			_, err, _ := syntax.ParseConditionExpression(source)
			if err == nil {
				t.Fatal("expected syntax error")
			}
			if err.Offset != len(source) || err.EndOffset != len(source) {
				t.Fatalf("EOF span %d:%d, want %d:%d", err.Offset, err.EndOffset, len(source), len(source))
			}
		})
	}
}

func TestBareConditionSyntaxErrorIsReportedAtTheTokenThatGitHubNames(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ source, wantText, wantMessage string }{
		{"github.actor &&", "&&", "located at position 14 within the expression"},
		{"github.actor &&\n", "&&", "located at position 14 within the expression"},
		{" github.ref == ", "==", "located at position 12 within the expression"},
		{"github.sha }} x", "}}", "unexpected trailing text in condition. located at position 12 within the expression"},
	} {
		t.Run(tc.source, func(t *testing.T) {
			t.Parallel()
			_, err, _ := syntax.ParseConditionExpression(tc.source)
			if err == nil {
				t.Fatal("expected syntax error")
			}
			if got := tc.source[err.Offset:err.EndOffset]; got != tc.wantText {
				t.Fatalf("range %q, want %q (%s)", got, tc.wantText, err.Message)
			}
			if !strings.HasSuffix(err.Message, tc.wantMessage) {
				t.Fatalf("message %q, want suffix %q", err.Message, tc.wantMessage)
			}
		})
	}
}

func TestSyntaxErrorPositionCountsUTF16CodeUnits(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ source, wantMessage string }{
		{"'a' = 1", "located at position 5 within the expression"},
		{"'é' = 1", "located at position 5 within the expression"},
		{"'😀' = 1", "located at position 6 within the expression"},
	} {
		t.Run(tc.source, func(t *testing.T) {
			t.Parallel()
			_, err, _ := syntax.ParseConditionExpression(tc.source)
			if err == nil {
				t.Fatal("expected syntax error")
			}
			if got := tc.source[err.Offset:]; !strings.HasPrefix(got, "=") {
				t.Fatalf("byte offset %d points at %q, want the equals sign", err.Offset, got)
			}
			if !strings.HasSuffix(err.Message, tc.wantMessage) {
				t.Fatalf("message %q, want suffix %q", err.Message, tc.wantMessage)
			}
		})
	}
}

func TestPropertyOfAnUnavailableContextIsLeftUnchecked(t *testing.T) {
	t.Parallel()
	for _, expression := range []string{`runner.unknown`, `runner['unknown']`, `runner.github_sha`, `steps.missing.outputs.value`, `steps.*.missing`} {
		t.Run(expression, func(t *testing.T) {
			t.Parallel()
			node, err := syntax.NewParser().ParseExpression(syntax.NewLexer(expression + "}}"))
			if err != nil {
				t.Fatal(err)
			}
			checker := NewChecker(contexts.DefaultExpressionScope(), nil)
			checker.SetContextAvailability([]string{"github"})
			_, findings := checker.Check(evaluate.EvaluateSubexpressions(node))
			if len(findings) != 1 || findings[0].Code != unavailableContext.code {
				t.Fatalf("want the context finding only: %v", findings)
			}
		})
	}
}
