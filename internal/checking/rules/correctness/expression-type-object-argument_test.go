package correctness_test

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
)

func TestObjectWhereAStringFunctionReadsText(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, expression string
		want             []string
	}{
		{"first argument of contains", `contains(fromJSON('{"a":1}'), 'a')`, []string{"expression-type/argument-type"}},
		{"second argument of contains", `contains('text', fromJSON('{"a":1}'))`, []string{"expression-type/argument-type"}},
		{"first argument of startsWith", `startsWith(fromJSON('{"a":1}'), 'a')`, []string{"expression-type/argument-type"}},
		{"second argument of endsWith", `endsWith('text', fromJSON('{"a":1}'))`, []string{"expression-type/argument-type"}},
		{"array as the first argument of contains", `contains(fromJSON('["a"]'), 'a')`, nil},
		{"strings", `startsWith('text', 'te')`, nil},
		{"value of unknown type", `contains(fromJSON(vars.VALUE), 'a')`, nil},
		{"object in a branch that never runs", `false && contains(fromJSON('{"a":1}'), 'a')`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := "on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    if: ${{ " + tc.expression + " }}\n    steps:\n      - run: echo\n"
			var got []string
			for _, diagnostic := range testutil.WorkflowDiagnostics(t, source, "") {
				if diagnostic.Rule == "expression-type" {
					got = append(got, diagnostic.Rule+"/"+diagnostic.Code)
				}
			}
			if len(got) != len(tc.want) || (len(got) == 1 && got[0] != tc.want[0]) {
				t.Fatalf("findings = %q, want %q", got, tc.want)
			}
		})
	}
}
