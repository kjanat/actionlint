package expressions

import (
	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/rules/suspicious"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/model/workflows/stepcontracts"
)

func (rule *Visitor) declaredStepContract(step workflows.BoundStep) stepcontracts.StepContract {
	run, ok := step.Run()
	if !rule.options.StepOutputAndEnvironmentContract || rule.compositeScript || !ok || run.Source == nil {
		return stepcontracts.StepContract{}
	}
	contract := stepcontracts.ParseStepContractFromRunComments(run.Source.Comments)
	for _, malformed := range contract.MalformedDirectives {
		rule.reportStepContract(suspicious.MalformedStepContractCode, malformed.Position, malformed.Message)
	}
	if len(contract.MalformedDirectives) != 0 {
		return stepcontracts.StepContract{}
	}
	return contract
}

func (rule *Visitor) reportStepContract(code string, position sourcetext.Position, message string) {
	rule.errs = append(rule.errs, report{rule: suspicious.StepOutputAndEnvironmentContractRule.Name, code: code, message: message, start: position})
}

func (rule *Visitor) recordStepOutputContract(id *definition.String, declaredOutputs *stepcontracts.DeclaredContractEntries) {
	if !rule.options.StepOutputAndEnvironmentContract || rule.compositeScript {
		return
	}
	if id.ContainsExpression() {
		rule.stepOutputContracts = nil
		return
	}
	key := suspicious.StepOutputContractKey(id.Text())
	delete(rule.stepOutputContracts, key)
	if declaredOutputs == nil {
		return
	}
	if rule.stepOutputContracts == nil {
		rule.stepOutputContracts = map[string]suspicious.StepOutputContract{}
	}
	rule.stepOutputContracts[key] = suspicious.StepOutputContract{StepID: id.Text(), Outputs: declaredOutputs}
}
