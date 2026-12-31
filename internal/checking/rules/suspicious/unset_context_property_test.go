package suspicious

import (
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/evaluate"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/typecheck"
	"actionlint.kjanat.dev/v2/internal/model/contexts"
)

func parsedExpression(t *testing.T, expression string) syntax.Node {
	t.Helper()
	node, err := syntax.NewParser().ParseExpression(syntax.NewLexer(expression + "}}"))
	if err != nil {
		t.Fatal(err)
	}
	return node
}

func findingTexts(t *testing.T, expression string, findings []*typecheck.Error) []string {
	t.Helper()
	var texts []string
	for _, finding := range findings {
		if finding.Rule != "unset-context-property" {
			t.Fatalf("rule=%q", finding.Rule)
		}
		texts = append(texts, finding.Code+" "+expression[finding.Offset:finding.EndOffset]+" "+finding.Message)
	}
	return texts
}

func TestUnsetContextProperties(t *testing.T) {
	t.Parallel()
	const callingAction = " does not belong to this action here. It is empty when a workflow calls the action, and it belongs to the calling action when a composite action calls it. The runner sets "
	for _, tc := range []struct {
		name, expression, variable string
		moment                     contexts.EvaluationMoment
		want                       []string
	}{
		{"job field", "github.job", "", contexts.JobWithoutRunner, []string{"empty-context-property github.job github.job is empty here. GitHub evaluates this field without a runner, and only the runner sets github.job. Write the job ID instead"}},
		{"workflow field", "github.job", "", contexts.WorkflowWithoutRunner, []string{"empty-context-property github.job github.job is empty here. GitHub evaluates this field without a runner, and only the runner sets github.job"}},
		{"token", "secrets.TOKEN || github.token", "", contexts.JobWithoutRunner, []string{"empty-context-property github.token github.token is empty here. GitHub evaluates this field without a runner, and only the runner sets github.token. In the secrets of a called workflow, write secrets.GITHUB_TOKEN instead"}},
		{"step name", "github.workspace", "", contexts.StepNameAtJobSetup, []string{"empty-context-property github.workspace github.workspace is empty here. The runner evaluates this name before the first step, with only the values that GitHub sent with the job, and github.workspace is not one of them"}},
		{"job env", "github.output", "OUT", contexts.JobSetup, []string{"empty-context-property github.output github.output is empty here. The runner evaluates this field before the first step and sets github.output later"}},
		{"container env", "job.status", "STATUS", contexts.ContainerEnvironment, []string{"empty-context-property job.status job.status is empty here. The runner evaluates this field before the first step and sets job.status later"}},
		{"action path in a workflow", "GitHub['Action_Path']", "", contexts.RunStepInputs, []string{"empty-context-property GitHub['Action_Path'] github.action_path is empty here. The runner sets it only for the steps of a composite action"}},
		{"action ref in a workflow script", "github.action_ref", "", contexts.RunStepInputs, []string{"empty-context-property github.action_ref github.action_ref is empty here. The runner sets it only for a step that uses an action from a repository"}},
		{"action ref at job setup", "github.action_ref", "", contexts.JobSetup, []string{"empty-context-property github.action_ref github.action_ref is empty here. The runner evaluates this field before the first step and sets github.action_ref later"}},
		{"action ref in a composite script", "github.action_ref", "", contexts.CompositeRunStepInputs, []string{"empty-context-property github.action_ref github.action_ref is empty here. The runner clears it before it evaluates this field. Read it in the env of the step"}},
		{"step file in env", "github.output", "OUT", contexts.StepStart, []string{"context-property-of-another-step github.output github.output belongs to the previous step here, and it is empty in the first step. The runner evaluates this field before it sets github.output for this step"}},
		{"step file in composite env", "github.output", "OUT", contexts.CompositeStepStart, []string{"context-property-of-another-step github.output github.output belongs to the step that calls this action here. The runner evaluates this field before it sets github.output for this step"}},
		{"job output", "github.action_ref", "", contexts.JobEnd, []string{"context-property-of-another-step github.action_ref github.action_ref belongs to the last step of the job here. The runner evaluates this field after all steps"}},
		{"composite output", "github.action_path", "", contexts.CompositeOutput, []string{"context-property-of-another-step github.action_path github.action_path" + callingAction + "github.action_path only for the steps of a composite action. Write the value to GITHUB_OUTPUT in a step, and return steps.<step_id>.outputs.<name>"}},
		{"input default", "github.action_status", "", contexts.ActionInputDefault, []string{"context-property-of-another-step github.action_status github.action_status" + callingAction + "github.action_status only for the steps of a composite action"}},
		{"variable that the runner overwrites", "github.output", "GITHUB_OUTPUT", contexts.StepStart, nil},
		{"set property", "github.workspace", "", contexts.RunStepInputs, nil},
		{"whole context", "toJSON(github)", "", contexts.JobWithoutRunner, nil},
		{"dynamic property", "github[inputs.name]", "", contexts.JobWithoutRunner, nil},
		{"property of the event", "github.event.workspace", "", contexts.JobWithoutRunner, nil},
		{"operand without effect", "true || github.workspace", "", contexts.JobWithoutRunner, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			node := parsedExpression(t, tc.expression)
			got := findingTexts(t, tc.expression, UnsetContextProperties(node, evaluate.EvaluateSubexpressions(node), tc.moment, tc.variable))
			if !slices.Equal(got, tc.want) {
				t.Fatalf("findings=%q, want %q", got, tc.want)
			}
		})
	}
}

