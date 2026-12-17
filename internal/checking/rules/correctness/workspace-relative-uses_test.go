package correctness_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/checking/rules/correctness"
	"actionlint.kjanat.dev/v2/internal/checking/rules/reporting"
	"actionlint.kjanat.dev/v2/internal/checking/workflowvisit"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/rulefixture"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/model/applicability"
	"actionlint.kjanat.dev/v2/internal/model/calls/callreferences"
	"actionlint.kjanat.dev/v2/internal/model/parsing"
	"actionlint.kjanat.dev/v2/internal/model/severity"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"
)

const (
	workspacePathWithoutAKnownCheckoutMessage = `"./local" reads the runner workspace, and no earlier step is known to check out this repository there`
	workspacePathInActionManifestMessage      = `"./inner" reads the workspace of the calling job, which holds what the caller checked out`
	localActionBeforeCheckoutMessage          = `"./local" runs from the runner workspace, and no earlier step checks out a repository, so the runner finds no action there`
)

func selfHostedJobWithSteps(steps string) string {
	return "on: push\njobs:\n  test:\n    runs-on: self-hosted\n    steps:\n" + steps
}

func gitHubHostedJobWithSteps(steps string) string {
	return "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n" + steps
}

func positionsSeveritiesRulesAndCodes(findings []reporting.StepFinding) []string {
	formatted := make([]string, 0, len(findings))
	for _, finding := range findings {
		formatted = append(formatted, fmt.Sprintf("%d:%d %s %s/%s", finding.Start.Line, finding.Start.Column, finding.Severity, finding.Rule, finding.Code))
	}
	return formatted
}

func workspaceRelativeUsesFindingsInWorkflow(t *testing.T, inputs define.RuleInputs, source string) []reporting.StepFinding {
	t.Helper()
	workflow, _ := parser.ParseWorkflow([]byte(source))
	if workflow == nil {
		t.Fatal("workflow did not parse")
	}
	checks := correctness.WorkspaceRelativeUsesRule.Checks(inputs)
	var findings []reporting.StepFinding
	for _, job := range workflows.Bind("test", source, workflow, false, "").Workflow().Jobs() {
		findings = append(findings, checks.Job(job)...)
		for step := range job.AllSteps() {
			if action, isAction := step.Action(); isAction && action.Uses != nil {
				findings = append(findings, checks.ActionInvocation(workflowvisit.ActionInvocation{Step: step, ReferenceForm: callreferences.FormOf(action.Uses.Value)})...)
			}
		}
	}
	return findings
}

func workspaceRelativeUsesFindingsInActionManifest(t *testing.T, inputs define.RuleInputs, source string) []reporting.StepFinding {
	t.Helper()
	document := parsing.Action("action.yml", []byte(source))
	if document.Facts == nil {
		t.Fatalf("action manifest did not parse: %v", document.ParseError)
	}
	checks := correctness.WorkspaceRelativeUsesRule.Checks(inputs)
	manifest := workflows.BindAction("action.yml", source, document.Facts, document.Metadata.Runs.Using, nil, true)
	var findings []reporting.StepFinding
	for _, job := range manifest.Workflow().Jobs() {
		findings = append(findings, checks.Job(job)...)
	}
	for step := range manifest.ActionBody().Steps() {
		if action, isAction := step.Action(); isAction && action.Uses != nil {
			findings = append(findings, checks.ActionInvocation(workflowvisit.ActionInvocation{Step: step, ReferenceForm: callreferences.FormOf(action.Uses.Value)})...)
		}
	}
	return findings
}

func sourceWithEveryFixApplied(t *testing.T, source string, findings []reporting.StepFinding) string {
	t.Helper()
	fixed := source
	for _, finding := range slices.Backward(findings) {
		if len(finding.Fixes) != 1 || finding.Fixes[0].Applicability != applicability.Suggested || finding.Fixes[0].Applicability.Automatic() || len(finding.Fixes[0].Edits) != 1 {
			t.Fatalf("finding needs one suggested fix with one edit: %+v", finding.Finding)
		}
		edit := finding.Fixes[0].Edits[0]
		fixed = applyEdit(fixed, edit.Start, edit.End, edit.Replacement)
	}
	return fixed
}

