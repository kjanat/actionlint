package correctness

import (
	"fmt"
	"strings"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/exprtypes"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/functions"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/typecheck"
	"actionlint.kjanat.dev/v2/internal/languages/messages"
)

// ObjectArgumentsReadAsText reports an object passed where contains, startsWith or endsWith reads
// text. The runner gives false for such a call (Contains.cs, StartsWith.cs).
func ObjectArgumentsReadAsText(root syntax.Node, calls typecheck.CheckedCalls) []*typecheck.Error {
	var findings []*typecheck.Error
	syntax.Visit(root, func(node, _ syntax.Node, entering bool) {
		call, isCall := node.(*syntax.FuncCallNode)
		if entering || !isCall {
			return
		}
		accepted := "a string"
		switch strings.ToLower(call.Callee) {
		case "contains":
			accepted = "a string, or an array as the first argument"
		case "startswith", "endswith":
		default:
			return
		}
		facts, known := calls.CallOf(call)
		if !known || !facts.SignatureMatched || facts.Demand == functions.DemandSkipped {
			return
		}
		for index, argument := range facts.Arguments {
			if argument.Demand == functions.DemandSkipped || argument.Conversion != functions.ConversionUnavailable || argument.Source.Kind() != exprtypes.KindObject {
				continue
			}
			span := syntax.ExpressionSpan(call.Args[index])
			findings = append(findings, &typecheck.Error{
				Rule: "expression-type", Code: "argument-type",
				Message: fmt.Sprintf("%s argument of %s() is an object of type %s, and the function gives false for an object. pass %s", messages.Ordinal(index+1), call.Callee, argument.Source, accepted),
				Offset:  span.Start, EndOffset: span.End, Position: span.Position,
			})
		}
	})
	return findings
}
