package policy

import (
	"fmt"
	"strings"

	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/suppression"
)

// IgnoreSelectors matches a bare diagnostic code from any rule.
type IgnoreSelectors struct {
	selectors []string
}

func CompileIgnoreSelectors(values []string) (IgnoreSelectors, error) {
	for _, value := range values {
		name, code, qualified := strings.Cut(value, "/")
		if name == "" || strings.ContainsAny(value, " \t\r\n,") || qualified && code == "" {
			return IgnoreSelectors{}, fmt.Errorf("invalid --ignore selector %q: use a rule name, diagnostic code, or rule/code", value)
		}
		if err := rule.SplitRuleError(value); err != nil {
			return IgnoreSelectors{}, fmt.Errorf("invalid --ignore selector %q: %w", value, err)
		}
	}
	return IgnoreSelectors{selectors: append([]string(nil), values...)}, nil
}

func (selectors IgnoreSelectors) matches(rules configuration.RuleSet, diagnostic results.Diagnostic) bool {
	names := rules.Names()
	isRuleOfDiagnostic := suppression.KnownRulePredicate([]string{diagnostic.Rule}, names)
	for _, selector := range selectors.selectors {
		if diagnostic.Code != "" && selector == diagnostic.Code {
			return true
		}
		if suppression.ParseSelector(selector, isRuleOfDiagnostic).MatchesDiagnostic(names, diagnostic.Rule, diagnostic.Code) {
			return true
		}
	}
	return false
}
