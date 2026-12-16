package suspicious

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/evaluate"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/typecheck"
	"actionlint.kjanat.dev/v2/internal/model/contexts"
)

func TestSwappedStartsWithEndsWithArguments(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		source, span, message string
	}{
		{
			"case(startsWith('windows-', matrix.os) && startsWith(matrix.task, 'test:tinygo:wasip'), 10, 5)",
			"startsWith('windows-', matrix.os)",
			`startsWith() tests whether the string literal "windows-" starts with the second argument; to test the second argument for the prefix "windows-", swap the arguments`,
		},
		{
			"endsWith('-latest', matrix.os)",
			"endsWith('-latest', matrix.os)",
			`endsWith() tests whether the string literal "-latest" ends with the second argument; to test the second argument for the suffix "-latest", swap the arguments`,
		},
		{
			"STARTSWITH('refs/tags/', format('{0}', github.ref))",
			"STARTSWITH('refs/tags/', format('{0}', github.ref))",
			`STARTSWITH() tests whether the string literal "refs/tags/" starts with the second argument; to test the second argument for the prefix "refs/tags/", swap the arguments`,
		},
		{"case(startsWith(matrix.os, 'windows-') && startsWith(matrix.task, 'test:tinygo:wasip'), 10, 5)", "", ""},
		{"endsWith(matrix.os, '-latest')", "", ""},
		{"startsWith('hello, world', 'hello')", "", ""},
		{"startsWith('42foo', 42)", "", ""},
		{"endsWith('true', true)", "", ""},
		{"startsWith('x', null)", "", ""},
		{"contains('push pull_request', github.event_name)", "", ""},
		{"false && startsWith('windows-', matrix.os)", "", ""},
		{"startsWith('windows-')", "", ""},
	} {
		t.Run(tc.source, func(t *testing.T) {
			t.Parallel()
			node, err := syntax.NewParser().ParseExpression(syntax.NewLexer(tc.source + "}}"))
			if err != nil {
				t.Fatal(err)
			}
			checked := typecheck.NewChecker(contexts.WorkflowExpressionScope("jobs.<job_id>.timeout-minutes"), nil).CheckResult(evaluate.EvaluateSubexpressions(node))
			findings := SwappedStartsWithEndsWithArguments(node, checked.Calls)
			if tc.message == "" {
				if len(findings) != 0 {
					t.Fatalf("findings=%v, want none", findings)
				}
				return
			}
			if len(findings) != 1 {
				t.Fatalf("findings=%v, want 1", findings)
			}
			finding := findings[0]
			if finding.Rule != "swapped-startswith-endswith-arguments" || finding.Code != "swapped-startswith-endswith-arguments" || !finding.Advisory {
				t.Fatalf("unexpected rule: %+v", finding)
			}
			if finding.Message != tc.message {
				t.Fatalf("message=%q, want %q", finding.Message, tc.message)
			}
			if got := tc.source[finding.Offset:finding.EndOffset]; got != tc.span {
				t.Fatalf("range=%q, want %q", got, tc.span)
			}
		})
	}
}
