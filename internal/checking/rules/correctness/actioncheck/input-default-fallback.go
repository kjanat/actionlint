package actioncheck

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/languages/yaml/codec"
	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/applicability"
	"actionlint.kjanat.dev/v2/internal/results"
)

const compositeStepEnvironmentField = "runs.steps.*.env.*"

var (
	wholeExpressionPattern      = regexp.MustCompile(`(?s)^\$\{\{\s*(.*?)\s*\}\}$`)
	environmentReferencePattern = regexp.MustCompile(`^env\.[A-Za-z_][A-Za-z0-9_]*$`)
	wholeInputReferencePattern  = regexp.MustCompile(`^\$\{\{ *(inputs\.[A-Za-z_][A-Za-z0-9_-]*) *\}\}$`)
)

func isCompositeAction(meta *actionmeta.Metadata) bool {
	return strings.EqualFold(meta.Runs.Using, "composite")
}

func compositeStepFallbackHint(meta *actionmeta.Metadata, input *actionmeta.KeyValue, context string) string {
	if !isCompositeAction(meta) || !slices.Contains(actionmeta.AllowedContexts(compositeStepEnvironmentField), context) {
		return ""
	}
	fallback := "<fallback>"
	if inner, ok := wholeDefaultExpression(input.Value.Value); ok {
		fallback = inner
	}
	return fmt.Sprintf(
		`. remove the default and resolve the fallback in the composite step that reads the input, for example with "${{ inputs.%s || %s }}" in its env or with value. this step-level fallback also applies when the caller passes an empty input`,
		input.Name, fallback,
	)
}

func wholeDefaultExpression(value string) (string, bool) {
	if strings.Count(value, "${{") != 1 {
		return "", false
	}
	match := wholeExpressionPattern.FindStringSubmatch(value)
	if match == nil {
		return "", false
	}
	return match[1], true
}

func compositeStepFallbackFix(meta *actionmeta.Metadata, input *actionmeta.KeyValue) (results.Fix, bool) {
	text, ok := meta.Text()
	if !ok || !isCompositeAction(meta) {
		return results.Fix{}, false
	}
	fallback, ok := wholeDefaultExpression(input.Value.Value)
	if !ok || !environmentReferencePattern.MatchString(fallback) {
		return results.Fix{}, false
	}
	consumer, step, ok := soleInputConsumer(meta, input.Name)
	if !ok || step.EnvExpression != nil {
		return results.Fix{}, false
	}
	variable := strings.TrimPrefix(fallback, "env.")
	if slices.ContainsFunc(step.Env, func(kv *actionmeta.KeyValue) bool { return strings.EqualFold(kv.Name, variable) }) {
		return results.Fix{}, false
	}
	lines := strings.Split(text, "\n")
	removal, ok := inputDefaultLineRemoval(meta, lines, input)
	if !ok {
		return results.Fix{}, false
	}
	column, ok := singleLineScalarColumn(lines, consumer.Value)
	if !ok {
		return results.Fix{}, false
	}
	end := wholeInputReferencePattern.FindStringSubmatchIndex(consumer.Value.Value)[3]
	insertion := sourcetext.Position{Line: consumer.Value.Position.Line, Column: column + utf8.RuneCountInString(consumer.Value.Value[:end])}
	return results.Fix{
		Description:   fmt.Sprintf("Move the %s fallback to the step that reads the input; an empty input also falls back", fallback),
		Applicability: applicability.Unsafe,
		Edits: []results.Edit{
			removal,
			{Start: insertion, End: insertion, Replacement: " || " + fallback},
		},
	}, true
}

