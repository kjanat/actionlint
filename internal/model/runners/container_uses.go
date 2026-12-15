package runners

import (
	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"

	"actionlint.kjanat.dev/v2/internal/model/workflows/conditions"
)

type ContainerUseKind uint8

const (
	JobContainer ContainerUseKind = iota
	ServiceContainer
	DockerAction
)

type ContainerUse struct {
	Target   ContainerTarget
	Kind     ContainerUseKind
	Name     string
	Position sourcetext.Position
}

// MayRun excludes an alternative only when a condition is provably false.
func (target ContainerTarget) MayRun(conditionList ...string) bool {
	for _, condition := range conditionList {
		if condition == "" {
			continue
		}
		node, err, _ := syntax.ParseConditionExpression(condition)
		if err == nil && conditions.NeverRunsWithVariables(node, target.LookupExpressionVariable) {
			return false
		}
	}
	return true
}

func containerUse(target ContainerTarget, kind ContainerUseKind, name string, pos *sourcetext.Position) ContainerUse {
	use := ContainerUse{Target: target, Kind: kind, Name: name}
	if pos != nil {
		use.Position = *pos
	}
	return use
}

func (k *Knowledge) JobContainerUses(job workflows.BoundJob) []ContainerUse {
	targets := k.ContainerLimitations(job)
	var uses []ContainerUse
	add := func(container *definition.Container, kind ContainerUseKind, name string) {
		if container == nil {
			return
		}
		position := container.Pos
		if kind == JobContainer {
			position = container.ValuePos
		}
		for _, target := range targets {
			image := workflows.Scalar(container.Image)
			if container.Expression != nil {
				image = target.Evaluate(container.Expression.Value)
				if objectImage, ok := image.Prop("image"); ok {
					image = objectImage
				}
			} else if container.Image.ContainsExpression() {
				image = target.Evaluate(container.Image.Value)
			}
			if text, known := image.ScalarString(); known && text != "" && target.MayRun(job.If.Text()) {
				uses = append(uses, containerUse(target, kind, name, position))
			}
		}
	}
	add(job.Container, JobContainer, "")
	if job.Services == nil {
		return uses
	}
	for name, service := range job.Services.Value {
		if service != nil {
			add(service.Container, ServiceContainer, name)
		}
	}
	if expression := job.Services.Expression; expression != nil {
		for _, target := range targets {
			services := target.Evaluate(expression.Value)
			for name, service := range services.Props() {
				image, present := service.Prop("image")
				if text, known := image.ScalarString(); present && known && text != "" && target.MayRun(job.If.Text()) {
					uses = append(uses, containerUse(target, ServiceContainer, name, expression.Pos))
				}
			}
		}
	}
	return uses
}

// DockerActionUses callers must first establish that the action uses Docker.
func DockerActionUses(step workflows.BoundStep, targets []ContainerTarget, guards []string) []ContainerUse {
	action, present := step.Action()
	if !present {
		return nil
	}
	var uses []ContainerUse
	for _, target := range targets {
		if target.MayRun(guards...) && target.MayRun(step.If.Text()) {
			var pos *sourcetext.Position
			if action.Uses != nil {
				pos = action.Uses.Pos
			}
			uses = append(uses, containerUse(target, DockerAction, action.Uses.Text(), pos))
		}
	}
	return uses
}