// The runner resolves "./path" in a composite step against the workspace and "$/path" against the repository of the action.
// https://github.com/actions/runner/blob/4f3a1023d8715cf4e18d94a16429ba99901182ac/src/Runner.Worker/ActionManager.cs#L855-L866
func TestWorkspacePathInActionManifestIsAWarningWithASuggestedFix(t *testing.T) {
	t.Parallel()
	const manifest = `name: n
description: d
runs:
  using: composite
  steps:
    - uses: ./inner
    - uses: $/inner
    - uses: "./quoted"
`
	findings := workspaceRelativeUsesFindingsInActionManifest(t, define.RuleInputs{}, manifest)
	if len(findings) != 2 {
		t.Fatalf("findings: %+v", findings)
	}
	first, second := findings[0], findings[1]
	if first.Code != "workspace-path-without-a-known-checkout" || first.Severity != severity.Warning || first.Message != workspacePathInActionManifestMessage ||
		first.Help != `write "$/inner" to run the action from the repository of this action at the same revision` ||
		first.Start.Line != 6 || first.Start.Column != 13 || !first.Step.Present() || first.Fixes[0].Description != `Write "$/inner"` {
		t.Fatalf("first finding: %+v", first.Finding)
	}
	if second.Code != "workspace-path-without-a-known-checkout" || second.Severity != severity.Warning ||
		second.Message != `"./quoted" reads the workspace of the calling job, which holds what the caller checked out` ||
		second.Help != `write "$/quoted" to run the action from the repository of this action at the same revision` ||
		second.Start.Line != 8 || second.Start.Column != 13 || second.Fixes[0].Description != `Write "$/quoted"` {
		t.Fatalf("second finding: %+v", second.Finding)
	}
	fixed := sourceWithEveryFixApplied(t, manifest, findings)
	if want := strings.NewReplacer("- uses: ./inner", "- uses: $/inner", `"./quoted"`, `"$/quoted"`).Replace(manifest); fixed != want {
		t.Fatalf("fixed manifest:\n%s\nwant:\n%s", fixed, want)
	}
	if again := workspaceRelativeUsesFindingsInActionManifest(t, define.RuleInputs{}, fixed); len(again) != 0 {
		t.Fatalf("findings after the fix: %+v", again)
	}
}

func TestSelfRepositoryPathInActionManifestIsNoFinding(t *testing.T) {
	t.Parallel()
	findings := workspaceRelativeUsesFindingsInActionManifest(t, define.RuleInputs{}, `name: n
description: d
runs:
  using: composite
  steps:
    - uses: $/inner
    - uses: actions/checkout@v6
    - uses: ./${{ inputs.directory }}
    - run: ./inner/run.sh
      shell: bash
`)
	if len(findings) != 0 {
		t.Fatalf("findings: %+v", findings)
	}
}

func TestCheckoutInActionManifestLeavesWorkspacePathAWarning(t *testing.T) {
	t.Parallel()
	findings := workspaceRelativeUsesFindingsInActionManifest(t, define.RuleInputs{}, `name: n
description: d
runs:
  using: composite
  steps:
    - uses: actions/checkout@v6
    - uses: ./inner
`)
	if len(findings) != 1 || findings[0].Code != "workspace-path-without-a-known-checkout" || findings[0].Message != workspacePathInActionManifestMessage {
		t.Fatalf("findings: %+v", findings)
	}
}

func TestWorkspacePathInWorkflowWithoutCheckoutIsInformationWithASuggestedFix(t *testing.T) {
	t.Parallel()
	source := selfHostedJobWithSteps(`      - uses: ./local
      - uses: "./local"
      - uses: $/local
`)
	rulefixture.Require(t, correctness.WorkspaceRelativeUsesRule, source,
		"6:15: info: "+workspacePathWithoutAKnownCheckoutMessage,
		"7:15: info: "+workspacePathWithoutAKnownCheckoutMessage,
	)
	findings := workspaceRelativeUsesFindingsInWorkflow(t, define.RuleInputs{}, source)
	if len(findings) != 2 {
		t.Fatalf("findings: %+v", findings)
	}
	for _, finding := range findings {
		if finding.Code != "workspace-path-without-a-known-checkout" || finding.Severity != severity.Info || !finding.Step.Present() ||
			finding.Help != `write "$/local" to run the action from this repository at the revision of the run` || finding.Fixes[0].Description != `Write "$/local"` {
			t.Fatalf("finding: %+v", finding.Finding)
		}
	}
	fixed := sourceWithEveryFixApplied(t, source, findings)
	if want := selfHostedJobWithSteps("      - uses: $/local\n      - uses: \"$/local\"\n      - uses: $/local\n"); fixed != want {
		t.Fatalf("fixed workflow:\n%s\nwant:\n%s", fixed, want)
	}
	rulefixture.Require(t, correctness.WorkspaceRelativeUsesRule, fixed)
}

