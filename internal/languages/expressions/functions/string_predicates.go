package functions

import (
	"strings"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/exprvalues"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/languages/runnerjson"
)

func IsStringPredicate(name string) bool {
	switch strings.ToLower(name) {
	case "contains", "startswith", "endswith":
		return true
	default:
		return false
	}
}

func evaluateContains(context EvaluationContext) exprvalues.EvaluationResult {
	return evaluatePredicate(context, "contains")
}

func evaluateStartsWith(context EvaluationContext) exprvalues.EvaluationResult {
	return evaluatePredicate(context, "startswith")
}

func evaluateEndsWith(context EvaluationContext) exprvalues.EvaluationResult {
	return evaluatePredicate(context, "endswith")
}

func evaluatePredicate(context EvaluationContext, operation string) exprvalues.EvaluationResult {
	first := context.Argument(0)
	if first.State != exprvalues.EvaluationKnown {
		return first
	}
	if items, array := first.Value.([]any); array && operation == "contains" {
		if len(items) == 0 {
			return knownValue(false)
		}
		second := context.Argument(1)
		if second.State != exprvalues.EvaluationKnown {
			return second
		}
		known := true
		for _, item := range items {
			equal, comparisonKnown := exprvalues.CompareConditionValues(syntax.CompareOpNodeKindEq, item, second.Value)
			if comparisonKnown && equal {
				return knownValue(true)
			}
			known = known && comparisonKnown
		}
		if !known {
			return unknownValue()
		}
		return knownValue(false)
	}
	switch first.Value.(type) {
	case []any, map[string]any:
		return knownValue(false)
	}
	second := context.Argument(1)
	if second.State != exprvalues.EvaluationKnown {
		return second
	}
	switch second.Value.(type) {
	case []any, map[string]any:
		return knownValue(false)
	}
	left, leftKnown := exprvalues.PredicateString(first.Value)
	right, rightKnown := exprvalues.PredicateString(second.Value)
	if !leftKnown || !rightKnown {
		return unknownValue()
	}
	match := strings.HasSuffix
	switch operation {
	case "contains":
		match = strings.Contains
	case "startswith":
		match = strings.HasPrefix
	}
	value, known := runnerjson.CompareOrdinalIgnoreCase(left, right, match)
	if !known {
		return unknownValue()
	}
	return knownValue(value)
}
