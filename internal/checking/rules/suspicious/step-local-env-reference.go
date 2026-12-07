package suspicious

import (
	"fmt"
	"strings"

	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/typecheck"
	"actionlint.kjanat.dev/v2/internal/languages/runnerjson"
	"actionlint.kjanat.dev/v2/internal/model/rule"
)

var StepLocalEnvReferenceRule = &define.Rule{
	Name:         "step-local-env-reference",
	Description:  "Detect env references to variables that only an earlier step declares",
	Category:     "suspicious",
	Subcategory:  "environment",
	Recommended:  true,
	DefaultLevel: "warn",
	Explanation: "Report env.<name> in a step when only the env of an earlier step in the same job declares <name>. " +
		"The runner scopes a step's env to that step. Without a GITHUB_ENV write in an earlier step, the reference evaluates to an empty string.",
	Help: "Declare the variable in the job or workflow env, or write it to GITHUB_ENV in the earlier step.",
	Examples: []rule.Example{rule.WorkflowExample("",
		"    steps:\n      - env: { FILE: artifact.txt }\n        run: printf 'artifact\\n' > \"${FILE}\"\n      - name: Show ${{ env.FILE }}\n        run: cat \"${FILE}\"\n",
		"    env: { FILE: artifact.txt }\n    steps:\n      - run: printf 'artifact\\n' > \"${FILE}\"\n      - name: Show ${{ env.FILE }}\n        run: cat \"${FILE}\"\n")},
	DeclaredBy: "expression",
}

type StepEnvironmentDeclaration struct {
	Name string
	Line int
}

func StepEnvironmentKey(name string) string {
	return runnerjson.OrdinalIgnoreCaseKey(name)
}

func StepLocalEnvReference(root syntax.Node, evaluation typecheck.EvaluationResults, earlier map[string]StepEnvironmentDeclaration) []*typecheck.Error {
	var findings []*typecheck.Error
	syntax.Visit(root, func(node, _ syntax.Node, entering bool) {
		if !entering {
			return
		}
		name, ok := environmentReference(node)
		if !ok {
			return
		}
		declaration, found := earlier[StepEnvironmentKey(name)]
		if !found {
			return
		}
		if _, reachable := evaluation.Result(node); !reachable {
			return
		}
		findings = append(findings, expressionFinding(node, "step-local-env-reference", fmt.Sprintf(
			"%q is declared only at line %d, in the env of an earlier step. The runner scopes a step's env to that step. "+
				"%s is empty here unless an earlier step writes %s to GITHUB_ENV",
			declaration.Name, declaration.Line, syntax.DisplayReference(node), declaration.Name,
		)))
	})
	return findings
}

func environmentReference(node syntax.Node) (string, bool) {
	var receiver syntax.Node
	var name string
	switch node := node.(type) {
	case *syntax.ObjectDerefNode:
		receiver, name = node.Receiver, node.Property
	case *syntax.IndexAccessNode:
		key, ok := node.Index.(*syntax.StringNode)
		if !ok {
			return "", false
		}
		receiver, name = node.Operand, key.Value
	default:
		return "", false
	}
	variable, ok := receiver.(*syntax.VariableNode)
	return name, ok && strings.EqualFold(variable.Name, "env")
}
