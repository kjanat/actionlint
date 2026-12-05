package workflowvisit

import (
	"actionlint.kjanat.dev/v2/internal/input/configuration/rulebinding"
	"actionlint.kjanat.dev/v2/internal/input/references/actions/localactions"
	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/calls/callreferences"
	"actionlint.kjanat.dev/v2/internal/model/calls/invocation"
	"actionlint.kjanat.dev/v2/internal/model/parsing"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
)

type Invocation struct {
	Bindings     *rulebinding.Scope
	Context      invocation.Context
	InvokingStep workflows.BoundStep
	ActionPath   string

	Path    string
	Source  parsing.SourceSnapshot
	Actions localactions.ActionDefinitionLookup
}

type InvocationParticipant interface {
	Rule
	EnterInvocation(Invocation) error
	VisitInvocationStep(workflows.BoundStep) error
	VisitActionInvocation(ActionInvocation) error
	LeaveInvocation(invocation.Context) error
}

// ExpandedActionParticipant runs before the child invocation, in its declaring composite.
type ExpandedActionParticipant interface {
	InvocationParticipant
	VisitExpandedAction(workflows.BoundStep) error
}

type CheckoutParticipant interface {
	ApplyCheckout(*localactions.Resolver)
}

type (
	MetadataParticipant interface {
		Rule
		CheckStandaloneMetadata(*actionmeta.Metadata, parsing.SourceSnapshot, actionmeta.ReferencedFiles) error
		ForMetadata(*localactions.Resolver) MetadataParticipant
	}
)

// ActionInvocation describes the call after traversing any expanded children.
type ActionInvocation struct {
	Step          workflows.BoundStep
	ReferenceForm callreferences.Form
	Expanded      bool
	// HasPreStep records a declared native hook or a proven embedded repository pre-step.
	HasPreStep bool
}

// EmbedsRepositoryPreStep reports whether the runner registers this call's pre-step in the enclosing composite.
func (call ActionInvocation) EmbedsRepositoryPreStep() bool {
	return call.HasPreStep && (call.ReferenceForm == callreferences.FormRepository || call.ReferenceForm == callreferences.FormSelfRepository)
}