func TestWorkspacePathAfterCheckoutOfThisRepository(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, checkout string
		known          bool
	}{
		{"plain checkout", "      - uses: actions/checkout@v6\n", true},
		{"checkout in other letter case", "      - uses: Actions/Checkout@v6\n", true},
		{"checkout followed by other steps", "      - uses: actions/checkout@v6\n      - run: npm ci\n      - uses: actions/setup-node@v6\n", true},
		{"checkout with if true", "      - uses: actions/checkout@v6\n        if: true\n", true},
		{"checkout with if false", "      - uses: actions/checkout@v6\n        if: false\n", false},
		{"checkout with runtime if", "      - uses: actions/checkout@v6\n        if: github.event_name == 'push'\n", false},
		{"checkout with continue-on-error false", "      - uses: actions/checkout@v6\n        continue-on-error: false\n", true},
		{"checkout with continue-on-error true", "      - uses: actions/checkout@v6\n        continue-on-error: true\n", false},
		{"checkout with continue-on-error expression", "      - uses: actions/checkout@v6\n        continue-on-error: ${{ matrix.experimental }}\n", false},
		{"checkout with repository input", "      - uses: actions/checkout@v6\n        with:\n          repository: other/repository\n", false},
		{"checkout with path input", "      - uses: actions/checkout@v6\n        with:\n          path: sources\n", false},
		{"checkout with ref input", "      - uses: actions/checkout@v6\n        with:\n          ref: main\n", false},
		{"checkout with sparse-checkout input", "      - uses: actions/checkout@v6\n        with:\n          sparse-checkout: docs\n", false},
		{"checkout with github-server-url input", "      - uses: actions/checkout@v6\n        with:\n          github-server-url: https://github.example.com\n", false},
		{"checkout with expression in repository input", "      - uses: actions/checkout@v6\n        with:\n          repository: ${{ inputs.repository }}\n", false},
		{"checkout with empty path input", "      - uses: actions/checkout@v6\n        with:\n          path: ''\n", true},
		{"checkout with clean false", "      - uses: actions/checkout@v6\n        with:\n          clean: false\n", false},
		{"checkout with clean true", "      - uses: actions/checkout@v6\n        with:\n          clean: true\n", true},
		{"checkout with unrelated input", "      - uses: actions/checkout@v6\n        with:\n          fetch-depth: 0\n", true},
		{"checkout with inputs from an expression", "      - uses: actions/checkout@v6\n        with: ${{ fromJSON(vars.CHECKOUT_INPUTS) }}\n", false},
		{"checkout without a ref", "      - uses: actions/checkout\n", false},
		{"checkout from a subdirectory", "      - uses: actions/checkout/subdirectory@v6\n", false},
		{"another action", "      - uses: actions/setup-node@v6\n", false},
		{"run step that clones", "      - run: git clone \"$GITHUB_SERVER_URL/$GITHUB_REPOSITORY\" .\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := selfHostedJobWithSteps(tc.checkout + "      - uses: ./local\n")
			var want []string
			if !tc.known {
				want = []string{fmt.Sprintf("%d:15: info: %s", strings.Count(source, "\n"), workspacePathWithoutAKnownCheckoutMessage)}
			}
			rulefixture.Require(t, correctness.WorkspaceRelativeUsesRule, source, want...)
		})
	}
}

func TestWorkspacePathAfterBackgroundCheckoutCountsOnlyAfterAWaitForIt(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, between string
		known         bool
	}{
		{"without a wait", "", false},
		{"with wait-all", "      - wait-all:\n", true},
		{"with a wait for the checkout", "      - wait: checkout\n", true},
		{"with a wait for the checkout in other letter case", "      - wait: CHECKOUT\n", false},
		{"with a wait for the checkout among others", "      - id: server\n        run: ./serve\n        background: true\n      - wait: [server, checkout]\n", true},
		{"with a wait for another step", "      - id: server\n        run: ./serve\n        background: true\n      - wait: server\n", false},
		{"with a wait for an expression", "      - wait: ${{ matrix.waited }}\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := selfHostedJobWithSteps("      - id: checkout\n        uses: actions/checkout@v6\n        background: true\n" + tc.between + "      - uses: ./local\n")
			var want []string
			if !tc.known {
				want = []string{fmt.Sprintf("%d:15: info: %s", strings.Count(source, "\n"), workspacePathWithoutAKnownCheckoutMessage)}
			}
			rulefixture.Require(t, correctness.WorkspaceRelativeUsesRule, source, want...)
		})
	}
}

