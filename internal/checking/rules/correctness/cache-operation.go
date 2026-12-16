package correctness

import (
	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/cachepolicy"
	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/checking/rules/reporting"
	"actionlint.kjanat.dev/v2/internal/input/references/reusableworkflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/cachegrant"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/finding"
)

var CacheOperationRule = &define.Rule{
	Name:        "cache-operation",
	Description: "Report cache actions blocked by explicit cache access limits",
	Category:    "correctness",
	Subcategory: "cache",
	Policy:      "cache-operation",
	Recommended: true,
	Explanation: "Report cache saves and restores that an explicit cache mode blocks. GitHub skips them.",
	Help:        "Remove the step, or change the action or cache mode to allow the operation.",
	Prepare:     define.PrepareWorkflowMetadata,
	Checks: func(c define.RuleInputs) define.Checks {
		workflow, _ := c.SourceSnapshot.WorkflowView()
		return CacheOperationChecks(workflow, c.Workflows)
	},
	Enabled: func(c define.RuleInputs) bool { return c.Config.CachePolicyEnabled("cache-operation") },
}

func CacheOperationChecks(workflow workflows.BoundWorkflow, lookup *reusableworkflows.ResolvedWorkflows) define.Checks {
	return define.Checks{
		Job: func(job workflows.BoundJob) []reporting.StepFinding {
			if lookup == nil {
				return nil
			}
			mode := cachegrant.EffectiveMode(workflow.CacheMode, job.CacheMode)
			return cacheOperationsOfCalledWorkflows(cachepolicy.CheckCallOperations(job.WorkflowCall, mode, lookup), job.WorkflowCall)
		},
		Step: func(step workflows.BoundStep) []reporting.StepFinding {
			// Composite action steps have no declaring workflow job, so the
			// job layer contributes no cache override.
			var jobMode *definition.CacheMode
			if job := step.Job(); job.Present() {
				jobMode = job.CacheMode
			}
			mode := cachegrant.EffectiveMode(workflow.CacheMode, jobMode)
			findings := reporting.FromDiagnostics(cachepolicy.CheckStep(step, mode))
			for i := range findings {
				findings[i].Step = step
			}
			return findings
		},
	}
}

// cacheOperationsOfCalledWorkflows reports each finding at the cache step of the called workflow.
// A suppression at the call or at the cache step covers the finding.
func cacheOperationsOfCalledWorkflows(operations []cachepolicy.CallOperationFinding, call *definition.WorkflowCall) []reporting.StepFinding {
	findings := make([]reporting.StepFinding, len(operations))
	for i, operation := range operations {
		findings[i] = reporting.StepFinding{Diagnostic: operation.Diagnostic}
		if operation.Callee == nil {
			continue
		}
		item := &findings[i].Finding
		callLine, stepLine := reporting.SourcePosition(call.Uses).Line, operation.Start.Line
		item.Source.Content = operation.Callee.Content
		item.Reference = &sourcetext.Reference{Document: operation.Callee.Revision.Document(), Revision: operation.Callee.Revision.Digest()}
		item.SuppressionOrigin = &results.SuppressionOrigin{Lines: sourcetext.LineRange{First: callLine, Last: callLine}}
		item.MetadataDeclarationSuppressionOrigin = &results.SuppressionOrigin{Path: operation.Path, Lines: sourcetext.LineRange{First: stepLine, Last: stepLine}}
		item.CalledWorkflowSource = operation.Callee.Revision
		item.IgnoreOrigin = &workflows.IgnoreOrigin{Metadata: true}
		item.MetadataIdentity = &finding.MetadataIdentity{Key: finding.MetadataKey{Path: operation.Path, Message: operation.Message, Start: operation.Start}}
	}
	return findings
}
