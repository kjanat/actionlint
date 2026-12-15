package correctness_test

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking/rules/correctness"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/rulefixture"
)

func TestChoiceInputWithEmptyOptionsLoads(t *testing.T) {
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
