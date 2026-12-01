package composites

import (
	"errors"
	"fmt"
	"slices"

	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/workflowvisit"
	"actionlint.kjanat.dev/v2/internal/input/configuration/rulebinding"

	"actionlint.kjanat.dev/v2/internal/checking/scriptanalysis"

	"actionlint.kjanat.dev/v2/internal/input/configuration"

	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/calls/callreferences"

	"actionlint.kjanat.dev/v2/internal/input/references/actions/localactions"
	"actionlint.kjanat.dev/v2/internal/model/calls/invocation"
	"actionlint.kjanat.dev/v2/internal/model/parsing"
	"actionlint.kjanat.dev/v2/internal/model/scripts"

	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/execution"

	"actionlint.kjanat.dev/v2/internal/results/finding"
)

func (analysis *compositeAnalyzer) visitActionScripts(call workflows.BoundStep, parents []workflowvisit.InvocationParticipant, validate func() error) (err error) {
	if err := analysis.sourceSnapshot.ValidateStep(call); err != nil {
		return err
	}
	if err := analysis.cancelled(); err != nil {
		return err
	}
	declaration := call
	actionView, ok := declaration.Action()
	if !ok {
		return nil
	}
	site, facts, err := analysis.describeCall(call)
	if err != nil {
		return err
	}
	ticket, err := analysis.invocations.Begin(analysis.context, site, facts)
	if err != nil {
		return err
	}
	if ticket.Status() == invocation.Stopped {
		return ticket.Err()
	}
	if ticket.Status() == invocation.DepthLimited {
		return analysis.visitOpaqueAction(call, declaration, actionView, parents)
	}
	callContext, admitted := ticket.Context()
	if !admitted {
		return invocation.ErrForeignContext
	}
	callFrame := *analysis
	callFrame.hasEmbeddedPreStep = false
	callFrame.context = callContext
	callFrame.environmentLayers = append(slices.Clone(analysis.environmentLayers), scripts.DeclaredEnvironment(scripts.EnvironmentCaller, workflows.Environment(call.Env)))
	opened := false
	defer func() {
		err = analysis.interrupt(err)
		if opened {
			if closeErr := analysis.invocations.Close(callContext); closeErr != nil {
				err = errors.Join(err, closeErr)
			}
		}
	}()
	if err := analysis.actions.PrepareMetadata(analysis.ctx, actionView.Uses.Text()); err != nil {
		return err
	}
	prepared, _ := analysis.actions.Prepared().LookupMetadata(actionView.Uses.Text())
	if errors.Is(prepared.Err(), errRemoteMetadataLookupLimit) {
		return prepared.Err()
	}
	if document, found := analysis.actions.SourceDocument(prepared); found {
		revision := document.Capture().Revision()
		if err := analysis.recordUncheckedFiles(prepared.Metadata(), document.ReferencedFiles(), sourcetext.Reference{Document: revision.Document(), Revision: revision.Digest()}, callContext); err != nil {
			return err
		}
	}
	if validate != nil {
		if err := validate(); err != nil {
			return err
		}
	}
	meta, address, outcome, err := analysis.resolveAction(actionView)
	if err != nil {
		return err
	}
	outcome, err = analysis.invocations.Resolve(callContext, outcome)
	if err != nil {
		return err
	}
	if outcome.Reason() == invocation.ReasonNonComposite && meta != nil && meta.Runs.HasDeclaredPreHook() {
		if err := analysis.recordActionPreStep(call, actionView.Uses.Text()); err != nil {
			return err
		}
	}
	if outcome.Kind() != invocation.OutcomeExpanded {
		return callFrame.visitOpaqueAction(call, declaration, actionView, parents)
	}
	opened = true
	// Check the call in its declaring invocation before entering the child.
	// Opaque calls receive the same visit through visitOpaqueAction.
	if analysis.scriptScope != nil && analysis.scriptScope.Composite {
		for _, parent := range parents {
			if participant, ok := parent.(workflowvisit.ExpandedActionParticipant); ok {
				if err := invocationOutput(analysis.bindings, participant, analysis.sourceSnapshot, analysis.scriptScope.Deployment.SourcePath(), call.Reference(), func() error {
					return workflowvisit.VisitWithOrigin(participant, call.IgnoreOrigin(analysis.jobID), workflowvisit.HasConfiguredIgnores(analysis.scriptConfig), func() error { return participant.VisitExpandedAction(call) })
				}); err != nil {
					return err
				}
			}
		}
	}
	target, ok := outcome.Target()
	if !ok {
		return errors.New("expanded action has no source reference")
	}
	snapshot, ok := analysis.sourceSnapshots.Lookup(target)
	if !ok {
		return errors.New("expanded action source snapshot is unavailable")
	}
	if err := callFrame.visitMetadataScripts(meta, snapshot, address, callContext, parents); err != nil {
		return err
	}
	if callFrame.hasEmbeddedPreStep {
		return analysis.recordActionPreStep(call, actionView.Uses.Text())
	}
	return nil
}

