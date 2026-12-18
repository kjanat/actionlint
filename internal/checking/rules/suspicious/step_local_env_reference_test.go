package suspicious

import (
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/evaluate"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
)

func TestStepLocalEnvReference(t *testing.T) {
	t.Parallel()
	earlier := func(reference string) (StepEnvironmentDeclaration, bool) {
		return StepEnvironmentDeclaration{Name: "FILE", Line: 11}, reference == "FILE"
	}
	for _, tc := range []struct {
		expression string
		want       []string
	}{
		{`env.FILE`, []string{"env.FILE"}},
		{`ENV.FILE`, []string{"ENV.FILE"}},
		{`ENV.file`, nil},
		{`env['FILE']`, []string{"env.FILE"}},
		{`env['file']`, nil},
		{`format('dist/{0}', env.FILE)`, []string{"env.FILE"}},
		{`env.FILE || env.FILE`, []string{"env.FILE", "env.FILE"}},
		{`env.OTHER`, nil},
		{`env[inputs.name]`, nil},
		{`github.env`, nil},
		{`false && env.FILE`, nil},
		{`true || env.FILE`, nil},
	} {
		t.Run(tc.expression, func(t *testing.T) {
			t.Parallel()
			node, err := syntax.NewParser().ParseExpression(syntax.NewLexer(tc.expression + "}}"))
			if err != nil {
				t.Fatal(err)
			}
			findings := StepLocalEnvReference(node, evaluate.EvaluateSubexpressions(node), earlier)
			if len(findings) != len(tc.want) {
				t.Fatalf("findings=%+v, want %v", findings, tc.want)
			}
			for i, finding := range findings {
				if finding.Rule != "step-local-env-reference" || finding.Code != "step-local-env-reference" || finding.EndOffset <= finding.Offset {
					t.Fatalf("incorrect diagnostic: %+v", finding)
				}
				want := `"FILE" is declared only at line 11, in the env of an earlier step. The runner scopes a step's env to that step. ` +
					tc.want[i] + " is empty here unless an earlier step writes FILE to GITHUB_ENV"
				if finding.Message != want {
					t.Fatalf("message=%q, want %q", finding.Message, want)
				}
				if got := tc.expression[finding.Offset:finding.EndOffset]; !strings.EqualFold(strings.ReplaceAll(got, "['FILE']", ".FILE"), tc.want[i]) {
					t.Fatalf("span=%q, want %q", got, tc.want[i])
				}
			}
		})
	}
}
