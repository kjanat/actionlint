package expressions

import (
	"fmt"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking/workflowvisit"
)

// GitHub failed the run of each caller at startup for a string default of a boolean or number input
// (probes 2026-12-08-input-default-order and 2026-12-08-workflow-call-quoted-default in
// actionlint-rs).
func TestInputDefaultThatYieldsAStringForABooleanOrNumberInput(t *testing.T) {
	t.Parallel()
	checker, workflow := newTestCheckerForSource(t, `on:
  workflow_call:
    inputs:
      text:
        type: string
      flag:
        type: boolean
        default: ${{ 'true' }}
      count:
        type: number
        default: ${{ inputs.text }}
      flag-from-number:
        type: boolean
        default: ${{ 5 }}
      count-from-boolean:
        type: number
        default: ${{ true }}
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
`)
	if err := workflowvisit.Visit(workflow, workflowvisit.Options{Passes: []workflowvisit.Pass{checker}}); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, finding := range checker.Findings() {
		if finding.Code == "input-default-result-type" {
			got = append(got, fmt.Sprintf("%d:%d %s/%s %s", finding.Start.Line, finding.Start.Column, finding.Rule, finding.Code, finding.Message))
		}
	}
	want := []string{
		`8:18 expression/input-default-result-type type of input "flag" must be bool but found type string`,
		`11:18 expression/input-default-result-type type of input "count" must be number but found type string`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("findings differ\n got: %q\nwant: %q", got, want)
	}
}
