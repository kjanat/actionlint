package correctness_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking/rules/correctness"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/rulefixture"
	"actionlint.kjanat.dev/v2/internal/model/severity"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"
)

func TestChoiceInputWithEmptyOptionsIsAWarningAtTheInputKey(t *testing.T) {
	t.Parallel()
	rulefixture.Require(t, correctness.EventsRule, `on:
  workflow_dispatch:
    inputs:
      empty:
        type: choice
        options: []
      absent:
        type: choice
`+rulefixture.JobThatEchoes,
		`4:7: warning: input type of "empty" is "choice" but its "options" is empty. GitHub loads the workflow and the input offers nothing to choose`,
		`7:7: error: input type of "absent" is "choice" but "options" is not set`,
	)
}

func TestWorkflowsFilterOnAnotherEventIsAWarningAtItsKey(t *testing.T) {
	t.Parallel()
	rulefixture.Require(t, correctness.EventsRule, `on:
  push:
    workflows: []
  pull_request:
    workflows: [CI]
`+rulefixture.JobThatEchoes,
		`3:5: warning: "workflows" filter is not available for push event. GitHub loads the workflow and the filter belongs to workflow_run event`,
		`5:5: warning: "workflows" filter is not available for pull_request event. GitHub loads the workflow and the filter belongs to workflow_run event`,
	)
}

func TestWorkflowRunRejectsAnEmptyWorkflowsFilter(t *testing.T) {
	t.Parallel()
	rulefixture.Require(t, correctness.EventsRule, `on:
  workflow_run:
    workflows: []
`+rulefixture.JobThatEchoes,
		`2:3: error: no workflow is configured for "workflow_run" event`,
	)
}

func TestEmptyPermissionsValueIsLeftToTheSyntaxCheck(t *testing.T) {
	t.Parallel()
	rulefixture.Require(t, correctness.PermissionsRule, `on: push
permissions:
jobs:
  test:
    permissions: none
    runs-on: ubuntu-latest
    steps:
      - run: echo
`,
		`5:18: error: "none" is invalid for permission for all the scopes. available values are "read-all", "write-all" or {}`,
	)
}

func TestFilterWithItsIgnoreFilterIsReportedAtTheIgnoreKey(t *testing.T) {
	t.Parallel()
	rulefixture.Require(t, correctness.EventsRule, `on:
  push:
    branches-ignore: [a]
    branches: [b]
  pull_request:
    paths: [a]
    paths-ignore: [b]
`+rulefixture.JobThatEchoes,
		`3:5: error: both "branches" and "branches-ignore" filters cannot be used for the same event "push". note: use '!' to negate patterns`,
		`7:5: error: both "paths" and "paths-ignore" filters cannot be used for the same event "pull_request". note: use '!' to negate patterns`,
	)
}

func TestFilterWithItsIgnoreFilterIsReportedOnAnEventWithoutThatFilter(t *testing.T) {
	t.Parallel()
	rulefixture.Require(t, correctness.EventsRule, `on:
  pull_request_review:
    paths: [a]
    paths-ignore: [b]
`+rulefixture.JobThatEchoes,
		`3:5: error: "paths" filter is not available for pull_request_review event. it is only for pull_request, pull_request_target, push events`,
		`4:5: error: "paths-ignore" filter is not available for pull_request_review event. it is only for pull_request, pull_request_target, push events`,
		`4:5: error: both "paths" and "paths-ignore" filters cannot be used for the same event "pull_request_review". note: use '!' to negate patterns`,
	)
}

func TestMoreThan25DispatchInputsAreReportedAtTheInputsKey(t *testing.T) {
	t.Parallel()
	var inputs strings.Builder
	for i := range 26 {
		fmt.Fprintf(&inputs, "      input%d:\n        type: string\n", i)
	}
	rulefixture.Require(t, correctness.EventsRule, "on:\n  workflow_dispatch:\n    inputs:\n"+inputs.String()+rulefixture.JobThatEchoes,
		`3:5: error: workflow_dispatch has 26 inputs, more than the 25 GitHub accepts. see https://docs.github.com/en/actions/using-workflows/events-that-trigger-workflows#providing-inputs`,
	)
}

func TestActivityTypeOnAnEventWithoutTypesIsReportedAtTheType(t *testing.T) {
	t.Parallel()
	rulefixture.Require(t, correctness.EventsRule, `on:
  push:
    types: [created, deleted]
  fork:
    types: []
`+rulefixture.JobThatEchoes,
		`3:13: error: activity type "created" cannot be specified for "push" Webhook event, which has no activity types`,
		`3:22: error: activity type "deleted" cannot be specified for "push" Webhook event, which has no activity types`,
	)
}

