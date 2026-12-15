package actioncheck_test

import (
	"fmt"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"

	"actionlint.kjanat.dev/v2/internal/checking/rules/correctness/actioncheck"
	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/calls"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
)

func TestInsertedActionInputMetadata(t *testing.T) {
	t.Parallel()
	const noSyntaxFindings = "[]"
	const rejectedMapping = `[8:26: "${{ insert }}" in "with" section takes an expression, and GitHub rejects a mapping here [syntax-check]]`
	const rejectedNestedMapping = `[8:26: "${{ insert }}" in "with" section takes an expression, and GitHub rejects a mapping here [syntax-check] 8:44: "${{ insert }}" in "with" section takes an expression, and GitHub rejects a mapping here [syntax-check]]`
	for _, tc := range []struct{ name, value, syntaxFindings, want string }{
		{"rejected literal supplies required", "{token: value}", rejectedMapping, ""},
		{"constant input name", `{ "${{ 'token' }}": value }`, rejectedMapping, ""},
		{"case-insensitive constant input name", `{ "${{ 'TOKEN' }}": value }`, rejectedMapping, ""},
		{"case-insensitive input name", `${{ fromJSON('{"TOKEN":"value"}') }}`, noSyntaxFindings, ""},
		{"nested constant input name", `{'${{ insert }}': {"${{ 'token' }}": value}}`, rejectedNestedMapping, ""},
		{"unresolved input name", `{'${{ vars.NAME }}': value}`, rejectedMapping, ""},
		{"unresolved name retains known checks", `{'${{ vars.NAME }}': value, typo: value}`, rejectedMapping, `input "typo" is not defined`},
		{"constant unknown input name", `{token: value, "${{ 'typo' }}": value}`, rejectedMapping, `input "typo" is not defined`},
		{"known object supplies required", `${{ fromJSON('{"token":"value"}') }}`, noSyntaxFindings, ""},
		{"unknown can supply required", "${{ fromJSON(vars.EXTRA) }}", noSyntaxFindings, ""},
		{"known empty misses required", `${{ fromJSON('{}') }}`, noSyntaxFindings, `missing input "token"`},
		{"rejected empty literal misses required", "{}", rejectedMapping, `missing input "token"`},
		{"rejected literal with unknown name", "{token: value, typo: value}", rejectedMapping, `input "typo" is not defined`},
		{"known expression name", `${{ fromJSON('{"token":"value","typo":"value"}') }}`, noSyntaxFindings, `input "typo" is not defined`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			workflow, errs := parser.ParseWorkflow([]byte("on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: example/action@v1\n        with:\n          ${{ insert }}: " + tc.value + "\n"))
			if got := fmt.Sprint(errs); got != tc.syntaxFindings {
				t.Fatalf("syntax findings: %s, want %s", got, tc.syntaxFindings)
			}
			exec := workflow.Jobs["test"].Steps[0].Exec.(*definition.ExecAction)
			got := actioncheck.Inputs(actionmeta.NewDefinition(&actionmeta.Metadata{Inputs: calls.Inputs{"token": {Name: "token", Required: true}}}), boundActionFixture(exec), "example/action@v1")
			if tc.want == "" {
				if len(got) != 0 {
					t.Fatal(got)
				}
			} else if len(got) != 1 || !strings.Contains(got[0].Message, tc.want) {
				t.Fatalf("want %q, got %v", tc.want, got)
			}
		})
	}
}
