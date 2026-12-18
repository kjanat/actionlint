// Package constantcondition tells whether a condition gives the same result on every run.
package constantcondition

import (
	"strings"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/evaluate"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/exprvalues"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/typecheck"
	"actionlint.kjanat.dev/v2/internal/model/contexts"
)

type Verdict uint8

const (
	Varies Verdict = iota
	AlwaysTruthy
	AlwaysFalsy
	// TextAroundExpression marks a value with characters outside ${{ }}, which GitHub reads as a string that is always true.
	TextAroundExpression
)

// Of returns the verdict on a condition and the source text of its constant expression.
func Of(value string) (Verdict, string) {
	expr, err, _ := syntax.ParseConditionExpression(value)
	if err != nil {
		return Varies, ""
	}
	if expr == nil {
		return TextAroundExpression, value
	}
	checker := typecheck.NewChecker(contexts.DefaultExpressionScope(), nil)
	if !checker.IsConstant(expr) {
		return Varies, ""
	}
	if _, errs := checker.Check(evaluate.EvaluateSubexpressions(expr)); len(errs) != 0 {
		return Varies, ""
	}
	constant, known := evaluate.ConditionConstantValue(expr)
	if !known {
		return Varies, ""
	}
	text := strings.TrimSpace(syntax.ConditionSource(value))
	if strings.HasPrefix(text, "${{") {
		text = strings.TrimSpace(text[3 : len(text)-2])
	}
	if exprvalues.ExpressionTruthy(constant) {
		return AlwaysTruthy, text
	}
	return AlwaysFalsy, text
}
