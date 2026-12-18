package checking_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

// The runner reads '+' and a '.' where a value can start as the start of a number token, so
// .x and +x are numbers it cannot read.
// https://github.com/actions/runner/blob/f9900d85bf95e738c59bb801af4757eac7c1cc26/src/Sdk/DTExpressions2/Expressions2/Tokens/LexicalAnalyzer.cs#L86-L107
func TestUnreadableNumberTokenIsAnExpressionSyntaxFinding(t *testing.T) {
	t.Parallel()
	for _, condition := range []string{".x", "+x", "github.actor == .x"} {
		t.Run(condition, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{".github/workflows/ci.yml": "on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - if: ${{ " + condition + " }}\n        run: echo\n"}
			actual := findingsOfRules(t, files, []string{".github/workflows/ci.yml"}, "expression-syntax")
			expected := []string{".github/workflows/ci.yml expression-syntax/invalid-syntax at \"- if: ${{ " + condition + " }}\""}
			if diff := cmp.Diff(expected, actual); diff != "" {
				t.Errorf("findings (-expected +actual):\n%s", diff)
			}
		})
	}
}
