package suspicious

import (
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/evaluate"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/exprtypes"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/typecheck"
	"actionlint.kjanat.dev/v2/internal/model/contexts"
	"actionlint.kjanat.dev/v2/internal/model/contexts/events"
)

func TestObjectStringComparison(t *testing.T) {
	t.Parallel()
	const (
		eventName = "Read the name of the event from github.event_name"
		payload   = "github.event holds the event payload. Compare one of its properties"
		property  = "Compare a property of the object"
	)
	// https://docs.github.com/en/actions/reference/workflows-and-actions/expressions#operators
	for _, tc := range []struct {
		expression string
		result     string
		advice     string
	}{
		{`github.event == 'push'`, "false", eventName},
		{`github.event != 'push'`, "true", eventName},
		{`'pull_request' == github.event`, "false", eventName},
		{`GITHUB['event'] == 'Push'`, "false", eventName},
		{`github.event == 'schedule'`, "false", eventName},
		// A called workflow reads the event of its caller from github.event_name.
		{`github.event == 'workflow_call'`, "false", payload},
		{`github.event == 'opened'`, "false", payload},
		{`github.event == ''`, "false", payload},
		{`github.event.pull_request == 'x'`, "false", property},
		{`github.event.pull_request != '1'`, "true", property},
		{`github == 'push'`, "false", property},
		{`fromJSON('{}') != 'x'`, "true", property},
		{`github.ref == 'refs/heads/main' && github.event == 'push'`, "false", eventName},

		// An absent property is null, which equals a string that converts to zero.
		{`github.event.pull_request != ''`, "", ""},
		{`'' == github.event.pull_request`, "", ""},
		{`github.event.pull_request == '0'`, "", ""},
		{`github.event.pull_request == ' 0.0 '`, "", ""},
		{`github.event.action == 'opened'`, "", ""},
		{`github.event_name == 'push'`, "", ""},
		{`github.event == github.ref`, "", ""},
		{`github.event == null`, "", ""},
		{`github.event == 1`, "", ""},
		{`github.event == github.event`, "", ""},
		{`fromJSON('[]') == 'x'`, "", ""},
		{`fromJSON(inputs.value) == 'x'`, "", ""},
		{`github.event > 'push'`, "", ""},
		{`false && github.event == 'push'`, "", ""},
	} {
		t.Run(tc.expression, func(t *testing.T) {
			t.Parallel()
			node, err := syntax.NewParser().ParseExpression(syntax.NewLexer(tc.expression + "}}"))
			if err != nil {
				t.Fatal(err)
			}
			evaluation := evaluate.EvaluateSubexpressions(node)
			checker := typecheck.NewChecker(contexts.DefaultExpressionScope(), nil)
			checker.SetAvailability(contexts.WorkflowExpressionScope("jobs.<job_id>.steps.if"))
			checker.SetContextType("inputs", exprtypes.NewMapObjectType(exprtypes.StringType()).Type())
			contexts.SetEventPayloadType(checker, events.FromTriggers([]events.Trigger{{Name: "push"}, {Name: "pull_request"}}))
			result := checker.CheckResult(evaluation)
			if !result.Valid || len(result.Findings) != 0 {
				t.Fatalf("valid expression rejected by type checking: %+v", result)
			}
			findings := ObjectStringComparison(node, result.Types, evaluation)
			if tc.result == "" {
				if len(findings) != 0 {
					t.Fatalf("unexpected findings: %v", findings)
				}
				return
			}
			if len(findings) != 1 {
				t.Fatalf("findings=%v, want 1", findings)
			}
			finding := findings[0]
			if finding.Rule != "object-string-comparison" || finding.Code != "object-string-comparison" || finding.EndOffset <= finding.Offset {
				t.Fatalf("incorrect diagnostic: %+v", finding)
			}
			if !strings.Contains(finding.Message, " is always "+tc.result+".") || !strings.HasSuffix(finding.Message, tc.advice) {
				t.Fatalf("message=%q, want result %s and advice %q", finding.Message, tc.result, tc.advice)
			}
			if coercions := SuspiciousCoercion(node, result.Types, result.Calls); len(coercions) != 0 {
				t.Fatalf("coercion repeats the finding: %v", coercions)
			}
		})
	}
}