func TestLastCheckoutIntoADirectoryHoldingThePathDecidesWhatTheWorkspaceHolds(t *testing.T) {
	t.Parallel()
	const (
		thisRepository         = "      - uses: actions/checkout@v6\n"
		thisRepositoryInSrc    = "      - uses: actions/checkout@v6\n        with: {path: src}\n"
		otherRepository        = "      - uses: actions/checkout@v6\n        with: {repository: acme/other}\n"
		otherRepositoryInSrc   = "      - uses: actions/checkout@v6\n        with: {repository: acme/other, path: src}\n"
		otherRepositoryInTools = "      - uses: actions/checkout@v6\n        with: {repository: acme/tools, path: vendor-tools}\n"
		checkOutFirst          = "check out this repository in an earlier step"
	)
	for _, tc := range []struct {
		name, checkouts, uses string
		wantHelp              string
	}{
		{"this repository after another one", otherRepository + thisRepository, "./local", ""},
		{"another repository after this one", thisRepository + otherRepository, "./local", checkOutFirst},
		{"another repository between two of this one", thisRepository + otherRepository + thisRepository, "./local", ""},
		{"another repository in another directory after this one", thisRepository + otherRepositoryInTools, "./local", ""},
		{"another repository in the directory of the path after this one", thisRepository + otherRepositoryInSrc, "./src/local", checkOutFirst},
		{"another repository in another directory after this one in src", thisRepositoryInSrc + otherRepositoryInTools, "./src/local", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := selfHostedJobWithSteps(tc.checkouts + "      - uses: " + tc.uses + "\n")
			findings := workspaceRelativeUsesFindingsInWorkflow(t, define.RuleInputs{}, source)
			var got, want []string
			for _, finding := range findings {
				got = append(got, finding.Help)
			}
			if tc.wantHelp != "" {
				want = []string{tc.wantHelp}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("help of the findings: got %q, want %q", got, want)
			}
		})
	}
}

func TestWorkspacePathAfterBackgroundCheckoutWithoutAnIDNeedsWaitAll(t *testing.T) {
	t.Parallel()
	rulefixture.Require(t, correctness.WorkspaceRelativeUsesRule, selfHostedJobWithSteps(`      - uses: actions/checkout@v6
        background: true
      - id: server
        run: ./serve
        background: true
      - wait: server
      - uses: ./local
      - wait-all:
      - uses: ./local
`),
		"12:15: info: "+workspacePathWithoutAKnownCheckoutMessage,
	)
}

func TestWorkspacePathOnAGitHubHostedRunnerIsAnErrorBeforeAnyStepThatFillsTheWorkspaceAndInformationAfterIt(t *testing.T) {
	t.Parallel()
	const beforeCheckout, withoutAKnownCheckout = ": error: " + localActionBeforeCheckoutMessage, ": info: " + workspacePathWithoutAKnownCheckoutMessage
	for _, tc := range []struct {
		name, job, want string
	}{
		{"first step", "    runs-on: ubuntu-latest\n    steps:\n      - uses: ./local\n", "6:15" + beforeCheckout},
		{"after a skipped step", "    runs-on: ubuntu-latest\n    steps:\n      - run: make\n        if: false\n      - uses: ./local\n", "8:15" + beforeCheckout},
		{"after a wait and a cancel", "    runs-on: ubuntu-latest\n    steps:\n      - wait-all:\n      - cancel: server\n      - uses: ./local\n", "8:15" + beforeCheckout},
		{"after a run step", "    runs-on: ubuntu-latest\n    steps:\n      - run: make\n      - uses: ./local\n", "7:15" + withoutAKnownCheckout},
		{"after another action", "    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/setup-node@v6\n      - uses: ./local\n", "7:15" + withoutAKnownCheckout},
		{"after a skipped step and a run step", "    runs-on: ubuntu-latest\n    steps:\n      - run: make\n        if: false\n      - run: make\n      - uses: ./local\n", "9:15" + withoutAKnownCheckout},
		{"self-hosted runner", "    runs-on: self-hosted\n    steps:\n      - uses: ./local\n", "6:15" + withoutAKnownCheckout},
		{"runner from an expression", "    runs-on: ${{ matrix.runner }}\n    steps:\n      - uses: ./local\n", "6:15" + withoutAKnownCheckout},
		{"job container", "    runs-on: ubuntu-latest\n    container: node:24\n    steps:\n      - uses: ./local\n", "7:15" + withoutAKnownCheckout},
		{"job services", "    runs-on: ubuntu-latest\n    services:\n      database:\n        image: postgres:18\n    steps:\n      - uses: ./local\n", "9:15" + withoutAKnownCheckout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rulefixture.Require(t, correctness.WorkspaceRelativeUsesRule, "on: push\njobs:\n  test:\n"+tc.job, tc.want)
		})
	}
}

