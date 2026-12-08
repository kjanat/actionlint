package runners

import (
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/evaluate"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/model/contexts/value"
	"actionlint.kjanat.dev/v2/internal/model/runners/runnerapi"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/matrix"
)

func Selectors(job workflows.BoundJob) []runnerapi.Selector {
	alternatives := selectorAlternatives(job)
	if alternatives == nil {
		return nil
	}
	selectors := make([]runnerapi.Selector, len(alternatives))
	for index, alternative := range alternatives {
		selectors[index] = alternative.Selector
	}
	return selectors
}

type Alternative struct {
	Selector    runnerapi.Selector
	Matrix      matrix.Combination
	AnswerIndex int
	MatrixKnown bool
}

// Alternatives leaves the provider's request and certainty unchanged for a matrix unrelated to runs-on.
func Alternatives(job workflows.BoundJob) []Alternative {
	alternatives := selectorAlternatives(job)
	for index := range alternatives {
		alternatives[index].AnswerIndex = index
		alternatives[index].MatrixKnown = !alternatives[index].Selector.Incomplete && hasMatrixReference(workflows.RunnerSelection(job.RunsOn))
	}
	if len(alternatives) == 0 || hasMatrixReference(workflows.RunnerSelection(job.RunsOn)) {
		return alternatives
	}
	rows, complete := workflows.MatrixResolution(job.Strategy).Combinations(256)
	if !complete {
		return alternatives
	}
	result := make([]Alternative, 0, len(alternatives)*len(rows))
	for _, alternative := range alternatives {
		for _, row := range rows {
			result = append(result, Alternative{Selector: cloneSelector(alternative.Selector), Matrix: row, AnswerIndex: alternative.AnswerIndex, MatrixKnown: true})
		}
	}
	return result
}

func selectorAlternatives(job workflows.BoundJob) []Alternative {
	if !job.Present() || job.RunsOn == nil {
		return nil
	}
	selection := workflows.RunnerSelection(job.RunsOn)
	if !hasMatrixReference(selection) {
		choices := literalSelections(selection)
		result := make([]Alternative, 0, len(choices))
		for _, choice := range choices {
			result = append(result, Alternative{Selector: selectorFor(choice, matrix.Combination{}, false)})
		}
		return result
	}
	strategy := workflows.MatrixResolution(job.Strategy)
	combinations, complete := strategy.Combinations(256)
	if complete {
		if len(combinations) == 0 {
			combinations = []matrix.Combination{{}}
		}
		result := make([]Alternative, 0, len(combinations))
		for _, combination := range combinations {
			result = append(result, Alternative{Selector: selectorFor(selection, combination, false), Matrix: combination})
		}
		return result
	}
	result := []Alternative{{Selector: selectorFor(selection, matrix.Combination{}, true)}}
	for _, candidate := range selectionValues(selection) {
		property := runnerMatrixProperty(candidate.Source())
		if property == "" {
			continue
		}
		reachable := strategy.ReachableAfterExcludes(property)
		for _, item := range reachable.Values {
			combination := (matrix.Combination{}).With(property, item)
			result = append(result, Alternative{Selector: selectorFor(selection, combination, true), Matrix: combination})
		}
	}
	return result
}

func literalSelections(selection value.Value) []value.Value {
	if !selection.Known() || selection.Kind() != value.Object {
		if choices, expanded := literalChoices(selection); expanded {
			return choices
		}
		return []value.Value{selection}
	}
	labels, ok := selection.Prop("labels")
	if !ok {
		return []value.Value{selection}
	}
	choices, expanded := literalChoices(labels)
	if !expanded {
		return []value.Value{selection}
	}
	result := make([]value.Value, 0, len(choices))
	for _, choice := range choices {
		var props []value.Prop
		for name, prop := range selection.Props() {
			if strings.EqualFold(name, "labels") {
				prop = choice
			}
			props = append(props, value.Prop{Name: name, Value: prop})
		}
		result = append(result, value.Map(selection.Origin(), props...))
	}
	return result
}

func literalChoices(candidate value.Value) ([]value.Value, bool) {
	if candidate.State() != value.Dynamic {
		return nil, false
	}
	expression := syntax.ParseAssignedExpression(candidate.Source())
	if expression == nil || referencesMatrixRow(expression) {
		return nil, false
	}
	texts, complete := evaluate.StringAlternatives(expression)
	if !complete {
		return nil, false
	}
	choices := make([]value.Value, 0, len(texts))
	for _, text := range texts {
		choices = append(choices, value.FromJSON(text, candidate.Origin()))
	}
	return choices, true
}

func referencesMatrixRow(expression syntax.Node) bool {
	return referencesContext(expression, "matrix", "strategy")
}

func referencesContext(expression syntax.Node, names ...string) bool {
	found := false
	syntax.Visit(expression, func(node, _ syntax.Node, entering bool) {
		if variable, ok := node.(*syntax.VariableNode); entering && ok && slices.ContainsFunc(names, func(name string) bool { return strings.EqualFold(variable.Name, name) }) {
			found = true
		}
	})
	return found
}

