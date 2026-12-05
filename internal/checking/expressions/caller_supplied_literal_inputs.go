package expressions

import (
	"strings"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
)

type callerSuppliedLiteralInputNames map[string]struct{}

func collectCallerSuppliedLiteralInputNames(invokingStep workflows.BoundStep, enclosingInvocationLiterals callerSuppliedLiteralInputNames) callerSuppliedLiteralInputNames {
	if !invokingStep.Present() {
		return nil
	}
	action, isAction := invokingStep.Action()
	if !isAction || action.InputsExpression != nil || len(action.InputInsertions) != 0 {
		return nil
	}
	literalInputNames := callerSuppliedLiteralInputNames{}
	for name, argument := range action.Inputs {
		if argument == nil || argument.Value == nil {
			continue
		}
		if inputValueIsSourceControlledLiteral(argument.Value.Value, enclosingInvocationLiterals) {
			literalInputNames[strings.ToLower(name)] = struct{}{}
		}
	}
	return literalInputNames
}

func inputValueIsSourceControlledLiteral(value string, enclosingInvocationLiterals callerSuppliedLiteralInputNames) bool {
	if !strings.Contains(value, "${{") {
		return true
	}
	forwardedInputName, forwardsInput := compositeInputReferenceName(syntax.ParseAssignedExpression(value))
	return forwardsInput && enclosingInvocationLiterals.contains(forwardedInputName)
}

func compositeInputReferenceName(expression syntax.Node) (string, bool) {
	path, static := syntax.ReferencePath(expression)
	if !static || len(path) != 2 || path[0] != "inputs" {
		return "", false
	}
	return path[1], true
}

func (names callerSuppliedLiteralInputNames) contains(name string) bool {
	_, found := names[name]
	return found
}

func (rule *Visitor) callerSuppliedLiteralInput(expression syntax.Node) bool {
	name, referencesInput := compositeInputReferenceName(expression)
	return rule.compositeScript && referencesInput && rule.callerSuppliedLiteralInputs.contains(name)
}