func TestLocalActionBeforeCheckoutIsAnErrorOfMissingLocalActionWithASuggestedFix(t *testing.T) {
	t.Parallel()
	source := gitHubHostedJobWithSteps("      - uses: ./local\n")
	findings := workspaceRelativeUsesFindingsInWorkflow(t, define.RuleInputs{}, source)
	if len(findings) != 1 {
		t.Fatalf("findings: %+v", findings)
	}
	finding := findings[0]
	if finding.Rule != "missing-local-action" || finding.Code != "local-action-before-checkout" || finding.Severity != severity.Error ||
		finding.Message != localActionBeforeCheckoutMessage ||
		finding.Help != `check out the repository first, or write "$/local" to run the action from this repository` ||
		finding.Start.Line != 6 || finding.Start.Column != 15 || !finding.Step.Present() {
		t.Fatalf("finding: %+v", finding.Finding)
	}
	fixed := sourceWithEveryFixApplied(t, source, findings)
	if finding.Fixes[0].Description != `Write "$/local"` || fixed != gitHubHostedJobWithSteps("      - uses: $/local\n") {
		t.Fatalf("fix %q gives:\n%s", finding.Fixes[0].Description, fixed)
	}
	if again := workspaceRelativeUsesFindingsInWorkflow(t, define.RuleInputs{}, fixed); len(again) != 0 {
		t.Fatalf("findings after the fix: %+v", again)
	}
}

func TestLocalActionBeforeCheckoutIsReportedOnlyForAnEmptyWorkspaceOfAGitHubHostedRunner(t *testing.T) {
	t.Parallel()
	const withoutAKnownCheckout = " info /workspace-path-without-a-known-checkout"
	mappedToASourceDirectory := define.RuleInputs{Config: &configuration.Config{LocalActions: configuration.LocalActionSources{"./local": "./actions/source"}}}
	for _, tc := range []struct {
		name, source string
		inputs       define.RuleInputs
		want         []string
	}{
		{"first step", gitHubHostedJobWithSteps("      - uses: ./local\n"), define.RuleInputs{}, []string{"6:15 error missing-local-action/local-action-before-checkout"}},
		{"after a checkout", gitHubHostedJobWithSteps("      - uses: actions/checkout@v6\n      - uses: ./local\n"), define.RuleInputs{}, nil},
		{"job with if false", "on: push\njobs:\n  test:\n    if: false\n    runs-on: ubuntu-latest\n    steps:\n      - uses: ./local\n", define.RuleInputs{}, []string{"7:15" + withoutAKnownCheckout}},
		{"job with if false in an expression", "on: push\njobs:\n  test:\n    if: ${{ false }}\n    runs-on: ubuntu-latest\n    steps:\n      - uses: ./local\n", define.RuleInputs{}, []string{"7:15" + withoutAKnownCheckout}},
		{"job with if true", "on: push\njobs:\n  test:\n    if: true\n    runs-on: ubuntu-latest\n    steps:\n      - uses: ./local\n", define.RuleInputs{}, []string{"7:15 error missing-local-action/local-action-before-checkout"}},
		{"step with if false", gitHubHostedJobWithSteps("      - uses: ./local\n        if: false\n"), define.RuleInputs{}, []string{"6:15" + withoutAKnownCheckout}},
		{"after a step with if false", gitHubHostedJobWithSteps("      - uses: ./local\n        if: false\n      - uses: ./local\n"), define.RuleInputs{}, []string{"8:15 error missing-local-action/local-action-before-checkout", "6:15" + withoutAKnownCheckout}},
		{"after a run step", gitHubHostedJobWithSteps("      - run: make\n      - uses: ./local\n"), define.RuleInputs{}, []string{"7:15" + withoutAKnownCheckout}},
		{"job container", "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    container: node:24\n    steps:\n      - uses: ./local\n", define.RuleInputs{}, []string{"7:15" + withoutAKnownCheckout}},
		{"reusable workflow", "on: workflow_call\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: ./local\n", define.RuleInputs{}, []string{"6:15 error missing-local-action/local-action-before-checkout"}},
		{"self-hosted runner", selfHostedJobWithSteps("      - uses: ./local\n"), define.RuleInputs{}, []string{"6:15" + withoutAKnownCheckout}},
		{"runner from an expression", "on: push\njobs:\n  test:\n    runs-on: ${{ matrix.runner }}\n    steps:\n      - uses: ./local\n", define.RuleInputs{}, []string{"6:15" + withoutAKnownCheckout}},
		{"path in this repository", gitHubHostedJobWithSteps("      - uses: $/local\n"), define.RuleInputs{}, nil},
		{"path that local-actions maps to a source directory", gitHubHostedJobWithSteps("      - uses: ./local\n"), mappedToASourceDirectory, nil},
		{"second use of the path", gitHubHostedJobWithSteps("      - uses: ./local\n      - uses: ./local\n"), define.RuleInputs{}, []string{"6:15 error missing-local-action/local-action-before-checkout", "7:15 error missing-local-action/local-action-before-checkout"}},
		{"after a path in this repository", gitHubHostedJobWithSteps("      - uses: ./local\n      - uses: $/local\n      - uses: ./local\n"), define.RuleInputs{}, []string{"6:15 error missing-local-action/local-action-before-checkout", "8:15" + withoutAKnownCheckout}},
		{"after a path that local-actions maps to a source directory", gitHubHostedJobWithSteps("      - uses: ./local\n      - uses: ./other\n"), mappedToASourceDirectory, []string{"7:15 error missing-local-action/local-action-before-checkout"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := positionsSeveritiesRulesAndCodes(workspaceRelativeUsesFindingsInWorkflow(t, tc.inputs, tc.source))
			if !slices.Equal(got, tc.want) {
				t.Fatalf("findings differ\n got: %q\nwant: %q", got, tc.want)
			}
		})
	}
}