func selectorFor(selection value.Value, combination matrix.Combination, incomplete bool) runnerapi.Selector {
	result := runnerapi.Selector{Incomplete: incomplete}
	candidate := selection
	if selection.Known() && selection.Kind() == value.Object {
		if group, ok := selection.Prop("group"); ok {
			constraint := groupConstraint(group, combination)
			result.Group = &constraint
			if _, unresolved := constraint.Value.(runnerapi.Expression); unresolved {
				result.Incomplete = true
			}
		}
		labels, ok := selection.Prop("labels")
		if !ok {
			result.Incomplete = result.Incomplete || result.Group == nil
			return result
		}
		candidate = labels
	}
	resolved, ok := resolveMatrixValue(candidate, combination)
	if !ok {
		result.Incomplete = true
		if selection.Kind() == value.Object {
			result.Labels = []runnerapi.Constraint{selectorConstraint(candidate, combination)}
		} else {
			result.Expression = candidate.Source()
		}
		return result
	}
	if resolved.Known() && resolved.Kind() == value.Object {
		if result.Group == nil {
			if group, ok := resolved.Prop("group"); ok {
				constraint := groupConstraint(group, combination)
				result.Group = &constraint
				if _, unresolved := constraint.Value.(runnerapi.Expression); unresolved {
					result.Incomplete = true
				}
			}
		}
	}
	constraints, valid := constraintsFor(resolved, hasMatrixReference(candidate), combination)
	if !valid {
		result.Incomplete = true
		if selection.Kind() == value.Object {
			result.Labels = []runnerapi.Constraint{selectorConstraint(candidate, combination)}
		} else {
			result.Expression = candidate.Source()
		}
		return result
	}
	result.Labels = constraints
	if len(constraints) == 0 && result.Group == nil {
		result.Incomplete = true
	}
	for _, constraint := range constraints {
		if _, unresolved := constraint.Value.(runnerapi.Expression); unresolved {
			result.Incomplete = true
		}
	}
	return result
}

func selectorConstraint(source value.Value, combination matrix.Combination) runnerapi.Constraint {
	resolved, ok := resolveMatrixValue(source, combination)
	if ok {
		if text, scalar := resolved.ScalarString(); scalar {
			return runnerapi.Constraint{Value: runnerapi.Literal(text), Position: resolved.Origin().Span.Start}
		}
	}
	constraint := runnerapi.Constraint{Value: runnerapi.Expression(source.Source()), Position: source.Origin().Span.Start}
	return constraint
}

func groupConstraint(source value.Value, combination matrix.Combination) runnerapi.Constraint {
	if source.Kind() == value.Null {
		return runnerapi.Constraint{Value: runnerapi.Expression(source.Source()), Position: source.Origin().Span.Start}
	}
	return selectorConstraint(source, combination)
}

func resolveMatrixValue(source value.Value, combination matrix.Combination) (value.Value, bool) {
	if property := runnerMatrixProperty(source.Source()); property != "" {
		if item, ok := combination.Get(property); ok {
			return item, true
		}
	}
	if source.Known() {
		return source, true
	}
	if expression := matrixExpression(source); expression != nil && matrixPropertiesPresent(expression, combination) {
		if result, known := evaluate.ExpressionValue(expression, combination.LookupExpressionVariable); known {
			return value.FromJSON(result, source.Origin()), true
		}
	}
	return value.Value{}, false
}

func matrixExpression(candidate value.Value) syntax.Node {
	if candidate.State() != value.Dynamic {
		return nil
	}
	expression := syntax.ParseAssignedExpression(candidate.Source())
	if expression == nil || !referencesContext(expression, "matrix") {
		return nil
	}
	return expression
}

func matrixPropertiesPresent(expression syntax.Node, combination matrix.Combination) bool {
	accessed, present := false, true
	syntax.Visit(expression, func(node, _ syntax.Node, entering bool) {
		var receiver syntax.Node
		var property string
		switch reference := node.(type) {
		case *syntax.ObjectDerefNode:
			receiver, property = reference.Receiver, reference.Property
		case *syntax.IndexAccessNode:
			key, literal := reference.Index.(*syntax.StringNode)
			if !literal {
				return
			}
			receiver, property = reference.Operand, key.Value
		default:
			return
		}
		if context, variable := receiver.(*syntax.VariableNode); entering && variable && strings.EqualFold(context.Name, "matrix") {
			_, found := combination.Get(property)
			accessed, present = true, present && found
		}
	})
	return accessed && present
}

func constraintsFor(candidate value.Value, nullIsLabel bool, combination matrix.Combination) ([]runnerapi.Constraint, bool) {
	if candidate.Known() && candidate.Kind() == value.Object {
		labels, ok := candidate.Prop("labels")
		if !ok {
			return nil, false
		}
		candidate = labels
	}
	var values []value.Value
	if candidate.Known() && candidate.Kind() == value.Array {
		values = slices.Collect(candidate.Items())
	} else {
		values = []value.Value{candidate}
	}
	result := make([]runnerapi.Constraint, 0, len(values))
	for _, item := range values {
		if item.Kind() == value.Null && !nullIsLabel {
			continue
		}
		resolved, ok := resolveMatrixValue(item, combination)
		if !ok {
			result = append(result, selectorConstraint(item, combination))
			continue
		}
		text, ok := resolved.ScalarString()
		if !ok {
			result = append(result, selectorConstraint(item, combination))
			continue
		}
		result = append(result, runnerapi.Constraint{Value: runnerapi.Literal(text), Position: resolved.Origin().Span.Start})
	}
	return result, true
}

func selectionValues(selection value.Value) []value.Value {
	candidate := selection
	if selection.Known() && selection.Kind() == value.Object {
		labels, ok := selection.Prop("labels")
		if !ok {
			return nil
		}
		candidate = labels
	}
	if candidate.Known() && candidate.Kind() == value.Array {
		return slices.Collect(candidate.Items())
	}
	if candidate.State() == value.Missing {
		return nil
	}
	return []value.Value{candidate}
}
