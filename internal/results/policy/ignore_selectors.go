package policy

import (
	"fmt"
	"strings"

	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/results"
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
	for _, selector := range selectors.selectors {
		if rules.ResolveAlias(selector) == rules.ResolveAlias(diagnostic.Rule) || diagnostic.Code != "" && selector == diagnostic.Code {
			return true
		}
		name, code, qualified := strings.Cut(selector, "/")
		if qualified && rules.ResolveAlias(name) == rules.ResolveAlias(diagnostic.Rule) && code == diagnostic.Code {
			return true
		}
	}
	return false
}