func soleInputConsumer(meta *actionmeta.Metadata, name string) (*actionmeta.KeyValue, *actionmeta.CompositeStep, bool) {
	references := 0
	known := true
	count := func(value *actionmeta.ExprString, bare bool, field string) {
		if value == nil || !known {
			return
		}
		read := actionmeta.ReadExpressions(value.Value, bare, field, meta.Inputs)
		if slices.ContainsFunc(read.Problems, func(p actionmeta.ExpressionProblem) bool { return p.Code == actionmeta.CodeExpressionSyntax }) {
			known = false
			return
		}
		for _, expression := range read.Expressions {
			syntax.Visit(expression.Node, func(node, parent syntax.Node, entering bool) {
				variable, ok := node.(*syntax.VariableNode)
				if !entering || !ok || variable.Name != "inputs" {
					return
				}
				deref, ok := parent.(*syntax.ObjectDerefNode)
				if !ok || deref.Receiver != node {
					known = false
					return
				}
				if strings.EqualFold(deref.Property, name) {
					references++
				}
			})
		}
	}

	var consumer *actionmeta.KeyValue
	var consumerStep *actionmeta.CompositeStep
	for _, step := range meta.Runs.Steps {
		count(step.If, true, "runs.steps.*.if")
		count(step.Run, false, "runs.steps.*.run")
		count(step.WorkingDirectory, false, "runs.steps.*.working-directory")
		count(step.StepName, false, "runs.steps.*.name")
		count(step.Shell, false, "runs.steps.*.shell")
		count(step.ContinueOnError, false, "runs.steps.*.continue-on-error")
		count(step.WithExpression, false, "runs.steps.*.with")
		count(step.EnvExpression, false, "runs.steps.*.env")
		for field, values := range map[string][]*actionmeta.KeyValue{"runs.steps.*.with.*": step.With, compositeStepEnvironmentField: step.Env} {
			for _, kv := range values {
				if strings.Contains(kv.Name, "${{") {
					known = false
				}
				count(&kv.Value, false, field)
				match := wholeInputReferencePattern.FindStringSubmatch(kv.Value.Value)
				if match != nil && strings.EqualFold(strings.TrimPrefix(match[1], "inputs."), name) {
					consumer, consumerStep = kv, step
				}
			}
		}
	}
	for _, value := range outputValues(meta) {
		count(value, false, "outputs.*.value")
	}
	return consumer, consumerStep, known && references == 1 && consumer != nil
}

func outputValues(meta *actionmeta.Metadata) []*actionmeta.ExprString {
	_, outputs := mappingEntry(actionmeta.Node(meta.Root), "outputs")
	if outputs == nil || outputs.Kind != codec.MappingNode {
		return nil
	}
	var values []*actionmeta.ExprString
	for i := 1; i < len(outputs.Content); i += 2 {
		_, value := mappingEntry(actionmeta.Node(outputs.Content[i]), "value")
		if value = actionmeta.Node(value); value != nil && value.Kind == codec.ScalarNode {
			values = append(values, &actionmeta.ExprString{Value: value.Value, Position: sourcetext.Position{Line: value.Line, Column: value.Column}})
		}
	}
	return values
}

func mappingEntry(node *codec.Node, name string) (key, value *codec.Node) {
	if node == nil || node.Kind != codec.MappingNode {
		return nil, nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if strings.EqualFold(actionmeta.Key(node.Content[i]), name) {
			return node.Content[i], actionmeta.Node(node.Content[i+1])
		}
	}
	return nil, nil
}

func inputDefaultLineRemoval(meta *actionmeta.Metadata, lines []string, input *actionmeta.KeyValue) (results.Edit, bool) {
	_, inputs := mappingEntry(actionmeta.Node(meta.Root), "inputs")
	_, definition := mappingEntry(inputs, input.Name)
	key, value := mappingEntry(definition, "default")
	if key == nil || definition.Style&codec.FlowStyle != 0 || key.Kind != codec.ScalarNode || key.Anchor != "" ||
		value.Anchor != "" || value.Line != key.Line || key.Line < 2 {
		return results.Edit{}, false
	}
	if _, required := mappingEntry(definition, "required"); required != nil && (required.Kind != codec.ScalarNode || !strings.EqualFold(required.Value, "false")) {
		return results.Edit{}, false
	}
	if _, ok := singleLineScalarColumn(lines, input.Value); !ok {
		return results.Edit{}, false
	}
	line := strings.TrimSuffix(lines[key.Line-1], "\r")
	if offset, ok := sourcetext.ByteOffsetAtColumn(line, key.Column); !ok || strings.TrimSpace(line[:offset]) != "" {
		return results.Edit{}, false
	}
	previous := strings.TrimSuffix(lines[key.Line-2], "\r")
	return results.Edit{
		Start: sourcetext.Position{Line: key.Line - 1, Column: utf8.RuneCountInString(previous) + 1},
		End:   sourcetext.Position{Line: key.Line, Column: utf8.RuneCountInString(line) + 1},
	}, true
}

func singleLineScalarColumn(lines []string, value actionmeta.ExprString) (int, bool) {
	position := value.Position
	if position.Line < 1 || position.Line > len(lines) {
		return 0, false
	}
	line := strings.TrimSuffix(lines[position.Line-1], "\r")
	offset, ok := sourcetext.ByteOffsetAtColumn(line, position.Column)
	if !ok {
		return 0, false
	}
	switch strings.TrimRight(line[offset:], " \t") {
	case value.Value:
		return position.Column, true
	case `'` + value.Value + `'`, `"` + value.Value + `"`:
		return position.Column + 1, true
	default:
		return 0, false
	}
}