func TestOptionsOnAnInputOfAnotherTypeAreReportedAtTheOptions(t *testing.T) {
	t.Parallel()
	rulefixture.Require(t, correctness.EventsRule, `on:
  workflow_dispatch:
    inputs:
      filled:
        type: string
        options: [a, b]
      empty:
        options: []
      block:
        type: boolean
        options:
          - a
`+rulefixture.JobThatEchoes,
		`6:18: error: "options" can not be set to "filled" input because its input type is not "choice"`,
		`8:18: error: "options" can not be set to "empty" input because its input type is not "choice"`,
		`12:11: error: "options" can not be set to "block" input because its input type is not "choice"`,
	)
}

func TestLineBreakInABranchOrTagPatternIsAWarningAtThePattern(t *testing.T) {
	t.Parallel()
	rulefixture.Require(t, correctness.GlobRule, `on:
  push:
    branches: ["a\nb"]
    tags-ignore:
      - "v1\r\n"
      - |
        v2
    paths: ["a\nb"]
  workflow_run:
    workflows: ["Build\nCI"]
`+rulefixture.JobThatEchoes,
		`3:17: warning: branches pattern contains the line break U+000A, so it matches no branch`,
		`5:10: warning: tags-ignore pattern contains the line break U+000A, so it matches no tag`,
		`6:9: warning: tags-ignore pattern contains the line break U+000A, so it matches no tag`,
	)
}

func TestCarriageReturnInABranchPatternIsNamedByItsCodePoint(t *testing.T) {
	t.Parallel()
	rulefixture.Require(t, correctness.GlobRule, `on:
  pull_request:
    branches-ignore: ["a\rb"]
`+rulefixture.JobThatEchoes,
		`3:24: warning: branches-ignore pattern contains the line break U+000D, so it matches no branch`,
	)
}

func TestWorkflowsFilterOfOnlyNegatedPatternsIsReportedAtItsValue(t *testing.T) {
	t.Parallel()
	const finding = `error: workflow_run.workflows requires at least one positive workflow-name pattern`
	for value, position := range map[string]string{
		"['!CI']":         "3:16: ",
		"'!CI'":           "3:16: ",
		"\n      - '!CI'": "4:7: ",
	} {
		rulefixture.Require(t, correctness.GlobRule, "on:\n  workflow_run:\n    workflows: "+value+"\n"+rulefixture.JobThatEchoes, position+finding)
	}
}

func TestImageVersionVersionsAreNotCheckedAsFilterPatterns(t *testing.T) {
	t.Parallel()
	rulefixture.Require(t, correctness.GlobRule, `on:
  image_version:
    names: [x]
    versions: ['v[0-', '!']
`+rulefixture.JobThatEchoes)
}

func TestUnknownExcludeKeyIsReportedAtTheKeyAlsoWithoutAnAxis(t *testing.T) {
	t.Parallel()
	rulefixture.Require(t, correctness.MatrixRule, `on: push
jobs:
  without-axis:
    runs-on: ubuntu-latest
    strategy:
      matrix:
        include:
          - os: linux
        exclude:
          - os: linux
    steps:
      - run: echo
  with-axis:
    runs-on: ubuntu-latest
    strategy:
      matrix:
        os: [linux]
        exclude:
          - arch: arm64
    steps:
      - run: echo
`,
		`10:13: error: "os" in "exclude" section does not exist in matrix, which has no matrix variation`,
		`19:13: error: "arch" in "exclude" section does not exist in matrix. available matrix configurations are "os"`,
	)
}

func TestLiteralEmptyExcludeEntryIsLeftToTheSyntaxCheck(t *testing.T) {
	t.Parallel()
	rulefixture.Require(t, correctness.MatrixRule, `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    strategy:
      matrix:
        os: [linux]
        exclude:
          - {}
    steps:
      - run: echo
`)
}

func TestConstantConditionInAQuotedExpressionIsReportedAtTheExpression(t *testing.T) {
	t.Parallel()
	rulefixture.Require(t, correctness.IfCondRule, `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
        if: '${{ true }}'
      - run: echo
        if: ${{ true }}
      - run: echo
        if: 'true'
`,
		`7:14: error: constant expression "true" in condition is always truthy. remove the if: section`,
		`9:13: error: constant expression "true" in condition is always truthy. remove the if: section`,
		`11:13: error: constant expression "true" in condition is always truthy. remove the if: section`,
	)
}

func TestStepWithWaitAndWaitAllGetsNoReferenceCheck(t *testing.T) {
	t.Parallel()
	rulefixture.Require(t, correctness.ParallelStepsRule, `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - wait: missing
      - wait: build
        wait-all:
`,
		`6:15: error: "missing" is not the ID of a preceding background step. "wait" and "cancel" steps can only refer to an earlier step that has "background: true"`,
	)
}

