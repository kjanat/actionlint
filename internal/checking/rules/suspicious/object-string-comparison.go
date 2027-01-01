package suspicious

import (
	"fmt"
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/checking/define"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/exprtypes"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/exprvalues"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/typecheck"
	"actionlint.kjanat.dev/v2/internal/model/contexts/events"
	"actionlint.kjanat.dev/v2/internal/model/rule"
)

var ObjectStringComparisonRule = &define.Rule{
	Name:            "object-string-comparison",
	Description:     "Detect equality checks between an object and a string literal",
	Category:        "suspicious",
	Subcategory:     "expressions",
	Recommended:     true,
	DefaultLevel:    "error",
	SupportsActions: true,
	Scope:           rule.CompositeConfiguration,
	Explanation: "Report == and != between a known object and a string literal. " +
		"GitHub converts the object to NaN, so == is always false and != is always true. " +
		"Comparisons with an empty string or a string that converts to zero are accepted when the object can be null.",
	Help: "Compare a property of the object. Read github.event_name for the name of the event.",
	Examples: []rule.Example{rule.WorkflowExample("",
		"    if: github.event == 'push'\n",
		"    if: github.event_name == 'push'\n")},
	DeclaredBy: "expression",
}

// ObjectStringComparison reports comparisons whose result no runtime value can change.
// https://docs.github.com/en/actions/reference/workflows-and-actions/expressions#operators
func ObjectStringComparison(root syntax.Node, types typecheck.InferredTypes, evaluation typecheck.EvaluationResults) []*typecheck.Error {
	var findings []*typecheck.Error
	syntax.Visit(root, func(node, _ syntax.Node, entering bool) {
		comparison, ok := node.(*syntax.CompareOpNode)
		if !entering || !ok {
			return
		}
		object, text, ok := objectAndStringLiteral(comparison, types)
		if !ok {
			return
		}
		if _, reachable := evaluation.Result(comparison); !reachable {
			return
		}
		result := "false"
		if comparison.Kind == syntax.CompareOpNodeKindNotEq {
			result = "true"
		}
		advice := "Compare a property of the object"
		if isEventPayload(object) {
			advice = "github.event holds the event payload. Compare one of its properties"
			if readableEventName(text.Value) {
				advice = "github.event holds the event payload. Read the name of the event from github.event_name"
			}
		}
		findings = append(findings, expressionFinding(comparison, "object-string-comparison",
			fmt.Sprintf("comparing an object with a string using %s is always %s. %s", comparison.Kind, result, advice)))
	})
	return findings
}

// objectAndStringLiteral returns the operands of an equality check between a known object and a string
// literal when its result is fixed.
func objectAndStringLiteral(comparison *syntax.CompareOpNode, types typecheck.InferredTypes) (syntax.Node, *syntax.StringNode, bool) {
	if !comparison.Kind.IsEqualityOp() {
		return nil, nil, false
	}
	object := comparison.Left
	text, ok := comparison.Right.(*syntax.StringNode)
	if !ok {
		object = comparison.Right
		if text, ok = comparison.Left.(*syntax.StringNode); !ok {
			return nil, nil, false
		}
	}
	if operand, known := types.TypeOf(object); !known || operand.Kind() != exprtypes.KindObject {
		return nil, nil, false
	}
	// A property typed as an object is null when the event or matrix row lacks it, and null
	// converts to zero. github.event.pull_request != '' therefore checks for a pull request.
	if exprvalues.ToNumber(text.Value) == 0 && !isEventPayload(object) {
		return nil, nil, false
	}
	return object, text, true
}

func isEventPayload(node syntax.Node) bool {
	path, static := syntax.ReferencePath(node)
	return static && slices.Equal(path, []string{"github", "event"})
}

// readableEventName reports whether github.event_name can hold name. In a called workflow
// it holds the event of the caller.
// https://docs.github.com/en/actions/reference/workflows-and-actions/reusing-workflow-configurations#github-context
func readableEventName(name string) bool {
	name = strings.ToLower(name)
	_, known := events.AllWebhookTypes[name]
	return known && name != "workflow_call"
}