func TestLocalActionBeforeCheckoutInAWorkflowCalledByOtherWorkflowsIsAnError(t *testing.T) {
	t.Parallel()
	rulefixture.Require(t, correctness.WorkspaceRelativeUsesRule, `on:
  push:
  workflow_call:
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: ./local
`,
		"8:15: error: "+localActionBeforeCheckoutMessage,
	)
}

func TestWorkspacePathAroundAParallelGroup(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, steps string
		want        []string
	}{
		{"inside a group on a GitHub-hosted runner", "      - parallel:\n          - uses: ./local\n          - run: make\n", []string{"7:19"}},
		{"after a group without a checkout", "      - parallel:\n          - run: make\n          - run: make test\n      - uses: ./local\n", []string{"9:15"}},
		{"after a group with a checkout", "      - parallel:\n          - uses: actions/checkout@v6\n          - run: make\n      - uses: ./local\n", nil},
		{"inside a group after a checkout", "      - uses: actions/checkout@v6\n      - parallel:\n          - uses: ./local\n          - run: make\n", nil},
		{"inside a group beside a checkout", "      - parallel:\n          - uses: actions/checkout@v6\n          - uses: ./local\n", []string{"8:19"}},
		{"after a group with this repository and another one at the root", "      - parallel:\n          - uses: actions/checkout@v6\n            with: {repository: acme/other}\n          - uses: actions/checkout@v6\n      - uses: ./local\n", []string{"10:15"}},
		{"after a group with another repository and this one at the root", "      - parallel:\n          - uses: actions/checkout@v6\n          - uses: actions/checkout@v6\n            with: {repository: acme/other}\n      - uses: ./local\n", []string{"10:15"}},
		{"after a group with two checkouts of this repository at the root", "      - parallel:\n          - uses: actions/checkout@v6\n          - uses: actions/checkout@v6\n      - uses: ./local\n", []string{"9:15"}},
		{"after a group with another repository in another directory", "      - parallel:\n          - uses: actions/checkout@v6\n            with: {repository: acme/tools, path: vendor-tools}\n          - uses: actions/checkout@v6\n      - uses: ./local\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			want := make([]string, len(tc.want))
			for i, position := range tc.want {
				want[i] = position + ": info: " + workspacePathWithoutAKnownCheckoutMessage
			}
			rulefixture.Require(t, correctness.WorkspaceRelativeUsesRule, "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n"+tc.steps, want...)
		})
	}
}

