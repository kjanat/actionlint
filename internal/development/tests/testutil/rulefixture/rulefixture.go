// Package rulefixture runs one native rule on a workflow source and formats its findings.
package rulefixture

import (
	"fmt"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/checking/rules/reporting"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"
)

const JobThatEchoes = `jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
`

func Findings(t *testing.T, rule *define.Rule, source string) []string {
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
	formatted := make([]string, 0, len(findings))
	for _, finding := range findings {
		formatted = append(formatted, fmt.Sprintf("%d:%d: %s: %s", finding.Start.Line, finding.Start.Column, finding.Severity.Effective(), finding.Message))
	}
	slices.Sort(formatted)
	return formatted
}

func Require(t *testing.T, rule *define.Rule, source string, want ...string) {
	t.Helper()
	got := Findings(t, rule, source)
	want = slices.Sorted(slices.Values(want))
	if !slices.Equal(got, want) {
		t.Fatalf("findings differ\n got: %q\nwant: %q", got, want)
	}
}
