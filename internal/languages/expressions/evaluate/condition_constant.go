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
	return expressionResult(expr, variables, nil, nil)
}

// ExpressionValueWithLookup looks up qualified context paths such as runner.os
// and falls back to object evaluation for unknown paths.
func ExpressionValueWithLookup(expr syntax.Node, lookup func(string) (any, bool)) (any, bool) {
	result := EvaluateWithLookup(expr, lookup)
	return result.Value, result.State == exprvalues.EvaluationKnown
}

func EvaluateWithLookup(expr syntax.Node, lookup func(string) (any, bool)) exprvalues.EvaluationResult {
	return expressionResult(expr, lookup, lookup, nil)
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

func expressionResult(expr syntax.Node, variables, properties func(string) (any, bool), constants map[syntax.Node]exprvalues.EvaluationResult) (result exprvalues.EvaluationResult) {
	if constants != nil {
		if cached, exists := constants[expr]; exists {
			return cached
		}
		defer func() { constants[expr] = result }()
	}
	if properties != nil {
		if reference := syntax.StaticReference(expr); strings.Contains(reference, ".") {
			if result, known := properties(reference); known {
				return knownResult(result)
			}
		}
	}
	switch n := expr.(type) {
	case *syntax.VariableNode:
		if variables == nil {
			return unknownResult()
		}
		return observedResult(variables(n.Name))
	case *syntax.ObjectDerefNode:
		receiver := expressionResult(n.Receiver, variables, properties, constants)
		if receiver.State != exprvalues.EvaluationKnown {
			return receiver
		}
		return observedResult(constantProperty(receiver.Value, n.Property))
	case *syntax.IndexAccessNode:
		receiver := expressionResult(n.Operand, variables, properties, constants)
		if receiver.State != exprvalues.EvaluationKnown {
			return receiver
		}
		switch receiver.Value.(type) {
		case []any, map[string]any:
		default:
			return knownResult(nil)
		}
		index := expressionResult(n.Index, variables, properties, constants)
		if index.State != exprvalues.EvaluationKnown {
			return index
		}
		return indexResult(receiver.Value, index.Value)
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
		value := expressionResult(n.Operand, variables, properties, constants)
		if value.State != exprvalues.EvaluationKnown {
			return value
		}
		return knownResult(!exprvalues.ExpressionTruthy(value.Value))
	case *syntax.LogicalOpNode:
		left := expressionResult(n.Left, variables, properties, constants)
		if left.State != exprvalues.EvaluationKnown {
			return left
		}
		if exprvalues.ExpressionTruthy(left.Value) == (n.Kind == syntax.LogicalOpNodeKindOr) {
			return left
		}
		return expressionResult(n.Right, variables, properties, constants)
	case *syntax.CompareOpNode:
		left := expressionResult(n.Left, variables, properties, constants)
		if left.State != exprvalues.EvaluationKnown {
			return left
		}
		right := expressionResult(n.Right, variables, properties, constants)
		if right.State != exprvalues.EvaluationKnown {
			return right
		}
		return observedResult(exprvalues.CompareConditionValues(n.Kind, left.Value, right.Value))
	case *syntax.FuncCallNode:
		function, found := functions.Builtins[strings.ToLower(n.Callee)]
		if !found {
			return unknownResult()
		}
		context := &functionContext{call: n, variables: variables, properties: properties, constants: constants, results: make([]exprvalues.EvaluationResult, len(n.Args)), observed: make([]bool, len(n.Args))}
		return function.Evaluate(context)
	}
	return unknownResult()
}

// The runner returns null for a receiver that is no array or object without evaluating the index.
// It converts the index of an array to a number and floors it, and the index of an object to a
// string. A collection index finds nothing.
// https://github.com/actions/runner/blob/f9900d85bf95e738c59bb801af4757eac7c1cc26/src/Sdk/DTExpressions2/Expressions2/Sdk/Operators/Index.cs#L238-L267
func indexResult(receiver, index any) exprvalues.EvaluationResult {
	_, indexIsArray := index.([]any)
	_, indexIsObject := index.(map[string]any)
	switch receiver := receiver.(type) {
	case map[string]any:
		if indexIsArray || indexIsObject {
			return knownResult(nil)
		}
		name, known := exprvalues.PredicateString(index)
		if !known {
			return unknownResult()
		}
		return observedResult(constantProperty(receiver, name))
	case []any:
		position := exprvalues.ToNumber(index)
		if math.IsNaN(position) || position < 0 || math.Floor(position) > math.MaxInt32 {
			return knownResult(nil)
		}
		if position := int(math.Floor(position)); position < len(receiver) {
			return knownResult(receiver[position])
		}
		return knownResult(nil)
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
	call       *syntax.FuncCallNode
	variables  func(string) (any, bool)
	properties func(string) (any, bool)
	constants  map[syntax.Node]exprvalues.EvaluationResult
	results    []exprvalues.EvaluationResult
	observed   []bool
}

func (context *functionContext) ArgumentCount() int { return len(context.call.Args) }
func (context *functionContext) Argument(index int) exprvalues.EvaluationResult {
	if !context.observed[index] {
		context.results[index] = expressionResult(context.call.Args[index], context.variables, context.properties, context.constants)
		context.observed[index] = true
	}
	return context.results[index]
}