// GitHub rejected each file with "Unexpected value 'if'" (runs 49972622037, 49972620468 and
// 49972623494 of kjanat/actionlint-rs).
func TestIfOnAWaitOrCancelStepIsOnlyAnUnknownKey(t *testing.T) {
	t.Parallel()
	for _, step := range []string{"wait: server", "wait-all:", "cancel: server"} {
		t.Run(step, func(t *testing.T) {
			t.Parallel()
			source := "on: push\njobs:\n  probe:\n    runs-on: ubuntu-slim\n    steps:\n      - id: server\n        run: sleep 5\n        background: true\n      - " + step + "\n        if: false\n"
			_, errs := parser.ParseWorkflow([]byte(source))
			var codes []string
			for _, err := range errs {
				codes = append(codes, fmt.Sprintf("%d:%d %s", err.Position.Line, err.Position.Column, err.Code))
			}
			if want := []string{"10:9 unknown-key"}; !slices.Equal(codes, want) {
				t.Fatalf("syntax errors: got %q, want %q", codes, want)
			}
			rulefixture.Require(t, correctness.IfCondRule, source)
		})
	}
}

// A wait for CHECKOUT finished at once and did not wait for the step with id: checkout. The wait
// with the same case waited (runs 49961001182 and 49961001161 of kjanat/actionlint-rs).
func TestWaitNamesABackgroundStepWithTheCaseOfItsID(t *testing.T) {
	t.Parallel()
	rulefixture.Require(t, correctness.ParallelStepsRule, `on: push
jobs:
  probe:
    runs-on: ubuntu-slim
    steps:
      - id: checkout
        run: sleep 5
        background: true
      - wait: CHECKOUT
      - wait: checkout
`,
		`9:15: warning: wait refers to "CHECKOUT", and the runner compares step IDs with their case, so it finds no background step to wait`,
	)
}

func TestWaitAndCancelReferenceCodes(t *testing.T) {
	t.Parallel()
	const earlier = "      - id: checkout\n        run: sleep 5\n        background: true\n      - id: regular\n        run: echo\n"
	for _, tc := range []struct {
		name, steps, wantCode string
		wantSeverity          severity.Severity
	}{
		{"wait in another case", earlier + "      - wait: CHECKOUT\n", "reference-to-step-not-in-background", severity.Warning},
		{"cancel in another case", earlier + "      - cancel: CHECKOUT\n", "reference-to-step-not-in-background", severity.Warning},
		{"wait for a step in sequence", earlier + "      - wait: regular\n", "reference-to-step-not-in-background", severity.Warning},
		{"wait for no step", earlier + "      - wait: missing\n", "reference-to-unknown-step", severity.Error},
		{"wait for a reserved ID", earlier + "      - wait: __checkout\n", "reference-to-reserved-step-id", severity.Error},
		{"cancel of its own step", earlier + "      - id: stop\n        cancel: STOP\n", "step-references-itself", severity.Error},
		{"wait for a background step", earlier + "      - wait: checkout\n", "", ""},
		{"wait for a child of a parallel group", earlier + "      - parallel:\n          - id: inner\n            run: sleep 10\n          - run: echo\n      - wait: inner\n", "reference-to-step-not-in-background", severity.Warning},
		{"cancel of a child of a parallel group in another case", earlier + "      - parallel:\n          - id: inner\n            run: sleep 10\n          - run: echo\n      - cancel: INNER\n", "reference-to-step-not-in-background", severity.Warning},
		{"wait for a child of a parallel group with background", earlier + "      - parallel:\n          - id: inner\n            run: sleep 10\n            background: true\n          - run: echo\n      - wait: inner\n", "reference-to-step-not-in-background", severity.Warning},
		{"cancel of a child of a parallel group", earlier + "      - parallel:\n          - id: inner\n            run: sleep 10\n          - run: echo\n      - cancel: inner\n", "reference-to-step-not-in-background", severity.Warning},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n" + tc.steps
			workflow, _ := parser.ParseWorkflow([]byte(source))
			if workflow == nil {
				t.Fatal("workflow did not parse")
			}
			var got []string
			for _, job := range workflows.Bind("test", source, workflow, false, "").Workflow().Jobs() {
				for _, finding := range correctness.ParallelSteps(job) {
					if finding.Code != "" {
						got = append(got, string(finding.Severity)+" "+finding.Code)
					}
				}
			}
			var want []string
			if tc.wantCode != "" {
				want = []string{string(tc.wantSeverity) + " " + tc.wantCode}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("findings %q, want %q", got, want)
			}
		})
	}
}
