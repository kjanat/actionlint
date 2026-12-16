package constantcondition_test

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking/rules/correctness/constantcondition"
)

func TestVerdictOnACondition(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, value string
		verdict     constantcondition.Verdict
		text        string
	}{
		{"literal true", "true", constantcondition.AlwaysTruthy, "true"},
		{"wrapped comparison of constants", "${{ 1 == 2 }}", constantcondition.AlwaysFalsy, "1 == 2"},
		{"text after the expression", "${{ false }} x", constantcondition.TextAroundExpression, "${{ false }} x"},
		{"context value", "github.ref == 'refs/heads/main'", constantcondition.Varies, ""},
		{"status function", "always()", constantcondition.Varies, ""},
		{"syntax error", "1 ==", constantcondition.Varies, ""},
		{"constant with a type error", "fromJSON(1, 2)", constantcondition.Varies, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if verdict, text := constantcondition.Of(tc.value); verdict != tc.verdict || text != tc.text {
				t.Fatalf("Of(%q) = %d, %q; want %d, %q", tc.value, verdict, text, tc.verdict, tc.text)
			}
		})
	}
}
