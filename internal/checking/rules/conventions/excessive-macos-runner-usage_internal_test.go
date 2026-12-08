package conventions

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
)

func TestMayCancelInProgress(t *testing.T) {
	t.Parallel()
	expression := func(text string) *definition.String { return &definition.String{Value: text} }
	for _, tc := range []struct {
		name        string
		concurrency *definition.Concurrency
		want        bool
	}{
		{"absent", nil, false},
		{"group only", &definition.Concurrency{Group: expression("ci")}, false},
		{"literal true", &definition.Concurrency{CancelInProgress: &definition.Bool{Value: true}}, true},
		{"literal false", &definition.Concurrency{CancelInProgress: &definition.Bool{}}, false},
		{"constant false", &definition.Concurrency{CancelInProgress: &definition.Bool{Expression: expression("${{ false }}")}}, false},
		{"constant true", &definition.Concurrency{CancelInProgress: &definition.Bool{Expression: expression("${{ true }}")}}, true},
		{"other event", &definition.Concurrency{CancelInProgress: &definition.Bool{Expression: expression("${{ github.event_name == 'push' }}")}}, false},
		{"this event", &definition.Concurrency{CancelInProgress: &definition.Bool{Expression: expression("${{ github.event_name == 'pull_request' }}")}}, true},
		{"unknown cancellation", &definition.Concurrency{CancelInProgress: &definition.Bool{Expression: expression("${{ vars.CANCEL == 'yes' }}")}}, true},
		// GitHub increments run_number for each run of a workflow.
		// https://docs.github.com/actions/reference/workflows-and-actions/contexts#github-context
		{"run-dependent cancellation", &definition.Concurrency{Group: expression("ci"), CancelInProgress: &definition.Bool{Expression: expression("${{ github.run_number > 1 }}")}}, true},
		{"mapping with run-dependent cancellation", &definition.Concurrency{Expression: expression(`${{ fromJSON(format('{{"group":"ci","cancel-in-progress":{0}}}', github.run_number > 1)) }}`)}, true},
		{"group name expression", &definition.Concurrency{Expression: expression("${{ 'ci' }}")}, false},
		{"number expression", &definition.Concurrency{Expression: expression("${{ 1 }}")}, false},
		{"mapping without cancellation", &definition.Concurrency{Expression: expression(`${{ fromJSON('{"group":"ci"}') }}`)}, false},
		{"mapping with false", &definition.Concurrency{Expression: expression(`${{ fromJSON('{"group":"ci","cancel-in-progress":false}') }}`)}, false},
		{"mapping with string", &definition.Concurrency{Expression: expression(`${{ fromJSON('{"group":"ci","cancel-in-progress":"true"}') }}`)}, false},
		{"mapping with true", &definition.Concurrency{Expression: expression(`${{ fromJSON('{"group":"ci","cancel-in-progress":true}') }}`)}, true},
		{"group of the run id", &definition.Concurrency{Group: expression("${{ github.run_id }}"), CancelInProgress: &definition.Bool{Value: true}}, false},
		{"group of the workflow and the run id", &definition.Concurrency{Group: expression("${{ github.workflow }}-${{ github.run_id }}"), CancelInProgress: &definition.Bool{Value: true}}, false},
		{"group of the run number", &definition.Concurrency{Group: expression("ci-${{ github.run_number }}"), CancelInProgress: &definition.Bool{Expression: expression("${{ true }}")}}, false},
		{"group of the pull request", &definition.Concurrency{Group: expression("${{ github.workflow }}-${{ github.event.pull_request.number || github.ref }}"), CancelInProgress: &definition.Bool{Value: true}}, true},
		{"group of the head ref with a run id fallback", &definition.Concurrency{Group: expression("${{ github.head_ref || github.run_id }}"), CancelInProgress: &definition.Bool{Value: true}}, true},
		{"group with an unparsable expression", &definition.Concurrency{Group: expression("${{ ( }}"), CancelInProgress: &definition.Bool{Value: true}}, true},
		{"mapping with the run id as group", &definition.Concurrency{Expression: expression(`${{ fromJSON(format('{{"group":"{0}","cancel-in-progress":true}}', github.run_id)) }}`)}, false},
		{"mapping with a non-unique group", &definition.Concurrency{Expression: expression(`${{ fromJSON(format('{{"group":"{0}","cancel-in-progress":true}}', github.run_number > 1 && 'ci' || 'initial')) }}`)}, true},
		{"unknown expression", &definition.Concurrency{Expression: expression("${{ vars.CONCURRENCY }}")}, true},
		{"unparsable expression", &definition.Concurrency{Expression: expression("${{ ( }}")}, true},
	} {
		if got := mayCancelInProgress(tc.concurrency, "pull_request"); got != tc.want {
			t.Errorf("%s: may cancel = %t, want %t", tc.name, got, tc.want)
		}
	}
}
