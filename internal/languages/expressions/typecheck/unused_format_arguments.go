package typecheck

import (
	"fmt"
	"strings"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/exprvalues"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/functions"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
)

func UnusedFormatArguments(root syntax.Node, calls CheckedCalls) []*Error {
	var findings []*Error
	syntax.Visit(root, func(node, _ syntax.Node, entering bool) {
		call, ok := node.(*syntax.FuncCallNode)
		if entering || !ok || !strings.EqualFold(call.Callee, "format") {
			return
		}
		facts, known := calls.CallOf(call)
		if !known || !facts.SignatureMatched || facts.Demand == functions.DemandSkipped {
			return
		}
		first := facts.Arguments[0].Value
		format, isString := first.Value.(string)
		if first.State != exprvalues.EvaluationKnown || !isString {
			return
		}
		count := len(facts.Arguments) - 1
		plan := functions.PlanFormat(format, count)
		for index := range count {
			if plan.References(index) {
				continue
			}
			unused := syntax.ExpressionSpan(call.Args[index+1])
			findings = append(findings, &Error{Rule: unusedFormatArgument.rule, Code: unusedFormatArgument.code, Message: fmt.Sprintf("format string %q does not contain placeholder {%d}. remove argument which is unused in the format string", format, index), Offset: unused.Start, EndOffset: unused.End, Position: unused.Position, Advisory: true})
		}
	})
	return findings
}
