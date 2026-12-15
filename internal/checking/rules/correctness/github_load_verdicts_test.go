package correctness_test

import (
	"fmt"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/checking/rules/correctness"
	"actionlint.kjanat.dev/v2/internal/checking/rules/reporting"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"
)

const jobThatEchoes = `jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
`

func requireRuleFindings(t *testing.T, rule *define.Rule, source string, want ...string) {
	t.Helper()
	workflow, _ := parser.ParseWorkflow([]byte(source))
	if workflow == nil {
		t.Fatal("workflow did not parse")
	}
	bound := workflows.Bind("test", source, workflow, false, "").Workflow()
	checks := rule.Checks(define.RuleInputs{})
	var findings []reporting.StepFinding
	if checks.Workflow != nil {
		findings = append(findings, checks.Workflow(bound)...)
	}
	for _, job := range bound.Jobs() {
		if checks.Job != nil {
			findings = append(findings, checks.Job(job)...)
		}
		if checks.Step != nil {
			for step := range job.AllSteps() {
				findings = append(findings, checks.Step(step)...)
			}
		}
	}
	got := make([]string, 0, len(findings))
	for _, finding := range findings {
		got = append(got, fmt.Sprintf("%d:%d: %s", finding.Start.Line, finding.Start.Column, finding.Message))
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("findings differ\n got: %q\nwant: %q", got, want)
	}
}

func TestChoiceInputWithEmptyOptionsLoads(t *testing.T) {
	t.Parallel()
	requireRuleFindings(t, correctness.EventsRule, `on:
  workflow_dispatch:
    inputs:
      empty:
        type: choice
        options: []
      absent:
        type: choice
`+jobThatEchoes,
		`7:7: input type of "absent" is "choice" but "options" is not set`,
	)
}