func TestWorkspacePathThatIsNoPlainLiteral(t *testing.T) {
	t.Parallel()
	source := selfHostedJobWithSteps(`      - uses: ./${{ matrix.directory }}
      - uses: .\local
      - uses: "\x2e/local"
`)
	findings := workspaceRelativeUsesFindingsInWorkflow(t, define.RuleInputs{}, source)
	if len(findings) != 2 {
		t.Fatalf("findings: %+v", findings)
	}
	backslash, escaped := findings[0], findings[1]
	if backslash.Start.Line != 7 || backslash.Message != `".\local" reads the runner workspace, and no earlier step is known to check out this repository there` ||
		backslash.Help != `write "$/local" to run the action from this repository at the revision of the run` || len(backslash.Fixes) != 0 {
		t.Fatalf("backslash finding: %+v", backslash.Finding)
	}
	if escaped.Start.Line != 8 || escaped.Message != workspacePathWithoutAKnownCheckoutMessage || len(escaped.Fixes) != 0 {
		t.Fatalf("escaped finding: %+v", escaped.Finding)
	}
}

func TestWorkspacePathThatLocalActionsMapsToASourceDirectoryIsNoFinding(t *testing.T) {
	t.Parallel()
	inputs := define.RuleInputs{Config: &configuration.Config{LocalActions: configuration.LocalActionSources{"./generated": "./actions/source"}}}
	workflowFindings := workspaceRelativeUsesFindingsInWorkflow(t, inputs, selfHostedJobWithSteps(`      - uses: ./generated
      - uses: ./generated/
      - uses: ./unmapped
`))
	if len(workflowFindings) != 1 || workflowFindings[0].Start.Line != 8 || workflowFindings[0].Code != "workspace-path-without-a-known-checkout" {
		t.Fatalf("workflow findings: %+v", workflowFindings)
	}
	manifestFindings := workspaceRelativeUsesFindingsInActionManifest(t, inputs, `name: n
description: d
runs:
  using: composite
  steps:
    - uses: ./generated
    - uses: ./unmapped
`)
	if len(manifestFindings) != 1 || manifestFindings[0].Start.Line != 7 || manifestFindings[0].Code != "workspace-path-without-a-known-checkout" {
		t.Fatalf("manifest findings: %+v", manifestFindings)
	}
}

func TestReusableWorkflowCallJobIsNoFinding(t *testing.T) {
	t.Parallel()
	rulefixture.Require(t, correctness.WorkspaceRelativeUsesRule, `on: push
jobs:
  call:
    uses: ./.github/workflows/build.yml
`)
}

func TestWorkspaceRelativeUsesOffersNoFixWhenTheSourceTextIsNoPlainPath(t *testing.T) {
	t.Parallel()
	for _, uses := range []string{`${{ './local' }}`, `"\x2e/local"`} {
		t.Run(uses, func(t *testing.T) {
			t.Parallel()
			findings := workspaceRelativeUsesFindingsInWorkflow(t, define.RuleInputs{}, selfHostedJobWithSteps("      - uses: "+uses+"\n"))
			if len(findings) != 1 || len(findings[0].Fixes) != 0 {
				t.Fatalf("want one finding without a fix: %+v", findings)
			}
		})
	}
}

func TestWorkspacePathThatASelfRepositoryReferenceCannotSpellOffersNoSelfRepositoryReference(t *testing.T) {
	t.Parallel()
	const uses = "./packages/@acme/build"
	for _, tc := range []struct {
		name, source string
		manifest     bool
		wantHelp     string
	}{
		{"self-hosted runner", selfHostedJobWithSteps("      - uses: " + uses + "\n"), false, "check out this repository in an earlier step"},
		{"GitHub-hosted runner before a checkout", gitHubHostedJobWithSteps("      - uses: " + uses + "\n"), false, "check out the repository first"},
		{"action manifest", "name: n\ndescription: d\nruns:\n  using: composite\n  steps:\n    - uses: " + uses + "\n", true, "check out the repository of this action in the calling job"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var findings []reporting.StepFinding
			if tc.manifest {
				findings = workspaceRelativeUsesFindingsInActionManifest(t, define.RuleInputs{}, tc.source)
			} else {
				findings = workspaceRelativeUsesFindingsInWorkflow(t, define.RuleInputs{}, tc.source)
			}
			if len(findings) != 1 {
				t.Fatalf("findings: %+v", findings)
			}
			if findings[0].Help != tc.wantHelp || len(findings[0].Fixes) != 0 {
				t.Fatalf("help %q with %d fixes, want %q without a fix", findings[0].Help, len(findings[0].Fixes), tc.wantHelp)
			}
		})
	}
}

