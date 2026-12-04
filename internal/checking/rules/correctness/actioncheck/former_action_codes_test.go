package actioncheck_test

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking/rules/correctness/actioncheck"
	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/rule"
)

func TestFormerActionCodesMatchProblemRules(t *testing.T) {
	t.Parallel()
	for code, want := range rule.FormerActionCodeRules() {
		if got, diagnosticCode := actioncheck.ProblemRule(actionmeta.ProblemCode(code)); got != want || diagnosticCode != code {
			t.Errorf("%s: ProblemRule gives %s/%s, split error names %s", code, got, diagnosticCode, want)
		}
	}
}
