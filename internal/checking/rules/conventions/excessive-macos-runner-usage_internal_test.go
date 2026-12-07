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
		{"group name expression", &definition.Concurrency{Expression: expression("${{ 'ci' }}")}, false},
		{"number expression", &definition.Concurrency{Expression: expression("${{ 1 }}")}, false},
		{"mapping without cancellation", &definition.Concurrency{Expression: expression(`${{ fromJSON('{"group":"ci"}') }}`)}, false},
		{"mapping with false", &definition.Concurrency{Expression: expression(`${{ fromJSON('{"group":"ci","cancel-in-progress":false}') }}`)}, false},
		{"mapping with string", &definition.Concurrency{Expression: expression(`${{ fromJSON('{"group":"ci","cancel-in-progress":"true"}') }}`)}, false},
		{"mapping with true", &definition.Concurrency{Expression: expression(`${{ fromJSON('{"group":"ci","cancel-in-progress":true}') }}`)}, true},
		{"unknown expression", &definition.Concurrency{Expression: expression("${{ vars.CONCURRENCY }}")}, true},
		{"unparsable expression", &definition.Concurrency{Expression: expression("${{ ( }}")}, true},
	} {
		if got := mayCancelInProgress(tc.concurrency, "pull_request"); got != tc.want {
			t.Errorf("%s: may cancel = %t, want %t", tc.name, got, tc.want)
		}
	}
}
