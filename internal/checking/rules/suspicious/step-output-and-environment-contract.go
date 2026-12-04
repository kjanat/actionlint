package suspicious

import (
	"fmt"
	"strings"

	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/typecheck"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/model/workflows/stepcontracts"
)

var StepOutputAndEnvironmentContractRule = &define.Rule{
	Name:         "step-output-and-environment-contract",
	Description:  "Check the env variables and outputs that a run step declares in a step contract comment",
	Category:     "suspicious",
	Subcategory:  "steps",
	Maturity:     "nursery",
	DefaultLevel: "warn",
	Explanation: "A step contract is a comment above run: or at the end of the run: line. It lists the env variables a run step writes to GITHUB_ENV and the outputs it writes to GITHUB_OUTPUT. " +
		"Report malformed contract comments and steps.<id>.outputs.<name> references to outputs the contract omits. " +
		"step-local-env-reference treats the contract's env variables as the step's complete GITHUB_ENV writes.",
	Help: "Correct the output name, or add the output to the contract with \"# actionlint: outputs NAME\".",
	Examples: []rule.Example{rule.WorkflowExample("",
		"    steps:\n      - id: metadata\n        # actionlint: outputs url\n        run: echo \"url=https://example.com\" >> \"${GITHUB_OUTPUT}\"\n      - run: echo \"${URL}\"\n        env: { URL: \"${{ steps.metadata.outputs.uri }}\" }\n",
		"    steps:\n      - id: metadata\n        # actionlint: outputs url\n        run: echo \"url=https://example.com\" >> \"${GITHUB_OUTPUT}\"\n      - run: echo \"${URL}\"\n        env: { URL: \"${{ steps.metadata.outputs.url }}\" }\n")},
	DeclaredBy: "expression",
}

const (
	MalformedStepContractCode = "malformed-step-contract"
	UndeclaredStepOutputCode  = "undeclared-step-output"
)

type StepOutputContract struct {
	StepID  string
	Outputs *stepcontracts.DeclaredContractEntries
}

func StepOutputContractKey(stepID string) string { return strings.ToLower(stepID) }

func UndeclaredStepOutputReference(root syntax.Node, evaluation typecheck.EvaluationResults, contracts map[string]StepOutputContract) []*typecheck.Error {
	var findings []*typecheck.Error
	syntax.Visit(root, func(node, _ syntax.Node, entering bool) {
		if !entering {
			return
		}
		path, static := syntax.ReferencePath(node)
		if !static || len(path) != 4 || path[0] != "steps" || path[2] != "outputs" {
			return
		}
		contract, declared := contracts[StepOutputContractKey(path[1])]
		if !declared {
			return
		}
		if _, exists := contract.Outputs.Lookup(path[3]); exists {
			return
		}
		if _, reachable := evaluation.Result(node); !reachable {
			return
		}
		names := make([]string, 0, len(contract.Outputs.Entries))
		for _, entry := range contract.Outputs.Entries {
			names = append(names, fmt.Sprintf("%q (line %d)", entry.Name, entry.Position.Line))
		}
		finding := expressionFinding(node, "step-output-and-environment-contract", fmt.Sprintf(
			"%s is missing from the step contract of step %q. The contract declares %s",
			syntax.DisplayReference(node), contract.StepID, strings.Join(names, ", "),
		))
		finding.Code = UndeclaredStepOutputCode
		findings = append(findings, finding)
	})
	return findings
}