// The runner joins the action path to github.workspace before looking for the manifest.
// https://github.com/actions/runner/blob/f9900d85bf95e738c59bb801af4757eac7c1cc26/src/Runner.Worker/ActionManager.cs#L695-L729
func TestWorkspacePathAfterACheckoutIntoADirectory(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, checkout, uses string
		reported             bool
	}{
		{"checkout of this repository", "      - uses: actions/checkout@v6\n        with: {path: src}\n", "./src/local", false},
		{"path with a dot component", "      - uses: actions/checkout@v6\n        with: {path: src}\n", "././src/local", false},
		{"path with repeated separators", "      - uses: actions/checkout@v6\n        with: {path: src/local}\n", "./src//local/action", false},
		{"path with a parent component outside the checkout", "      - uses: actions/checkout@v6\n        with: {path: src}\n", "./src/../local", true},
		{"path that leaves the workspace", "      - uses: actions/checkout@v6\n", "./src/../../local", true},
		{"checkout into a nested directory", "      - uses: actions/checkout@v6\n        with: {path: build/src}\n", "./build/src/local", false},
		{"later checkout into another directory", "      - uses: actions/checkout@v6\n        with: {path: first}\n      - uses: actions/checkout@v6\n        with: {path: src}\n", "./src/local", false},
		{"path outside the checkout directory", "      - uses: actions/checkout@v6\n        with: {path: src}\n", "./other/local", true},
		{"checkout of another repository", "      - uses: actions/checkout@v6\n        with: {path: src, repository: other/repository}\n", "./src/local", true},
		{"checkout of another ref", "      - uses: actions/checkout@v6\n        with: {path: src, ref: main}\n", "./src/local", true},
		{"checkout into a directory from an expression", "      - uses: actions/checkout@v6\n        with: {path: '${{ inputs.directory }}'}\n", "./src/local", true},
		{"checkout with a runtime condition", "      - uses: actions/checkout@v6\n        if: github.event_name == 'push'\n        with: {path: src}\n", "./src/local", true},
		{"checkout outside the workspace", "      - uses: actions/checkout@v6\n        with: {path: ../src}\n", "./src/local", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			findings := workspaceRelativeUsesFindingsInWorkflow(t, define.RuleInputs{}, selfHostedJobWithSteps(tc.checkout+"      - uses: "+tc.uses+"\n"))
			if reported := len(findings) != 0; reported != tc.reported {
				t.Fatalf("findings: %+v, want reported %t", findings, tc.reported)
			}
			for _, finding := range findings {
				if len(finding.Fixes) != 0 {
					t.Fatalf("want no fix, got %+v", finding.Fixes)
				}
			}
		})
	}
}

func TestUnwaitedBackgroundCheckoutBeforeTheLastOneLeavesThePathUndetermined(t *testing.T) {
	t.Parallel()
	const backgroundCheckoutOfAnotherRepository = "      - id: other\n        uses: actions/checkout@v6\n        with: {repository: acme/other}\n        background: true\n"
	const backgroundCheckoutIntoTools = "      - id: other\n        uses: actions/checkout@v6\n        with: {repository: acme/other, path: tools}\n        background: true\n"
	for _, tc := range []struct {
		name, steps string
		want        []string
	}{
		{"without a wait", backgroundCheckoutOfAnotherRepository + "      - uses: actions/checkout@v6\n      - uses: ./local\n", []string{"11:15 info /workspace-path-without-a-known-checkout"}},
		{"with a wait after the last checkout", backgroundCheckoutOfAnotherRepository + "      - uses: actions/checkout@v6\n      - wait: other\n      - uses: ./local\n", []string{"12:15 info /workspace-path-without-a-known-checkout"}},
		{"with a wait before the last checkout", backgroundCheckoutOfAnotherRepository + "      - wait: other\n      - uses: actions/checkout@v6\n      - uses: ./local\n", nil},
		{"into another directory", backgroundCheckoutIntoTools + "      - uses: actions/checkout@v6\n      - uses: ./local\n", nil},
		{"into the directory of a path with a dot component", backgroundCheckoutIntoTools + "      - uses: actions/checkout@v6\n      - uses: ././tools/local\n", []string{"11:15 info /workspace-path-without-a-known-checkout"}},
		{"outside a path with a parent component", backgroundCheckoutIntoTools + "      - uses: actions/checkout@v6\n      - uses: ./tools/../local\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			findings := workspaceRelativeUsesFindingsInWorkflow(t, define.RuleInputs{}, selfHostedJobWithSteps(tc.steps))
			if got := positionsSeveritiesRulesAndCodes(findings); !slices.Equal(got, tc.want) {
				t.Fatalf("findings: got %q, want %q", got, tc.want)
			}
		})
	}
}