// ActionManager registers embedded pre-steps only for repository actions
// other than the workspace (SelfAlias). A workspace call starts a new boundary.
func (analysis *compositeAnalyzer) recordActionPreStep(call workflows.BoundStep, spec string) error {
	switch callreferences.FormOf(spec) {
	case callreferences.FormContainer, callreferences.FormBuiltin:
		return nil
	case callreferences.FormRepository, callreferences.FormSelfRepository:
		analysis.hasEmbeddedPreStep = true
	case callreferences.FormWorkspace:
		for _, pass := range analysis.passes {
			participant, ok := pass.(workflowvisit.SkippedLocalPreHookParticipant)
			if !ok {
				continue
			}
			visit := func() error {
				return workflowvisit.VisitWithOrigin(participant, call.IgnoreOrigin(analysis.jobID), workflowvisit.HasConfiguredIgnores(analysis.scriptConfig), func() error { participant.ReportSkippedLocalPreHook(call); return nil })
			}
			if analysis.scriptScope != nil && analysis.scriptScope.Composite {
				if err := invocationOutput(analysis.bindings, participant, analysis.sourceSnapshot, analysis.scriptScope.Deployment.SourcePath(), call.Reference(), visit); err != nil {
					return err
				}
			} else if err := visit(); err != nil {
				return err
			}
		}
	}
	return nil
}

