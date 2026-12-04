package expressions

import (
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/checking/rules/suspicious"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/model/workflows/mappings"
)

type stepEnvironmentScope struct {
	shared         map[string]bool
	earlier        map[string]suspicious.StepEnvironmentDeclaration
	actionInputs   map[string]bool
	exportsUnknown bool
}

func newStepEnvironmentScope(workflow *definition.Workflow, job *definition.Job) *stepEnvironmentScope {
	scope := &stepEnvironmentScope{
		shared: map[string]bool{}, earlier: map[string]suspicious.StepEnvironmentDeclaration{}, actionInputs: map[string]bool{},
	}
	var environments []*definition.Env
	var defaults []*definition.Defaults
	if workflow != nil {
		environments, defaults = append(environments, workflow.Env), append(defaults, workflow.Defaults)
	}
	environments, defaults = append(environments, job.Env), append(defaults, job.Defaults)
	for _, env := range environments {
		names, complete := environmentNames(env)
		if !complete || environmentMentionsExport(env) {
			return nil
		}
		for key := range names {
			scope.shared[key] = true
		}
	}
	for _, d := range defaults {
		if d != nil && d.Run != nil && (mentionsExport(d.Run.Shell) || mentionsExport(d.Run.Expression)) {
			return nil
		}
	}
	return scope
}

func (scope *stepEnvironmentScope) candidates(step workflows.BoundStep) map[string]suspicious.StepEnvironmentDeclaration {
	if scope == nil || scope.exportsUnknown || len(scope.earlier) == 0 {
		return nil
	}
	own, complete := environmentNames(step.Env)
	if !complete {
		return nil
	}
	candidates := map[string]suspicious.StepEnvironmentDeclaration{}
	for key, declaration := range scope.earlier {
		if !scope.shared[key] && !own[key] && !scope.actionInputs[key] {
			candidates[key] = declaration
		}
	}
	return candidates
}

func (scope *stepEnvironmentScope) record(step workflows.BoundStep) {
	if scope == nil {
		return
	}
	if stepMentionsExport(step) {
		scope.exportsUnknown = true
	}
	if action, ok := step.Action(); ok {
		if action.InputsExpression != nil || len(action.InputInsertions) != 0 {
			scope.exportsUnknown = true
		}
		for _, input := range action.Inputs {
			if input != nil && input.Name != nil {
				scope.actionInputs[suspicious.StepEnvironmentKey(input.Name.Value)] = true
			}
		}
	}
	for declaration := range workflows.Environment(step.Env).Declarations() {
		key := suspicious.StepEnvironmentKey(declaration.Name)
		if _, seen := scope.earlier[key]; !seen {
			scope.earlier[key] = suspicious.StepEnvironmentDeclaration{Name: declaration.Name, Line: declaration.Origin.Span.Start.Line}
		}
	}
}

func environmentNames(env *definition.Env) (map[string]bool, bool) {
	mapping := workflows.Environment(env)
	names := map[string]bool{}
	for declaration := range mapping.Declarations() {
		if declaration.State != mappings.KnownKey {
			return nil, false
		}
		names[suspicious.StepEnvironmentKey(declaration.Name)] = true
	}
	return names, mapping.Complete()
}

func stepMentionsExport(step workflows.BoundStep) bool {
	if environmentMentionsExport(step.Env) {
		return true
	}
	if run, ok := step.Run(); ok {
		return mentionsExport(run.Run) || mentionsExport(run.Shell)
	}
	if action, ok := step.Action(); ok {
		if mentionsExport(action.Entrypoint) || mentionsExport(action.Args) {
			return true
		}
		for _, input := range action.Inputs {
			if input != nil && mentionsExport(input.Value) {
				return true
			}
		}
	}
	return false
}

func environmentMentionsExport(env *definition.Env) bool {
	if env == nil {
		return false
	}
	if mentionsExport(env.Expression) {
		return true
	}
	for _, variable := range env.Vars {
		if variable != nil && mentionsExport(variable.Value) {
			return true
		}
	}
	return slices.ContainsFunc(env.Insertions, environmentMentionsExport)
}

func mentionsExport(text *definition.String) bool {
	lower := strings.ToLower(text.Text())
	for _, marker := range []string{"github_env", "github.env", "github['env']", "set-env", "exportvariable"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}
