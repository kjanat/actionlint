package evaluate

import (
	"math"
	"strings"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/functions"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/exprvalues"

	"actionlint.kjanat.dev/v2/internal/languages/runnerjson"
)

// ConditionConstantValue reports unknown for unsupported functions, ambiguous
// JSON members and mode-dependent serialization.
func ConditionConstantValue(expr syntax.Node) (any, bool) {
	return ExpressionValue(expr, nil)
}

// ExpressionValue keeps unknown variables unknown and treats absent properties
// of a known object as null.
func ExpressionValue(expr syntax.Node, variables func(string) (any, bool)) (any, bool) {
	result := Evaluate(expr, variables)
	return result.Value, result.State == exprvalues.EvaluationKnown
}

// Evaluate performs no name or type checks.
func Evaluate(expr syntax.Node, variables func(string) (any, bool)) exprvalues.EvaluationResult {
	return evaluation{variables: variables}.result(expr)
}

// ExpressionValueWithLookup looks up qualified context paths such as runner.os
// and falls back to object evaluation for unknown paths.
func ExpressionValueWithLookup(expr syntax.Node, lookup func(string) (any, bool)) (any, bool) {
	result := EvaluateWithLookup(expr, lookup)
	return result.Value, result.State == exprvalues.EvaluationKnown
}

func EvaluateWithLookup(expr syntax.Node, lookup func(string) (any, bool)) exprvalues.EvaluationResult {
	return evaluation{variables: lookup, properties: lookup}.result(expr)
}

// EvaluateWithNodeValues evaluates an expression with caller-supplied runtime values
// for individual nodes, such as a runner's status-check functions.
func EvaluateWithNodeValues(expr syntax.Node, lookup func(string) (any, bool), values map[syntax.Node]any) exprvalues.EvaluationResult {
	cache := make(map[syntax.Node]exprvalues.EvaluationResult, len(values))
	for node, value := range values {
		cache[node] = knownResult(value)
	}
	return evaluation{variables: lookup, properties: lookup, constants: cache}.result(expr)
}

func knownResult(value any) exprvalues.EvaluationResult {
	return exprvalues.EvaluationResult{State: exprvalues.EvaluationKnown, Value: value}
}

func unknownResult() exprvalues.EvaluationResult {
	return exprvalues.EvaluationResult{State: exprvalues.EvaluationUnknown}
}

func observedResult(value any, known bool) exprvalues.EvaluationResult {
	if known {
		return knownResult(value)
	}
	return unknownResult()
}

// EvaluateWithObjectOrder retains the order of object members produced by fromJSON.
func EvaluateWithObjectOrder(expr syntax.Node, lookup func(string) (any, bool), order runnerjson.ObjectOrder) exprvalues.EvaluationResult {
	return evaluation{variables: lookup, properties: lookup, order: order}.result(expr)
}

type evaluation struct {
	variables, properties func(string) (any, bool)
	constants             map[syntax.Node]exprvalues.EvaluationResult
	order                 runnerjson.ObjectOrder
}

func (e evaluation) result(expr syntax.Node) (result exprvalues.EvaluationResult) {
	if e.constants != nil {
		if cached, exists := e.constants[expr]; exists {
			return cached
		}
		defer func() { e.constants[expr] = result }()
	}
	if e.properties != nil {
		if reference := syntax.StaticReference(expr); strings.Contains(reference, ".") {
			if result, known := e.properties(reference); known {
				return knownResult(result)
			}
		}
	}
	switch n := expr.(type) {
	case *syntax.VariableNode:
		if e.variables == nil {
			return unknownResult()
		}
		return observedResult(e.variables(n.Name))
	case *syntax.ObjectDerefNode:
		receiver := e.result(n.Receiver)
		if receiver.State != exprvalues.EvaluationKnown {
			return receiver
		}
		return observedResult(constantProperty(receiver.Value, n.Property))
	case *syntax.IndexAccessNode:
		receiver := e.result(n.Operand)
		if receiver.State != exprvalues.EvaluationKnown {
			return receiver
		}
		index := e.result(n.Index)
		if index.State != exprvalues.EvaluationKnown {
			return index
		}
		if name, ok := index.Value.(string); ok {
			switch receiver.Value.(type) {
			case nil, map[string]any:
				return observedResult(constantProperty(receiver.Value, name))
			default:
				return unknownResult()
			}
		}
		if _, object := receiver.Value.(map[string]any); object {
			if name, ok := exprvalues.PredicateString(index.Value); ok {
				return observedResult(constantProperty(receiver.Value, name))
			}
		}
		if items, ok := receiver.Value.([]any); ok {
			if index, ok := index.Value.(float64); ok && !math.IsNaN(index) && !math.IsInf(index, 0) && math.Trunc(index) == index {
				if index < 0 || index >= float64(len(items)) {
					return knownResult(nil)
				}
				return knownResult(items[int(index)])
			}
		}
		return unknownResult()
	case *syntax.NullNode:
		return knownResult(nil)
	case *syntax.BoolNode:
		return knownResult(n.Value)
	case *syntax.IntNode:
		if n.Value == 0 && strings.HasPrefix(n.First.Value, "-") {
			return knownResult(math.Copysign(0, -1))
		}
		return knownResult(float64(n.Value))
	case *syntax.FloatNode:
		return knownResult(n.Value)
	case *syntax.StringNode:
		return knownResult(n.Value)
	case *syntax.NotOpNode:
		value := e.result(n.Operand)
		if value.State != exprvalues.EvaluationKnown {
			return value
		}
		return knownResult(!exprvalues.ExpressionTruthy(value.Value))
	case *syntax.LogicalOpNode:
		left := e.result(n.Left)
		if left.State != exprvalues.EvaluationKnown {
			return left
		}
		if exprvalues.ExpressionTruthy(left.Value) == (n.Kind == syntax.LogicalOpNodeKindOr) {
			return left
		}
		return e.result(n.Right)
	case *syntax.CompareOpNode:
		left := e.result(n.Left)
		if left.State != exprvalues.EvaluationKnown {
			return left
		}
		right := e.result(n.Right)
		if right.State != exprvalues.EvaluationKnown {
			return right
		}
		return observedResult(exprvalues.CompareConditionValues(n.Kind, left.Value, right.Value))
	case *syntax.FuncCallNode:
		function, found := functions.Builtins[strings.ToLower(n.Callee)]
		if !found {
			return unknownResult()
		}
		context := &functionContext{call: n, evaluation: e, results: make([]exprvalues.EvaluationResult, len(n.Args)), observed: make([]bool, len(n.Args))}
		return function.Evaluate(context)
	}
	return unknownResult()
}

func constantProperty(receiver any, name string) (any, bool) {
	object, ok := receiver.(map[string]any)
	if !ok {
		return nil, true
	}
	name = runnerjson.OrdinalIgnoreCaseKey(name)
	var value any
	found := false
	for key, item := range object {
		if runnerjson.OrdinalIgnoreCaseKey(key) != name {
			continue
		}
		if found {
			return nil, false
		}
		value, found = item, true
	}
	return value, true
}

type functionContext struct {
	call *syntax.FuncCallNode
	evaluation
	results  []exprvalues.EvaluationResult
	observed []bool
}

func (context *functionContext) ObjectOrder() runnerjson.ObjectOrder { return context.order }
func (context *functionContext) ArgumentCount() int                  { return len(context.call.Args) }

func (context *functionContext) Argument(index int) exprvalues.EvaluationResult {
	if !context.observed[index] {
		context.results[index] = context.result(context.call.Args[index])
		context.observed[index] = true
	}
	return context.results[index]
}
