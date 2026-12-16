package suspicious

import (
	"fmt"
	"strings"

	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/functions"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/typecheck"
	"actionlint.kjanat.dev/v2/internal/model/rule"
)

var SwappedStartsWithEndsWithArgumentsRule = &define.Rule{
	Name:            "swapped-startswith-endswith-arguments",
	Description:     "Report startsWith and endsWith calls that search a string literal for a value",
	Category:        "suspicious",
	Subcategory:     "expressions",
	Recommended:     true,
	DefaultLevel:    "warn",
	SupportsActions: true,
	Scope:           rule.CompositeConfiguration,
	Explanation: "Report startsWith() and endsWith() calls with a string literal as the first argument and a computed value as the second. " +
		"Both functions search their first argument. Such a call tests whether the literal starts or ends with the value. " +
		"The comparison ignores case, and an empty or missing value matches every literal.",
	Help: "Pass the value first and the literal prefix or suffix second.",
	Examples: []rule.Example{rule.WorkflowExample("",
		"    timeout-minutes: ${{ case(startsWith('windows-', matrix.os), 10, 5) }}\n    strategy:\n      matrix:\n        os: [ubuntu-latest, windows-latest]\n",
		"    timeout-minutes: ${{ case(startsWith(matrix.os, 'windows-'), 10, 5) }}\n    strategy:\n      matrix:\n        os: [ubuntu-latest, windows-latest]\n")},
	DeclaredBy: "expression",
}

func SwappedStartsWithEndsWithArguments(root syntax.Node, calls typecheck.CheckedCalls) []*typecheck.Error {
	var findings []*typecheck.Error
	syntax.Visit(root, func(node, _ syntax.Node, entering bool) {
		call, ok := node.(*syntax.FuncCallNode)
		if !entering || !ok || len(call.Args) != 2 {
			return
		}
		var position, affix string
		switch strings.ToLower(call.Callee) {
		case "startswith":
			position, affix = "starts", "prefix"
		case "endswith":
			position, affix = "ends", "suffix"
		default:
			return
		}
		searched, literal := call.Args[0].(*syntax.StringNode)
		if !literal || isLiteralExpression(call.Args[1]) {
			return
		}
		facts, known := calls.CallOf(call)
		if !known || !facts.SignatureMatched || facts.Demand == functions.DemandSkipped {
			return
		}
		findings = append(findings, expressionFinding(
			call,
			"swapped-startswith-endswith-arguments",
			fmt.Sprintf("%s() tests whether the string literal %q %s with the second argument; "+
				"to test the second argument for the %s %q, swap the arguments",
				call.Callee, searched.Value, position, affix, searched.Value),
		))
	})
	return findings
}

func isLiteralExpression(node syntax.Node) bool {
	switch node.(type) {
	case *syntax.StringNode, *syntax.IntNode, *syntax.FloatNode, *syntax.BoolNode, *syntax.NullNode:
		return true
	}
	return false
}
