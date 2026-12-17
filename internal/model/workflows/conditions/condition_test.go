package conditions

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"

	"actionlint.kjanat.dev/v2/internal/model/contexts/value"
)

func TestStepCanRunAfterFailure(t *testing.T) {
	t.Parallel()
	if CanRunAfterFailure(value.Value{}) {
		t.Fatal("missing condition must require success")
	}
	for _, tc := range []struct {
		condition string
		want      bool
	}{
		{"", false},
		{"   ", false},
		{"${{ '' }}", false},
		{"${{ null }}", false},
		{"failure()", true},
		{"${{ failure() }}", true},
		{"${{ 'failure()' }}", true},
		{"${{ 'always()' }}", true},
		{"${{ 'cancelled()' }}", true},
		{"${{ '!success()' }}", true},
		{"${{ 'FAILURE()' }}", true},
		{"${{ 'success() || failure()' }}", true},
		{"${{ 'success()' }}", false},
		{"${{ 'success() && always()' }}", false},
		{"${{ contains(github.event_name, 'failure()') }}", false},
		{"${{ format('failure()') }}", false},
		{"${{ 'failure(' }}", true},
		{"${{ failure( }}", true},
		{"before ${{ failure() }}", true},
	} {
		t.Run(tc.condition, func(t *testing.T) {
			t.Parallel()
			if got := CanRunAfterFailure(value.Condition(tc.condition, value.Origin{})); got != tc.want {
				t.Fatalf("stepCanRunAfterFailure() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestInvocationCondition(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		condition      string
		enabled, known bool
	}{
		{"success() && failure()", false, true},
		{"${{ success() && failure() }}", false, true},
		{"true", true, true},
		{"${{ false }}", false, true},
		{"toJSON(false)", true, true},
		{"toJSON(null)", true, true},
		{"toJSON('')", true, true},
		{`toJSON(false) == 'false'`, true, true},
		{`contains(toJSON('hello'), 'hell')`, true, true},
		{`join(fromJSON('[{}, ""]'), '')`, true, true},
		{`join(fromJSON('[[], ""]'), '')`, true, true},
		{`join(fromJSON('{}'))`, false, true},
		{"case(true, false, true)", false, true},
		{"case(false, false, true)", true, true},
		{"case(false, true, true, false, true)", false, true},
		{"case(false, true, false, true, false)", false, true},
		{"case(true, false, inputs.enabled)", false, true},
		{"case(inputs.enabled, false, true)", false, false},
		{"success()", true, true},
		{"success() || failure()", false, false},
		{"success() && github.event_name == 'push'", false, false},
		{`fromJSON('{"bad"') && false`, false, false},
		{`false && fromJSON('{"bad"')`, false, true},
		{`fromJSON('{"bad"') || true`, false, false},
		{`success() && false`, false, true},
		{"0xffffffff == -1", true, true},
		// https://github.com/kjanat/actionlint-rs/actions/runs/50149528826
		{"NaN", false, true},
		// https://github.com/kjanat/actionlint-rs/actions/runs/50149528650
		{"NaN == NaN", false, true},
		// https://github.com/kjanat/actionlint-rs/actions/runs/50149529884
		{"NaN != NaN", true, true},
	} {
		t.Run(tc.condition, func(t *testing.T) {
			t.Parallel()
			enabled, known := Condition(value.Condition(tc.condition, value.Origin{}))
			if enabled != tc.enabled || known != tc.known {
				t.Fatalf("invocationCondition() = %v, %v; want %v, %v", enabled, known, tc.enabled, tc.known)
			}
		})
	}
}

func TestJobInvocationCondition(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		condition      string
		dependencies   bool
		enabled, known bool
	}{
		{"failure()", false, false, true},
		{"failure() && github.event_name == 'push'", false, false, true},
		{"failure()", true, false, false},
		{"failure() && cancelled()", true, false, false},
		{"cancelled()", false, false, false},
		{"!success()", false, false, false},
		{"failure() || cancelled()", false, false, false},
		{"success()", false, true, true},
		{"case(true, false, true)", false, false, true},
		{"case(true, false, true)", true, false, true},
		{"case(false, false, true)", true, true, true},
		{`fromJSON('{"bad"') && false`, false, false, false},
		{`false && fromJSON('{"bad"')`, false, false, true},
	} {
		t.Run(tc.condition, func(t *testing.T) {
			t.Parallel()
			enabled, known := JobCondition(value.Condition(tc.condition, value.Origin{}), tc.dependencies)
			if enabled != tc.enabled || known != tc.known {
				t.Fatalf("jobInvocationCondition() = %v, %v; want %v, %v", enabled, known, tc.enabled, tc.known)
			}
		})
	}
}

func TestConditionNeverRuns(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		expression string
		never      bool
	}{
		{"success() && failure()", true},
		{"failure() && success()", true},
		{"SUCCESS() && FAILURE()", true},
		{"success() && !success()", true},
		{"cancelled() && !cancelled()", true},
		{"!always()", true},
		{"github.event_name == 'push' && success() && failure()", true},
		{"false && github.event_name == 'push'", true},
		{"(success() && failure()) || false", true},
		{"success() || failure()", false},
		{"!success() && !failure()", false},
		{"success() && cancelled()", false},
		{"failure() && cancelled()", false},
		{"success() && github.event_name == 'push'", false},
		{"(success() && failure()) || github.event_name == 'push'", false},
		{"success('unexpected') && failure()", false},
		{"fromJSON(inputs.enabled)", false},
		{"!0 && 'false'", false},
		{"'' || null", true},
		{"NaN", true},
		{"NaN || false", true},
		{"Infinity", false},
		{"always()", false},
		{`fromJSON('{"bad"') && success() && failure()`, false},
		{`success() && failure() && fromJSON('{"bad"')`, true},
	} {
		t.Run(tc.expression, func(t *testing.T) {
			t.Parallel()
			expression := syntax.ParseAssignedExpression("${{ " + tc.expression + " }}")
			if expression == nil {
				t.Fatal("invalid test expression")
			}
			if got := NeverRuns(expression); got != tc.never {
				t.Errorf("conditionNeverRuns() = %v, want %v", got, tc.never)
			}
		})
	}
	if NeverRuns(nil) {
		t.Error("missing expression must remain unknown")
	}
}
