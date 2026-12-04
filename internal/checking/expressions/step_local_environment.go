package expressions

import (
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/checking/rules/suspicious"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/model/workflows/mappings"
	"actionlint.kjanat.dev/v2/internal/model/workflows/stepcontracts"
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

func (scope *stepEnvironmentScope) candidates(step workflows.BoundStep) (fields, env map[string]suspicious.StepEnvironmentDeclaration) {
	if scope == nil || scope.exportsUnknown || len(scope.earlier) == 0 {
		return nil, nil
	}
	env = map[string]suspicious.StepEnvironmentDeclaration{}
	for key, declaration := range scope.earlier {
		if !scope.shared[key] && !scope.actionInputs[key] {
			env[key] = declaration
		}
	}
	own, complete := environmentNames(step.Env)
	if !complete {
		return nil, env
	}
	fields = map[string]suspicious.StepEnvironmentDeclaration{}
	for key, declaration := range env {
		if !own[key] {
			fields[key] = declaration
		}
	}
	return fields, env
}

func (scope *stepEnvironmentScope) record(step workflows.BoundStep, declaredExports *stepcontracts.DeclaredContractEntries) {
	if scope == nil {
		return
	}
	if declaredExports != nil {
		for _, entry := range declaredExports.Entries {
			scope.shared[suspicious.StepEnvironmentKey(entry.Name)] = true
		}
	}
	if stepMentionsExport(step, declaredExports != nil) {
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

func stepMentionsExport(step workflows.BoundStep, runScriptExportsDeclared bool) bool {
	if environmentMentionsExport(step.Env) {
		return true
	}
	if run, ok := step.Run(); ok {
		return !runScriptExportsDeclared && mentionsExport(run.Run) || mentionsExport(run.Shell)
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
	for {
		start := strings.Index(text, "${{")
		if start < 0 {
			return false
		}
		text = text[start+3:]
		lexer := syntax.NewLexer(text)
		expr, err := syntax.NewParser().ParseExpression(lexer)
		if err != nil {
			return true
		}
		found := false
		syntax.Visit(expr, func(node, _ syntax.Node, entering bool) {
			found = found || entering && readsEnvironmentFile(node)
		})
		if found {
			return true
		}
		text = text[lexer.Offset():]
	}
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
