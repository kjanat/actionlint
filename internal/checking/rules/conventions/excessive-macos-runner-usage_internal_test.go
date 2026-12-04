package conventions

import "testing"

func TestExpressionMayCancelInProgress(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		expression string
		want       bool
	}{
		{"${{ 'ci' }}", false},
		{"${{ 1 }}", false},
		{`${{ fromJSON('{"group":"ci"}') }}`, false},
		{`${{ fromJSON('{"group":"ci","cancel-in-progress":false}') }}`, false},
		{`${{ fromJSON('{"group":"ci","cancel-in-progress":"true"}') }}`, false},
		{`${{ fromJSON('{"group":"ci","cancel-in-progress":true}') }}`, true},
		{"${{ vars.CONCURRENCY }}", true},
		{"${{ ( }}", true},
	} {
		if got := expressionMayCancelInProgress(tc.expression); got != tc.want {
			t.Errorf("%s: may cancel = %t, want %t", tc.expression, got, tc.want)
		}
	}
}
