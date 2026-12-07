package expressions

import (
	"context"

	"actionlint.kjanat.dev/v2/internal/input/configuration/rulebinding"
	"actionlint.kjanat.dev/v2/internal/input/configuration/ruleconfig"

	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/checking/rules/reporting"
	"actionlint.kjanat.dev/v2/internal/checking/workflowvisit"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/references/actions/localactions"
	"actionlint.kjanat.dev/v2/internal/input/references/actions/lookup"
	"actionlint.kjanat.dev/v2/internal/input/references/actions/remote"
	"actionlint.kjanat.dev/v2/internal/input/references/reusableworkflows"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/typecheck"
	"actionlint.kjanat.dev/v2/internal/model/calls/invocation"
	"actionlint.kjanat.dev/v2/internal/model/repository"
	"actionlint.kjanat.dev/v2/internal/model/runners"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/results/finding"
)

var Rule = &define.Rule{
	Name:            "expression",
	Description:     "Validate expression values assigned to workflow fields",
	Category:        "correctness",
	Subcategory:     "expressions",
	MigrationNote:   "Expression diagnostics have independent rule IDs in v2. Existing expression levels, disable entries and suppressions select only expression. See docs/config-migration.md. Workflow comments stay unchanged.",
	Recommended:     true,
	Help:            "Use the value type and interpolation form that this field requires.",
	SupportsActions: true,
	Prepare:         define.PrepareWorkflowMetadata,
	Walker: func(c define.RuleInputs, base workflowvisit.Base) workflowvisit.Rule {
		return NewExpressionRule(c.Context, base, c.Actions.Prepared(), c.Workflows, c.Runners, c.RemoteActions)
	},
}

type ruleExpression struct {
	*Visitor
	reporting.Logger
	name, description string
	bindings          *rulebinding.Scope
	host              repository.Settings
	frames            []expressionInvocation
	findings          workflowvisit.Findings
	ctx               context.Context
	remote            *remote.ResolvedActions
}

type expressionInvocation struct {
	scope  workflowvisit.Invocation
	parent *Visitor
}

func (r *ruleExpression) EnterInvocation(scope workflowvisit.Invocation) error {
	if !scope.Context.Valid() || !scope.Source.Present() {
		return invocation.ErrForeignContext
	}
	r.frames = append(r.frames, expressionInvocation{scope: scope, parent: r.Visitor})
	enclosingInvocationLiterals := r.callerSuppliedLiteralInputs
	r.Visitor = NewVisitor(Dependencies{Action: lookup.New(r.ctx, scope.Actions, r.remote).Lookup}, workflowExpressionOptionsWithFacts(scope.Bindings, r.host))
	if body, available := scope.Source.ActionView(); available {
		r.BeginComposite(body)
		r.callerSuppliedLiteralInputs = collectCallerSuppliedLiteralInputNames(scope.InvokingStep, enclosingInvocationLiterals)
	}
	return nil
}

func (r *ruleExpression) LeaveInvocation(context invocation.Context) error {
	if len(r.frames) == 0 || r.frames[len(r.frames)-1].scope.Context != context {
		return invocation.ErrForeignContext
	}
	frame := r.frames[len(r.frames)-1]
	if body, available := frame.scope.Source.ActionView(); available {
		mark := r.Visitor.FindingCount()
		r.CheckCompositeOutputs(body)
		r.findings.Report(r.FindingsSince(mark)...)
	}
	r.Visitor = frame.parent
	r.frames = r.frames[:len(r.frames)-1]
	return nil
}

func (r *ruleExpression) collect(mark int, err error) error {
	r.findings.Report(r.FindingsSince(mark)...)
	return err
}

func (r *ruleExpression) VisitStep(step workflows.BoundStep) error {
	mark := r.Visitor.FindingCount()
	return r.collect(mark, r.Visitor.VisitStep(step))
}

func (r *ruleExpression) VisitInvocationStep(step workflows.BoundStep) error {
	mark := r.Visitor.FindingCount()
	return r.collect(mark, r.CheckCompositeStep(step))
}

func (r *ruleExpression) VisitExpandedAction(step workflows.BoundStep) error {
	return r.VisitInvocationStep(step)
}

func (r *ruleExpression) VisitActionInvocation(call workflowvisit.ActionInvocation) error {
	if call.Expanded || len(r.frames) == 0 {
		// Workflow steps already receive the full expression pass before resolution.
		return nil
	}
	return r.VisitInvocationStep(call.Step)
}

