package conventions

import (
	"strconv"
	"strings"

	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/checking/rules/reporting"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/model/workflows"

	"github.com/mattn/go-runewidth"
)

// StepNameColumnsVisibleInJobLogWithoutTruncation is 506 px, the step name line on GitHub's job log page in a 1012 px window, divided by 6.92 px, the widest measured column in prose step names.
const StepNameColumnsVisibleInJobLogWithoutTruncation = 73

var StepNameTruncatedInJobLogRule = &define.Rule{
	Name:         "step-name-truncated-in-job-log",
	Description:  "Report step names that GitHub's job log page may cut short",
	Category:     "conventions",
	Subcategory:  "steps",
	Maturity:     "nursery",
	DefaultLevel: "info",
	Explanation: "Report a step name wider than " + strconv.Itoa(StepNameColumnsVisibleInJobLogWithoutTruncation) + " columns. " +
		"GitHub's job log page shows each step name in one line and ends a longer name with an ellipsis. " +
		"In a 1012 px wide browser window, a name of about " + strconv.Itoa(StepNameColumnsVisibleInJobLogWithoutTruncation) + " columns fills that line. " +
		"Wide characters such as CJK ideographs and emoji count as two columns. Names with ${{ }} expressions are skipped.",
	Help: "Shorten the step name, and move details into the step's script or a comment.",
	Examples: []rule.Example{rule.WorkflowExample("",
		"    steps:\n      - name: Select the checks to run from the build dependencies and the commit trailers of the pull request head\n        run: echo ok\n",
		"    steps:\n      - name: Select checks from build dependencies and PR trailers\n        run: echo ok\n")},
	Checks: define.Fixed(define.Checks{Step: StepNameTruncatedInJobLog}),
}

var stepNameDisplayWidth = runewidth.Condition{StrictEmojiNeutral: true}

func StepNameTruncatedInJobLog(step workflows.BoundStep) []reporting.StepFinding {
	findings := reporting.Collector{Step: step}
	if !step.Present() || step.Name == nil || step.Name.ContainsExpression() {
		return findings.Findings
	}
	name := step.Name
	columns := stepNameDisplayWidth.StringWidth(strings.Join(strings.FieldsFunc(name.Value, isHTMLWhitespace), " "))
	if columns > StepNameColumnsVisibleInJobLogWithoutTruncation {
		findings.Errorf(name.Pos,
			"step name is %d columns wide. GitHub's job log page may end names wider than %d columns with an ellipsis",
			columns, StepNameColumnsVisibleInJobLogWithoutTruncation)
	}
	return findings.Findings
}

func isHTMLWhitespace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\f' || r == '\r'
}