func TestUndeclaredJobContainers(t *testing.T) {
	t.Parallel()
	web := func(id string) (bool, bool) { return id == "web", true }
	unknown := func(string) (bool, bool) { return false, false }
	const (
		id      = "empty-context-property job.container.id job.container.id is empty. This job has no container"
		network = "empty-context-property job.container.network job.container.network is empty. This job has no container and no services"
		db      = `empty-context-property job.services.db job.services.db is empty. This job has no service "db"`
	)
	for _, tc := range []struct {
		name, expression string
		job              JobContainers
		want             []string
	}{
		{"no container", "job.container.id", JobContainers{Service: web}, []string{id}},
		{"no network", "job.container.network", JobContainers{Service: web}, []string{network}},
		{"container", "format('{0}{1}', job.container.id, job.container.network)", JobContainers{Container: true, Service: web}, nil},
		{"network of services", "job.container.network", JobContainers{Services: true, Service: web}, nil},
		{"ID beside services", "job.container.id", JobContainers{Services: true, Service: web}, []string{id}},
		{"declared service", "job.services.web.ports['80']", JobContainers{Services: true, Service: web}, nil},
		{"missing service", "job.services.db.id", JobContainers{Services: true, Service: web}, []string{db}},
		{"services from an expression", "job.services.db.id", JobContainers{Services: true, Service: unknown}, nil},
		{"test for a container", "job.container.id != ''", JobContainers{Service: web}, nil},
		{"reversed test", "null == job.container.id", JobContainers{Service: web}, nil},
		{"comparison with a value", "job.container.id == 'x'", JobContainers{Service: web}, []string{id}},
		{"test for a service", "job.services.db.id != ''", JobContainers{Services: true, Service: web}, nil},
		{"test for a port", "null == job.services.db.ports['5432']", JobContainers{Services: true, Service: web}, nil},
		{"fallback", "job.services.db.ports['5432'] || 5432", JobContainers{Services: true, Service: web}, nil},
		{"negated test", "!job.container.id", JobContainers{Service: web}, nil},
		{"combined tests", "(job.container.id || job.services.db.id) && 'container' || 'host'", JobContainers{Service: web}, nil},
		{"value after a test", "github.job && job.container.id", JobContainers{Service: web}, []string{id}},
		{"index of a tested value", "matrix.names[job.container.id] == ''", JobContainers{Service: web}, []string{id}},
		{"service with a value", "job.services.db.id == 'x'", JobContainers{Services: true, Service: web}, []string{db}},
		{"whole container", "toJSON(job.container)", JobContainers{Service: web}, nil},
		{"other property", "job.container.other", JobContainers{Service: web}, nil},
		{"other context", "matrix.container.id", JobContainers{Service: web}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			node := parsedExpression(t, tc.expression)
			got := findingTexts(t, tc.expression, UndeclaredJobContainers(node, evaluate.EvaluateSubexpressions(node), tc.job))
			if !slices.Equal(got, tc.want) {
				t.Fatalf("findings=%q, want %q", got, tc.want)
			}
		})
	}
}

func TestStepEnvironmentReferences(t *testing.T) {
	t.Parallel()
	declared := func(name string) bool { return name == "Dir" }
	for _, tc := range []struct {
		expression string
		want       int
	}{
		{"env.Dir", 1},
		{"ENV['Dir']", 1},
		{"env.dir", 0},
		{"env.OTHER", 0},
		{"env[inputs.name]", 0},
		{"github.Dir", 0},
		{"false && env.Dir", 0},
	} {
		t.Run(tc.expression, func(t *testing.T) {
			t.Parallel()
			node := parsedExpression(t, tc.expression)
			evaluation := evaluate.EvaluateSubexpressions(node)
			own := findingTexts(t, tc.expression, OwnStepEnvironmentReferences(node, evaluation, declared))
			action := findingTexts(t, tc.expression, ActionStepEnvironmentReferences(node, evaluation, declared))
			if len(own) != tc.want || len(action) != tc.want {
				t.Fatalf("findings=%q and %q, want %d each", own, action, tc.want)
			}
			if tc.want == 0 {
				return
			}
			if want := "env-of-the-same-step " + tc.expression + " env.Dir does not have the value from this step's env here. The runner evaluates all values of a step's env before it adds them to the env context. Repeat the value"; own[0] != want {
				t.Fatalf("finding=%q, want %q", own[0], want)
			}
			if want := "env-of-action-steps " + tc.expression + " env.Dir does not have the value from the steps of this action here. The runner evaluates outputs with the env context from before the first step. Write the value to GITHUB_OUTPUT in a step, and return steps.<step_id>.outputs.<name>"; action[0] != want {
				t.Fatalf("finding=%q, want %q", action[0], want)
			}
		})
	}
}