func (r *ruleExpression) VisitWorkflowPre(view workflows.BoundWorkflow) error {
	mark := r.Visitor.FindingCount()
	return r.collect(mark, r.Visitor.VisitWorkflowPre(view))
}

func (r *ruleExpression) VisitWorkflowPost(view workflows.BoundWorkflow) error {
	mark := r.Visitor.FindingCount()
	return r.collect(mark, r.Visitor.VisitWorkflowPost(view))
}

func (r *ruleExpression) VisitJobPre(view workflows.BoundJob) error {
	mark := r.Visitor.FindingCount()
	return r.collect(mark, r.Visitor.VisitJobPre(view))
}

func (r *ruleExpression) VisitJobPost(view workflows.BoundJob) error {
	mark := r.Visitor.FindingCount()
	return r.collect(mark, r.Visitor.VisitJobPost(view))
}

func NewExpressionRule(ctx context.Context, base workflowvisit.Base, actionsCache localactions.ActionDefinitionLookup, workflowCache *reusableworkflows.ResolvedWorkflows, runners *runners.Knowledge, remote *remote.ResolvedActions) *ruleExpression {
	r := &ruleExpression{Tag: base.Name(), name: base.Name(), description: base.Description(), ctx: ctx, remote: remote}
	r.Visitor = NewVisitor(Dependencies{
		Runners:  runners,
		Action:   lookup.New(ctx, actionsCache, remote).Lookup,
		Workflow: workflowCache.LookupForCall,
		Log:      r.Debug,
	}, workflowExpressionOptions(nil))
	return r
}

func (r *ruleExpression) Name() string             { return r.name }
func (r *ruleExpression) Description() string      { return r.description }
func (r *ruleExpression) Errs() []*finding.Finding { return r.findings.Errs() }

// FindingCount shadows the embedded checker's count, which covers only the
// current invocation.
func (r *ruleExpression) FindingCount() int { return r.findings.FindingCount() }

func (r *ruleExpression) AnnotateSince(mark int, annotate func(*finding.Finding)) {
	r.findings.AnnotateSince(mark, annotate)
}

func (r *ruleExpression) SetBindings(scope *rulebinding.Scope) {
	r.bindings = scope
	r.Configure(workflowExpressionOptionsWithFacts(scope, r.host))
}

func (r *ruleExpression) SetRepository(facts repository.Settings) {
	r.host = facts
	r.Configure(workflowExpressionOptionsWithFacts(r.bindings, facts))
}

func workflowExpressionOptions(scope *rulebinding.Scope) Options {
	return workflowExpressionOptionsWithFacts(scope, repository.Settings{})
}

func workflowExpressionOptionsWithFacts(scope *rulebinding.Scope, host repository.Settings) Options {
	var config *configuration.Config
	if scope != nil {
		config = scope.Composite()
	}
	facts := configuration.RepositoryFacts(config, host)
	ruleConfiguration := func(name string) *configuration.Config {
		if scope != nil {
			return scope.Rule(name).Config()
		}
		return config
	}
	level := func(name string) ruleconfig.Level {
		selected := ruleConfiguration(name)
		return selected.RuleSet().DiagnosticLevel(selected, name)
	}
	return Options{
		Semantics:                          typecheck.Options{Variables: configuration.VariableNames(facts), Secrets: configuration.SecretNames(facts)},
		SuspiciousCoercion:                 level("coercion") != "off",
		CaseInsensitiveConditions:          level("case-insensitive-conditions") != "off",
		StringConditions:                   level("string-conditions") != "off",
		JoinLiteral:                        level("join-literal") != "off",
		SwappedStartsWithEndsWithArguments: level("swapped-startswith-endswith-arguments") != "off",
		CollectionComparison:               level("collection-comparison") != "off",
		MixedTypeComparisons:               level("mixed-type-comparisons") != "off",
		JobReferences:                      func(job workflows.BoundJob) ReferenceNames { return jobReferenceNames(facts, job) },
		UnsoundTernary:                     level("unsound-ternary") != "off",
		ScriptInjectionDisabled:            level("script-injection") == "off",
		StepLocalEnvReference:              level("step-local-env-reference") != "off",
		ScriptInterpolation:                configuredScriptInterpolationOptions(ruleConfiguration("script-interpolation")),
	}
}

func configuredScriptInterpolationOptions(selected *configuration.Config) *ruleconfig.ScriptInterpolationOptions {
	options := new(ruleconfig.ScriptInterpolationOptions)
	if selected == nil {
		return options
	}
	if err := selected.Lint.Rules.LoadRuleOptions("script-interpolation", options); err != nil {
		return new(ruleconfig.ScriptInterpolationOptions)
	}
	return options
}