func (analysis *compositeAnalyzer) visitOpaqueAction(call, declaration workflows.BoundStep, actionView *definition.ExecAction, parents []workflowvisit.InvocationParticipant) error {
	analysis.actions.ObserveOpaqueAction(declaration, actionView)
	for _, rule := range parents {
		compositeCheckoutPaths(rule, analysis.actions)
		visit := func() error {
			return workflowvisit.VisitWithOrigin(rule, declaration.IgnoreOrigin(analysis.jobID), workflowvisit.HasConfiguredIgnores(analysis.scriptConfig), func() error { return rule.VisitOpaqueAction(call) })
		}
		var err error
		if analysis.scriptScope != nil && analysis.scriptScope.Composite {
			err = invocationOutput(analysis.bindings, rule, analysis.sourceSnapshot, analysis.scriptScope.Deployment.SourcePath(), call.Reference(), visit)
		} else {
			err = visit()
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (analysis *compositeAnalyzer) visitMetadataScripts(meta *actionmeta.Metadata, admitted parsing.SourceSnapshot, address string, callContext invocation.Context, parents []workflowvisit.InvocationParticipant) (err error) {
	if !analysis.invocations.Issued(callContext) {
		return invocation.ErrForeignContext
	}
	if analysis.sourceSnapshots == nil {
		return errors.New("action source registry is unavailable")
	}
	if !analysis.sourceSnapshots.HasSnapshot(admitted) {
		return errors.New("action source snapshot belongs to a different registry")
	}
	snapshot, err := analysis.sourceSnapshots.Action(admitted.Capture(), meta)
	if err != nil {
		return err
	}
	body, available := snapshot.ActionView()
	if !available {
		return fmt.Errorf("action %q has no indexed declarations", meta.Path())
	}
	if err := analysis.prepareDependencies(snapshot, callContext.Depth()); err != nil {
		return err
	}
	actions, err := analysis.actions.ForkComposite(callContext)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, analysis.actions.JoinComposite(actions)) }()
	if document, remote := analysis.remoteDocuments[address]; remote {
		actions.SetRepositorySource(analysis.repositorySource(document.identity))
	}

	bindings := analysis.bindings
	if analysis.bindSource != nil {
		bindings, err = analysis.bindSource(analysis.bindings, address)
		if err != nil {
			return fmt.Errorf("load configuration for action %q: %w", address, err)
		}
	}
	if err := analysis.checkRemoteMetadata(address, meta, snapshot, bindings, actions); err != nil {
		return err
	}
	scriptConfig := analysis.scriptConfig
	if bindings != nil {
		scriptConfig = bindings.Composite()
	}
	deployment, err := scriptanalysis.NewDeployment(analysis.sourceSnapshots, snapshot, address, meta.Path(), meta.SourceMapped)
	if err != nil {
		return err
	}
	parentScope := analysis.scriptScope
	scope := &scriptanalysis.Scope{Bindings: bindings, Paths: analysis.scriptPaths, Reader: analysis.reader, Config: scriptConfig, ConfigProvenance: analysis.configProvenance, Deployment: deployment, Composite: true, Context: callContext}
	if parentScope != nil {
		scope.Paths = parentScope.Paths
	}
	scope.Paths.Placements = actions.CheckoutState()
	execution.ActionOrigin(&scope.Paths, callContext, deployment.ActionPath())
	child := *analysis
	child.bindings = bindings
	child.actions = actions
	child.sourceSnapshot = snapshot
	child.scriptConfig = scriptConfig
	child.scriptScope = scope
	child.context = callContext
	var entered []workflowvisit.InvocationParticipant
	defer func() {
		for _, e := range slices.Backward(entered) {
			err = errors.Join(err, invocationOutput(bindings, e, snapshot, meta.Path(), snapshot.Reference(), func() error { return e.LeaveInvocation(callContext) }))
		}
	}()
	for _, participant := range parents {
		compositeCheckoutPaths(participant, actions)
		if err := invocationOutput(bindings, participant, snapshot, meta.Path(), snapshot.Reference(), func() error {
			return participant.EnterInvocation(workflowvisit.Invocation{Bindings: bindings, Context: callContext, ActionPath: deployment.ActionPath(), Source: snapshot, Path: meta.Path(), Actions: actions.Prepared()})
		}); err != nil {
			return err
		}
		entered = append(entered, participant)
	}
	if callContext.IsEntry() && len(analysis.scriptScopes) != 0 {
		analysis.scriptScopes[len(analysis.scriptScopes)-1] = scope
	} else {
		analysis.scriptScopes = append(analysis.scriptScopes, scope)
	}
	for step := range body.Steps() {
		if err := analysis.cancelled(); err != nil {
			return err
		}
		declaration := step
		actions.ObserveExecution(declaration)
		actions.ObserveCheckout(declaration)
		if err := child.collectScript(step, nil, nil); err != nil {
			return err
		}
		if _, action := declaration.Action(); action {
			if err := child.visitActionScripts(step, parents, func() error { return child.validateMetadataStep(step, scriptConfig) }); err != nil {
				return err
			}
			continue
		}
		if err := child.visitInvocationStep(step, entered); err != nil {
			return err
		}
	}
	analysis.hasEmbeddedPreStep = child.hasEmbeddedPreStep
	return nil
}

func (analysis *compositeAnalyzer) visitInvocationStep(step workflows.BoundStep, participants []workflowvisit.InvocationParticipant) error {
	for _, participant := range participants {
		compositeCheckoutPaths(participant, analysis.actions)
		if err := invocationOutput(analysis.bindings, participant, analysis.sourceSnapshot, analysis.scriptScope.Deployment.SourcePath(), step.Reference(), func() error {
			return workflowvisit.VisitWithOrigin(participant, step.IgnoreOrigin(analysis.jobID), workflowvisit.HasConfiguredIgnores(analysis.scriptConfig), func() error { return participant.VisitInvocationStep(step) })
		}); err != nil {
			return err
		}
	}
	return nil
}

func (analysis *compositeAnalyzer) validateMetadataStep(step workflows.BoundStep, config *configuration.Config) error {
	if err := analysis.sourceSnapshot.ValidateStep(step); err != nil {
		return err
	}
	declaration := step
	for _, pass := range analysis.passes {
		if parent, enabled := pass.(workflowvisit.MetadataParticipant); enabled {
			validation := parent.ForMetadata(analysis.actions)
			err := invocationOutput(analysis.bindings, validation, analysis.sourceSnapshot, analysis.scriptScope.Deployment.SourcePath(), step.Reference(), func() error {
				return workflowvisit.VisitWithOrigin(validation, declaration.IgnoreOrigin(analysis.jobID), workflowvisit.HasConfiguredIgnores(config), func() error { return validation.VisitStep(step) })
			})
			analysis.metadataFindings = append(analysis.metadataFindings, validation.Errs()...)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func compositeCheckoutPaths(rule workflowvisit.Pass, actions *localactions.Resolver) {
	participant, ok := rule.(workflowvisit.CheckoutParticipant)
	if !ok {
		return
	}
	participant.ApplyCheckout(actions)
}

func (analysis *compositeAnalyzer) describeCall(step workflows.BoundStep) (sourcetext.Reference, invocation.Facts, error) {
	if !analysis.sourceSnapshot.Present() {
		return sourcetext.Reference{}, invocation.Facts{}, errors.New("call source snapshot is unavailable")
	}
	site := step.Reference()
	declaration := step
	facts, err := execution.CallFacts(declaration, analysis.actions.Platform())
	return site, facts, err
}

func invocationOutput(bindings *rulebinding.Scope, rule workflowvisit.Rule, snapshot parsing.SourceSnapshot, path string, reference sourcetext.Reference, visit func() error) error {
	defer rule.AnnotateSince(rule.FindingCount(), func(finding *finding.Finding) {
		// Metadata declarations belong to their captured target. The run
		// binds the target after source admission. Other findings belong to this invocation.
		if bindings != nil && !finding.Binding.Valid() && (finding.MetadataIdentity == nil || finding.Source.Content == nil) {
			finding.Binding = bindings.Rule(finding.Rule).ID()
		}
		if origin := finding.SuppressionOrigin; origin != nil && origin.Path == "" {
			origin.Path = path
		}
		if finding.Path == "" {
			finding.Path = path
			finding.Source.Content = snapshot.Content()
			if finding.Reference == nil {
				finding.Reference = new(reference)
			}
		}
	})
	return visit()
}
