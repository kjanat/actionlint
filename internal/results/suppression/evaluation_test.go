package suppression

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/model/rule"
)

func TestEvaluationPolicyAndDeclarationRanges(t *testing.T) {
	t.Parallel()
	const source = "run: | # actionlint:ignore expression,shellcheck -- reviewed\n  echo first\n  echo second\nnext: value\n"
	directives, invalid := ParseInlineSuppressions([]byte(source), []string{"expression", "shellcheck"}, rule.Names{})
	if len(invalid) != 0 || len(directives) != 1 {
		t.Fatalf("invalid block directive: %+v, %+v", directives, invalid)
	}
	for _, tc := range []struct {
		name     string
		decision Decision
	}{
		{"allowed", Decision{Suppress: true}},
		{"report exception", Decision{Suppress: true, Report: true}},
		{"retain violation", Decision{}},
		{"report both", Decision{Report: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result, reports := Evaluate(directives, func(rule string) Decision {
				if rule == "expression" {
					return tc.decision
				}
				return Decision{Suppress: true}
			}, rule.Names{})
			for _, extent := range [][2]int{{1, 1}, {2, 2}, {3, 3}, {2, 4}} {
				if got := result.Suppresses("expression", sourcetext.LineRange{First: extent[0], Last: extent[1]}); got != tc.decision.Suppress {
					t.Fatalf("origin %v: suppressed=%v, want %v", extent, got, tc.decision.Suppress)
				}
			}
			if result.Suppresses("expression", sourcetext.LineRange{First: 4, Last: 4}) || result.Suppresses("other", sourcetext.LineRange{First: 2, Last: 2}) {
				t.Fatal("exception escaped its declaration or rule")
			}
			if !result.Suppresses("shellcheck", sourcetext.LineRange{First: 2, Last: 2}) {
				t.Fatal("restriction on one rule changed another rule")
			}
			wantReports := 0
			if tc.decision.Report {
				wantReports = 1
			}
			if len(reports) != wantReports {
				t.Fatalf("policy diagnostics: %+v", reports)
			}
			if wantReports != 0 && (reports[0].Rule != "forbidden-suppression" || reports[0].Start.Line != 1 || reports[0].Message != "inline suppression of expression is disallowed by policy.forbidden-suppression") {
				t.Fatalf("lost policy diagnostic identity: %+v", reports)
			}
		})
	}
}

func TestInvalidDirectiveDoesNotSuppress(t *testing.T) {
	t.Parallel()
	for _, source := range []string{
		"run: echo ok # actionlint:ignore expression/ -- reviewed",
		"run: echo ok # actionlint:ignore expression --",
		"run: echo ok # actionlint:ignore-next-line expression -- reviewed",
		"# actionlint-ignore expression -- reviewed\nrun: echo ok",
		"# ignore[expression] -- reviewed\nrun: echo ok",
		"# ignore expression -- reviewed\nrun: echo ok",
	} {
		directives, invalid := ParseInlineSuppressions([]byte(source), []string{"expression"}, rule.Names{})
		if len(directives) != 0 || len(invalid) != 1 || invalid[0].Rule != "inline-suppression" {
			t.Fatalf("invalid directive accepted: %q: %+v, %+v", source, directives, invalid)
		}
		if evaluation, _ := Evaluate(directives, nil, rule.Names{}); evaluation.Suppresses("expression", sourcetext.LineRange{First: 1, Last: 1}) {
			t.Fatalf("invalid directive hid a finding: %q", source)
		}
	}
}
