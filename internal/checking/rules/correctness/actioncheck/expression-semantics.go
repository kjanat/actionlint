package actioncheck

import (
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/evaluate"

	"actionlint.kjanat.dev/v2/internal/checking/rules/suspicious"
	"actionlint.kjanat.dev/v2/internal/model/contexts"
	"actionlint.kjanat.dev/v2/internal/model/contexts/outputs"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/typecheck"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/exprtypes"

	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
)

const inputDefaultField = "inputs.*.default"

func actionExpressionChecker(field string) *typecheck.Checker {
	checker := typecheck.NewChecker(contexts.DefaultExpressionScope(), nil)
	checker.SetContextAvailability(actionmeta.AllowedContexts(field))
	contexts.MergeInputTypes(checker, exprtypes.NewMapObjectType(exprtypes.StringType()))
	step := outputs.StepType(exprtypes.NewMapObjectType(exprtypes.StringType()))
	checker.SetContextType("steps", exprtypes.NewMapObjectType(step.Type()).Type())
	checker.SetContextType("matrix", exprtypes.NewMapObjectType(exprtypes.AnyType()).Type())
	return checker
}

func expressionResultTypeMismatch(requirement actionmeta.ExpressionResultTypeRequirement) bool {
	result := actionExpressionChecker(requirement.SchemaPath).CheckResult(evaluate.EvaluateSubexpressions(requirement.Expression))
	kind := result.Type.Kind()
	return result.Valid && kind != exprtypes.KindAny && kind != requirement.Expected
}

func expressionSemanticFindings(expressions []actionmeta.ParsedExpression, place expressionPlace, advisories bool) []actionmeta.ExpressionProblem {
	field := place.field
	var findings []actionmeta.ExpressionProblem
	for _, expression := range expressions {
		checker := actionExpressionChecker(field)
		evaluation := evaluate.EvaluateSubexpressions(expression.Node)
		result := checker.CheckResult(evaluation)
		semantic := slices.Concat(result.Findings, typecheck.UnusedFormatArguments(expression.Node, result.Calls))
		if advisories {
			semantic = append(semantic, suspicious.SuspiciousCoercion(expression.Node, result.Types, result.Calls)...)
			semantic = append(semantic, suspicious.JoinLiteral(expression.Node, result.Calls)...)
			semantic = append(semantic, suspicious.SwappedStartsWithEndsWithArguments(expression.Node, result.Calls)...)
			semantic = append(semantic, suspicious.CollectionComparison(expression.Node, result.Types, evaluation)...)
			semantic = append(semantic, suspicious.ObjectStringComparison(expression.Node, result.Types, evaluation)...)
			semantic = append(semantic, place.unsetContextProperties(expression.Node, evaluation)...)
			if strings.HasSuffix(field, ".if") {
				semantic = append(semantic, suspicious.StringConditions(expression.Node, result.Types)...)
			}
		}
		for _, finding := range semantic {
			var code actionmeta.ProblemCode
			switch finding.Rule {
			case "coercion":
				code = actionmeta.CodeCoercion
			case "string-conditions":
				code = actionmeta.CodeStringCondition
			case "join-literal":
				code = actionmeta.CodeJoinLiteral
			case "swapped-startswith-endswith-arguments":
				code = actionmeta.CodeSwappedStartsWithEndsWithArguments
			case "collection-comparison":
				code = actionmeta.CodeCollectionComparison
			case "object-string-comparison":
				code = actionmeta.CodeObjectStringComparison
			case "unset-context-property":
				code = actionmeta.ProblemCode(finding.Code)
			case "expression-call":
				switch finding.Code {
				case "invalid-json":
					code = actionmeta.CodeInvalidJSON
				case "format-placeholder":
					code = actionmeta.CodeFormatPlaceholder
				case "unused-format-argument":
					code = actionmeta.CodeUnusedFormatArgument
				}
			case "expression-reference":
				if finding.Code == "unknown-property" && field == inputDefaultField {
					code = actionmeta.CodeUnknownProperty
				}
			}
			// ReadExpressions already checks syntax, names, context availability,
			// argument counts and duplicate JSON members.
			if code == "" {
				continue
			}
			problem := actionmeta.ExpressionProblem{Code: code, Message: finding.Message}
			if expression.Offset != 0 {
				problem.Offset = expression.Offset + finding.Offset
				problem.EndOffset = expression.Offset + finding.EndOffset
			}
			findings = append(findings, problem)
		}
	}
	return findings
}

func containerRunsField(field string) bool {
	return field == "runs.args.*" || field == "runs.env" || field == "runs.env.*"
}

func undeclaredInputFindings(expressions []actionmeta.ParsedExpression, field string, inputNames []string) []actionmeta.ExpressionProblem {
	declared := make(map[string]exprtypes.Type, len(inputNames))
	for _, name := range inputNames {
		declared[name] = exprtypes.StringType()
	}
	var findings []actionmeta.ExpressionProblem
	for _, expression := range expressions {
		checker := typecheck.NewChecker(contexts.DefaultExpressionScope(), nil)
		checker.SetContextAvailability(actionmeta.AllowedContexts(field))
		contexts.MergeInputTypes(checker, exprtypes.NewNamedObjectType(declared))
		result := checker.CheckResult(evaluate.EvaluateSubexpressions(expression.Node))
		for _, finding := range result.Findings {
			if finding.Rule != "expression-reference" || finding.Code != "unknown-property" {
				continue
			}
			problem := actionmeta.ExpressionProblem{Code: actionmeta.CodeUnknownProperty, Message: finding.Message}
			if expression.Offset != 0 {
				problem.Offset = expression.Offset + finding.Offset
				problem.EndOffset = expression.Offset + finding.EndOffset
			}
			findings = append(findings, problem)
		}
	}
	return findings
}
