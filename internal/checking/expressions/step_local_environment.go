package expressions

import (
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/checking/rules/suspicious"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/languages/runnerjson"
	"actionlint.kjanat.dev/v2/internal/model/runners/runnerapi"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/model/workflows/mappings"
)

type stepEnvironmentScope struct {
	shared         []string
	earlier        []suspicious.StepEnvironmentDeclaration
	actionInputs   []string
	exportsUnknown bool
	names          environmentNameComparison
}

// Runners build env with OrdinalIgnoreCase on Windows and Ordinal elsewhere: https://github.com/actions/runner/blob/a3df03d35a925d4e832af530442be1eea7412df4/src/Runner.Worker/StepsRunner.cs#L101-L105
type environmentNameComparison struct {
	windowsPossible, caseSensitivePossible bool
}

func environmentNameComparisonFor(systems []runnerapi.OS) environmentNameComparison {
	comparison := environmentNameComparison{}
	for _, system := range systems {
		switch system {
		case runnerapi.Windows:
			comparison.windowsPossible = true
		case runnerapi.Linux, runnerapi.MacOS:
			comparison.caseSensitivePossible = true
		case runnerapi.UnknownOS:
			comparison.windowsPossible, comparison.caseSensitivePossible = true, true
		}
	}
	if !comparison.windowsPossible && !comparison.caseSensitivePossible {
		return environmentNameComparison{windowsPossible: true, caseSensitivePossible: true}
	}
	return comparison
}

func (c environmentNameComparison) mayName(declared, reference string) bool {
	return declared == reference || c.windowsPossible && sameEnvironmentName(declared, reference)
}

func (c environmentNameComparison) alwaysNames(declared, reference string) bool {
	return declared == reference || !c.caseSensitivePossible && sameEnvironmentName(declared, reference)
}

func sameEnvironmentName(left, right string) bool {
	return runnerjson.OrdinalIgnoreCaseKey(left) == runnerjson.OrdinalIgnoreCaseKey(right)
}

func newStepEnvironmentScope(workflow *definition.Workflow, job *definition.Job, systems []runnerapi.OS) *stepEnvironmentScope {
	scope := &stepEnvironmentScope{names: environmentNameComparisonFor(systems)}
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
		scope.shared = append(scope.shared, names...)
	}
	for _, d := range defaults {
		if d != nil && d.Run != nil && (mentionsExport(d.Run.Shell) || mentionsExport(d.Run.Expression)) {
			return nil
		}
	}
	return scope
}

func (scope *stepEnvironmentScope) candidates(step workflows.BoundStep) (fields, env suspicious.EarlierStepEnvironment) {
	if scope == nil || scope.exportsUnknown || len(scope.earlier) == 0 {
		return nil, nil
	}
	env = func(reference string) (suspicious.StepEnvironmentDeclaration, bool) {
		if scope.declares(scope.shared, reference) || scope.namesActionInput(reference) {
			return suspicious.StepEnvironmentDeclaration{}, false
		}
		return scope.earlierDeclaration(reference)
	}
	own, complete := environmentNames(step.Env)
	if !complete {
		return nil, env
	}
	fields = func(reference string) (suspicious.StepEnvironmentDeclaration, bool) {
		if scope.declares(own, reference) {
			return suspicious.StepEnvironmentDeclaration{}, false
		}
		return env(reference)
	}
	return fields, env
}

func (scope *stepEnvironmentScope) ownDeclarations(step workflows.BoundStep) func(reference string) bool {
	if scope == nil || scope.exportsUnknown {
		return nil
	}
	own, _ := environmentNames(step.Env)
	if len(own) == 0 {
		return nil
	}
	return func(reference string) bool {
		_, earlier := scope.earlierDeclaration(reference)
		return slices.Contains(own, reference) && !earlier && !scope.declares(scope.shared, reference) && !scope.namesActionInput(reference)
	}
}

func (scope *stepEnvironmentScope) namesActionInput(reference string) bool {
	return slices.ContainsFunc(scope.actionInputs, func(input string) bool { return sameEnvironmentName(input, reference) })
}

func (scope *stepEnvironmentScope) declares(names []string, reference string) bool {
	return slices.ContainsFunc(names, func(name string) bool { return scope.names.alwaysNames(name, reference) })
}

func (scope *stepEnvironmentScope) earlierDeclaration(reference string) (suspicious.StepEnvironmentDeclaration, bool) {
	for _, matches := range []func(string, string) bool{func(declared, reference string) bool { return declared == reference }, scope.names.mayName} {
		if index := slices.IndexFunc(scope.earlier, func(d suspicious.StepEnvironmentDeclaration) bool { return matches(d.Name, reference) }); index >= 0 {
			return scope.earlier[index], true
		}
	}
	return suspicious.StepEnvironmentDeclaration{}, false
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
				scope.actionInputs = append(scope.actionInputs, input.Name.Value)
			}
		}
	}
	for declaration := range workflows.Environment(step.Env).Declarations() {
		if !slices.ContainsFunc(scope.earlier, func(d suspicious.StepEnvironmentDeclaration) bool { return d.Name == declaration.Name }) {
			scope.earlier = append(scope.earlier, suspicious.StepEnvironmentDeclaration{Name: declaration.Name, Line: declaration.Origin.Span.Start.Line})
		}
	}
}

func environmentNames(env *definition.Env) ([]string, bool) {
	mapping := workflows.Environment(env)
	var names []string
	for declaration := range mapping.Declarations() {
		if declaration.State != mappings.KnownKey {
			return nil, false
		}
		names = append(names, declaration.Name)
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
	for _, marker := range []string{"github_env", "set-env", "exportvariable"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return expressionsMayReadEnvironmentFile(text.Text())
}

func expressionsMayReadEnvironmentFile(text string) bool {
	found := false
	complete := visitExpressions(text, func(node syntax.Node) { found = found || readsEnvironmentFile(node) })
	return found || !complete
}

func readsEnvironmentFile(node syntax.Node) bool {
	switch node := node.(type) {
	case *syntax.ObjectDerefNode:
		variable, ok := node.Receiver.(*syntax.VariableNode)
		return ok && strings.EqualFold(variable.Name, "github") && strings.EqualFold(node.Property, "env")
	case *syntax.IndexAccessNode:
		variable, ok := node.Operand.(*syntax.VariableNode)
		if !ok || !strings.EqualFold(variable.Name, "github") {
			return false
		}
		key, literal := node.Index.(*syntax.StringNode)
		return !literal || strings.EqualFold(key.Value, "env")
	default:
		return false
	}
}
