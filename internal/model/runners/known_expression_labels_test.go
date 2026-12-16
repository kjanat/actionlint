package runners_test

import (
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/runners"

	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"
)

func TestKnownExpressionRunnerLabels(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, runsOn, want string
	}{
		{"object typo", `${{ fromJSON('{"labels":["ubuntu-lates"]}') }}`, `label "ubuntu-lates" is unknown`},
		{"array typo", `${{ fromJSON('["ubuntu-lates"]') }}`, `label "ubuntu-lates" is unknown`},
		{"string typo", `${{ 'ubuntu-lates' }}`, `label "ubuntu-lates" is unknown`},
		{"valid object", `${{ fromJSON('{"labels":["ubuntu-latest"]}') }}`, ""},
		{"casing", `${{ fromJSON('{"LABELS":["UBUNTU-LATEST"]}') }}`, ""},
		{"group is not label", `${{ fromJSON('{"group":"custom-group"}') }}`, ""},
		{"group and labels", `${{ fromJSON('{"group":"custom-group","labels":"linux"}') }}`, ""},
		{"group does not hide typo", `${{ fromJSON('{"group":"custom-group","labels":"ubuntu-lates"}') }}`, `label "ubuntu-lates" is unknown`},
		{"conflicting array", `${{ fromJSON('["ubuntu-latest","windows-latest"]') }}`, `label "windows-latest" conflicts`},
		{"dynamic", `${{ fromJSON(vars.RUNNERS) }}`, ""},
		{"interpolation", `prefix-${{ 'ubuntu-lates' }}`, ""},
		{"invalid object label handled by expression rule", `${{ fromJSON('{"labels":[{}]}') }}`, ""},
		{"null handled by expression rule", `${{ fromJSON('{"labels":[null]}') }}`, ""},
		{"number coercion", `${{ fromJSON('{"labels":[42]}') }}`, `label "42" is unknown`},
		{"boolean coercion", `${{ fromJSON('{"labels":[false]}') }}`, `label "false" is unknown`},
		{"labels expression", `{labels: "${{ fromJSON('[\"ubuntu-lates\"]') }}"}`, `label "ubuntu-lates" is unknown`},
		{"conditional typo", `${{ github.ref == 'refs/heads/main' && 'ubuntu-latest' || 'ubuntu-lates' }}`, `label "ubuntu-lates" is unknown`},
		{"conditional typo after unknown operand", `${{ github.event.pull_request.head.repo.fork && 'ubuntu-lates' || 'ubuntu-latest' }}`, `label "ubuntu-lates" is unknown`},
		{"conditional labels typo", `{group: custom-group, labels: "${{ github.ref == 'refs/heads/main' && 'linux' || 'ubuntu-lates' }}"}`, `label "ubuntu-lates" is unknown`},
		{"conditional alternatives do not conflict", `${{ github.ref == 'refs/heads/main' && 'windows-latest' || 'ubuntu-latest' }}`, ""},
		{"conditional unknown result", `${{ vars.RUNNER || 'ubuntu-lates' }}`, ""},
		{"conditional on matrix row", `${{ matrix.os == 'windows' && 'ubuntu-lates' || 'ubuntu-latest' }}`, ""},
		{"conditional on strategy", `${{ strategy.job-index == 5 && 'ubuntu-lates' || 'ubuntu-latest' }}`, ""},
		{"conditional unknown branch", `${{ github.ref == 'refs/heads/main' && vars.RUNNER || 'ubuntu-lates' }}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := "on: push\njobs:\n  test:\n    runs-on: " + tc.runsOn + "\n    steps:\n      - run: echo ok\n"
			_, parseErrors := parser.ParseWorkflow([]byte(source))
			if len(parseErrors) != 0 {
				t.Fatal(parseErrors)
			}
			errs := runners.LabelRejections(runnerJobView(t, source), runners.KnownLabels(nil))
			if tc.want == "" && len(errs) != 0 || tc.want != "" && (len(errs) != 1 || !strings.Contains(errs[0].Reason, tc.want)) {
				t.Fatalf("wanted %q, got %v", tc.want, errs)
			}
		})
	}
}
