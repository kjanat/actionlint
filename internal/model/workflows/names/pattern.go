package names

import (
	"actionlint.kjanat.dev/v2/internal/model/workflows/filterpattern"
)

func (n Inventory) Missing(pattern string) bool {
	if !n.complete {
		return false
	}
	matcher, problems := filterpattern.ParseFilterPattern(pattern, filterpattern.WorkflowNameFilterPattern)
	if len(problems) != 0 || matcher.Negated() {
		return false
	}
	for name := range n.values {
		if matcher.MatchString(name) {
			return false
		}
	}
	return true
}

func (n Inventory) ExcludesAll(patterns []string) bool {
	if !n.complete {
		return false
	}
	selected := make(map[string]bool)
	matched := false
	for _, pattern := range patterns {
		matcher, problems := filterpattern.ParseFilterPattern(pattern, filterpattern.WorkflowNameFilterPattern)
		if len(problems) != 0 {
			return false
		}
		for name := range n.values {
			if !matcher.MatchString(name) {
				continue
			}
			if matcher.Negated() {
				delete(selected, name)
			} else {
				selected[name] = true
				matched = true
			}
		}
	}
	return matched && len(selected) == 0
}
