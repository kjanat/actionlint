package parser

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/severity"
)

func workflowSyntaxFindings(t *testing.T, source string) []string {
	t.Helper()
	_, findings := ParseWorkflow([]byte(source))
	formatted := make([]string, 0, len(findings))
	for _, finding := range findings {
		formatted = append(formatted, fmt.Sprintf("%d:%d: %s", finding.Position.Line, finding.Position.Column, finding.Message))
	}
	return formatted
}

func requireWorkflowSyntaxFindings(t *testing.T, source string, want ...string) {
	t.Helper()
	got := workflowSyntaxFindings(t, source)
	if !slices.Equal(got, want) {
		t.Fatalf("findings differ\n got: %q\nwant: %q", got, want)
	}
}

func TestMappingKeyRepeatedInAnotherCaseIsADuplicateAndItsValueIsSkipped(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on: push
defaults:
  run:
    shell: bash
  RUN:
    SHELL: bash
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
`,
		`5:3: key "RUN" is duplicated in "defaults" section. previously defined at line:3,col:3. note that this key is case insensitive`,
	)
}

const jobThatEchoes = `jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
`

func TestImageVersionAcceptsEmptyNamesAndVersions(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on:
  image_version:
    names: []
    versions: []
`+jobThatEchoes)
}

func TestMatrixAcceptsEmptyIncludeAndExcludeNextToAVector(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on: push
jobs:
  test:
    strategy:
      matrix:
        os: [ubuntu-latest]
        include: []
        exclude: []
    runs-on: ${{ matrix.os }}
    steps:
      - run: echo
`)
}

func TestEmptyNeedsFilterTypesAndOptionsSequencesLoad(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on:
  push:
    types: []
    branches: []
  pull_request:
    types: []
  repository_dispatch:
    types: []
  workflow_dispatch:
    inputs:
      target:
        type: choice
        options: []
jobs:
  test:
    needs: []
    runs-on: ubuntu-latest
    steps:
      - run: echo
`)
}

func TestEmptyWorkflowsFilterLoads(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on:
  push:
    workflows: []
`+jobThatEchoes)
}

func TestRunsOnMappingWithEmptyLabelsLoads(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on: push
jobs:
  test:
    runs-on:
      labels: []
    steps:
      - run: echo
`)
}

func TestJobContainerAcceptsNullAndEmptyString(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on: push
jobs:
  null-container:
    runs-on: ubuntu-latest
    container:
    steps:
      - run: echo
  empty-container:
    runs-on: ubuntu-latest
    container: ''
    steps:
      - run: echo
`)
}

func TestServiceRejectsAnEmptyString(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    services:
      database: ''
    steps:
      - run: echo
`,
		`6:17: string should not be empty`,
	)
}

func TestTimeoutMinutesAcceptsZeroAndNegativeValues(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    timeout-minutes: 0
    steps:
      - run: echo
        timeout-minutes: 0
      - run: echo
        timeout-minutes: -3.5
`)
}

func TestWorkflowCallOutputAcceptsANullValue(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on:
  workflow_call:
    outputs:
      result:
        value:
`+jobThatEchoes)
}

func TestEmptyStrategyMappingLoads(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on: push
jobs:
  test:
    strategy: {}
    runs-on: ubuntu-latest
    steps:
      - run: echo
`)
}

func TestNullStrategyIsRejected(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on: push
jobs:
  test:
    strategy:
    runs-on: ubuntu-latest
    steps:
      - run: echo
`,
		`4:14: "strategy" section should not be empty. please remove this section if it's unnecessary`,
	)
}

func TestEmptyRunNameLoads(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `run-name: ''
on: push
`+jobThatEchoes)
}

func TestFlowMappingKeyWithColonAndNoValueLoads(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on: push
env: {A:}
`+jobThatEchoes)
}

func TestTimeoutMinutesAcceptsInfinity(t *testing.T) {
	t.Parallel()
	for _, infinity := range []string{".inf", ".Inf", ".INF", "+.inf", "-.inf"} {
		requireWorkflowSyntaxFindings(t, `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    timeout-minutes: `+infinity+`
    steps:
      - run: echo
`)
	}
}

// https://github.com/kjanat/actionlint-rs/actions/runs/50149772855
// https://github.com/kjanat/actionlint-rs/actions/runs/50149770702
// https://github.com/kjanat/actionlint-rs/actions/runs/50149770805
func TestTimeoutMinutesAcceptsANumberBeyondTheFloatRange(t *testing.T) {
	t.Parallel()
	beyondTheFloatRange := strings.Repeat("9", 400)
	for _, number := range []string{"+" + beyondTheFloatRange, "-" + beyondTheFloatRange, beyondTheFloatRange, beyondTheFloatRange + ".12"} {
		requireWorkflowSyntaxFindings(t, `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    timeout-minutes: `+number+`
    steps:
      - run: echo
        timeout-minutes: `+number+`
`)
	}
}

func TestMaxParallelRejectsInfinity(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    strategy:
      max-parallel: .inf
    steps:
      - run: echo
`,
		`6:21: invalid integer value: ".inf"`,
	)
}

func TestScheduleWithoutEntriesLoadsInStringAndSequenceForm(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, "on: schedule\n"+jobThatEchoes)
	requireWorkflowSyntaxFindings(t, "on: [schedule]\n"+jobThatEchoes)
	requireWorkflowSyntaxFindings(t, "on: [push, schedule]\n"+jobThatEchoes)
}

func TestEventNameMatchesWithoutCase(t *testing.T) {
	t.Parallel()
	for _, on := range []string{
		"on: PUSH\n",
		"on: [push, PULL_REQUEST]\n",
		"on:\n  push:\n    branches: [main]\n  PULL_REQUEST: {}\n",
		"on:\n  push:\n  SCHEDULE:\n",
	} {
		workflow, findings := ParseWorkflow([]byte(on + jobThatEchoes))
		if len(findings) != 0 {
			t.Fatalf("%q: %v", on, findings)
		}
		for _, event := range workflow.On {
			if name := event.EventName(); name != "push" && name != "pull_request" && name != "schedule" {
				t.Fatalf("%q: event name %q", on, name)
			}
		}
	}
}

func TestScheduleKeyInUpperCaseRejectsASequence(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on:
  push:
  SCHEDULE:
    - cron: '0 0 * * *'
`+jobThatEchoes,
		`4:5: "SCHEDULE" section is sequence node but mapping node is expected`,
	)
}

func TestEventKeyRepeatedInAnotherCaseIsADuplicate(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on:
  push:
  PUSH:
`+jobThatEchoes,
		`3:3: key "PUSH" is duplicated in "on" section. previously defined at line:2,col:3. note that this key is case insensitive`,
	)
}

func TestCredentialsWithOnlyAUsernameLoad(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    container:
      image: ubuntu:latest
      credentials:
        username: octocat
    steps:
      - run: echo
`)
}

func TestPlainNullMappingKeyIsAnEmptyKey(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on: push
jobs:
  test:
    strategy:
      matrix:
        os: [ubuntu-latest]
        include:
          - null: 1
          - 'null': 1
    runs-on: ${{ matrix.os }}
    steps:
      - run: echo
`,
		`8:13: key "null" is a YAML null, which GitHub reads as an empty key. quote it to use it as text`,
	)
}

func TestEmptyStepIsReportedOnce(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - null
      - {}
      - name: no kind
`,
		`6:9: element of "steps" section should not be empty. please remove this section if it's unnecessary`,
		`7:9: element of "steps" section should not be empty. please remove this section if it's unnecessary`,
		`8:9: step must run script with "run" section or run action with "uses" section`,
	)
}

func TestEmptyDefaultsMappingLoads(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, "on: push\ndefaults: {}\n"+jobThatEchoes)
}

func TestNullDefaultsIsReportedOnceAtTheValue(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, "on: push\ndefaults:\n"+jobThatEchoes,
		`2:10: "defaults" section should not be empty. please remove this section if it's unnecessary`,
	)
}

func TestReadingStopsAtTheFirstRecursiveAlias(t *testing.T) {
	t.Parallel()
	for name, source := range map[string]string{
		"an alias inside its own anchor": `on: push
jobs:
  test:
    runs-on: &unused ubuntu-latest
    env: &recursive
      SELF: *recursive
      AGAIN: *recursive
    steps:
      - name: no kind
`,
		"an alias inside a second anchor inside its own anchor": `on: push
jobs:
  test:
    runs-on: &unused ubuntu-latest
    env: &recursive
      INNER: &inner
        SELF: *recursive
      AGAIN: *inner
    steps:
      - name: no kind
`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			workflow, findings := ParseWorkflow([]byte(source))
			if workflow != nil {
				t.Fatalf("workflow: %+v", workflow)
			}
			if len(findings) != 1 {
				t.Fatalf("findings: %v", findings)
			}
			first := findings[0]
			line := strings.Split(source, "\n")[first.Position.Line-1]
			if !strings.HasPrefix(line[first.Position.Column-1:], "*recursive") || !strings.Contains(line, "SELF") || first.Kind != "syntax-check" ||
				first.Message != `recursive alias "recursive" is found. anchor was declared at line:5, column:10` {
				t.Fatalf("finding: %+v", first)
			}
		})
	}
}

func TestReadingStopsAtAnAliasBeforeTheDeclarationOfItsAnchor(t *testing.T) {
	t.Parallel()
	workflow, findings := ParseWorkflow([]byte(`on: push
env:
  EARLY: *later
  LATE: &later value
  OTHER: *missing
jobs:
  test:
    runs-on: &unused ubuntu-latest
    steps:
      - name: no kind
`))
	if workflow != nil {
		t.Fatalf("workflow: %+v", workflow)
	}
	if len(findings) != 1 {
		t.Fatalf("findings: %v", findings)
	}
	first := findings[0]
	if first.Position.Line != 3 || first.Position.Column != 10 || first.Kind != "syntax-check" ||
		first.Message != `could not parse as YAML: unknown anchor 'later' referenced` {
		t.Fatalf("finding: %+v", first)
	}
}

func TestWorkflowCallRejectsNullSecrets(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on:
  push:
  workflow_call:
    secrets:
`+jobThatEchoes,
		`4:13: "secrets" section should not be empty. please remove this section if it's unnecessary`,
	)
}

func TestWorkflowDispatchAcceptsNullInputs(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on:
  workflow_dispatch:
    inputs:
`+jobThatEchoes)
}

func TestBackgroundRejectsAnExpression(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
        background: ${{ github.event_name == 'push' }}
      - run: echo
        background: true
`,
		`7:21: "background" takes true or false and no ${{...}} expression`,
	)
}

func TestStepWithoutAKindReportsEveryUnknownKey(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - name: no kind
        foo: 1
        bar: 2
`,
		`7:9: unexpected key "foo" for "step" section. expected one of "background", "cancel", "continue-on-error", "env", "id", "if", "name", "parallel", "run", "shell", "timeout-minutes", "uses", "wait", "wait-all", "with", "working-directory"`,
		`8:9: unexpected key "bar" for "step" section. expected one of "background", "cancel", "continue-on-error", "env", "id", "if", "name", "parallel", "run", "shell", "timeout-minutes", "uses", "wait", "wait-all", "with", "working-directory"`,
		`6:9: step must run script with "run" section or run action with "uses" section`,
	)
}

func TestMissingRequiredKeyIsReportedAtTheFirstKeyOfItsMapping(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on:
  workflow_call:
    inputs:
      untyped:
        description: no type
      empty:
    outputs:
      valueless:
        description: no value
concurrency:
  cancel-in-progress: true
jobs:
  test:
    environment:
      url: https://example.com
    container:
      env:
        A: b
    services:
      database:
        env:
          A: b
    snapshot:
      version: '1.*'
    steps:
      - run: echo
`,
		`5:9: "type" is missing at "untyped" input of workflow_call event`,
		`6:13: "type" is missing at "empty" input of workflow_call event`,
		`9:9: "value" is missing at "valueless" output of workflow_call event`,
		`11:3: group name is missing in "concurrency" section`,
		`15:7: name is missing in "environment" section`,
		`17:7: "image" is missing in "container" section`,
		`21:9: "image" is missing in "services" section`,
		`24:7: "snapshot" section must have "image-name" configuration`,
		`14:5: "runs-on" section is missing in job "test"`,
	)
}

func TestEmptyContainerMappingIsReportedOnce(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    container: {}
    steps:
      - run: echo
`,
		`5:16: "container" section should not be empty. please remove this section if it's unnecessary`,
	)
}

func TestWorkflowWithoutOnAndJobsIsReportedAtItsFirstKey(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, "# comment\nname: nothing\n",
		`2:1: "on" section is missing in workflow`,
		`2:1: "jobs" section is missing in workflow`,
	)
}

func TestEmptyKeyFromAnInsertedExpressionIsLeftToTheExpressionRule(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on: push
env:
  ${{ insert }}: ${{ fromJSON('{"":"x"}') }}
`+jobThatEchoes)
}

func TestRedefinedAnchorIsAWarningAtTheLaterDefinition(t *testing.T) {
	t.Parallel()
	_, findings := ParseWorkflow([]byte(`on: push
jobs:
  first:
    runs-on: &runner ubuntu-latest
    steps:
      - run: echo
  second:
    runs-on: &runner macos-latest
    steps:
      - run: echo
  third:
    runs-on: *runner
    steps:
      - run: echo
`))
	if len(findings) != 2 {
		t.Fatalf("findings: %v", findings)
	}
	redefined, unused := findings[0], findings[1]
	if redefined.Position.Line != 8 || redefined.Position.Column != 14 || redefined.Severity != severity.Warning || !redefined.Complete ||
		redefined.Message != `anchor "runner" is defined again, and a later alias refers to this definition. it was defined at line:4, column:14` {
		t.Fatalf("redefined anchor finding: %+v", redefined)
	}
	if unused.Position.Line != 4 || unused.Message != `anchor "runner" is defined but not used` {
		t.Fatalf("unused anchor finding: %+v", unused)
	}
}

func TestReadingStopsAtTheFirstAliasToAnUndeclaredAnchor(t *testing.T) {
	t.Parallel()
	workflow, findings := ParseWorkflow([]byte(`on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
        env: *first
      - run: echo
        env: {É: *second, B: x}
      - name: no kind
`))
	if workflow != nil {
		t.Fatalf("workflow: %+v", workflow)
	}
	if len(findings) != 1 {
		t.Fatalf("findings: %v", findings)
	}
	first := findings[0]
	if first.Position.Line != 7 || first.Position.Column != 14 || first.Kind != "syntax-check" ||
		first.Message != `could not parse as YAML: unknown anchor 'first' referenced` {
		t.Fatalf("finding: %+v", first)
	}
}

func TestReadingStopsAtTheFirstAnchorNameWithAPlus(t *testing.T) {
	t.Parallel()
	workflow, findings := ParseWorkflow([]byte(`on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: &a+b echo
      - run: *a+b
      - run: &unused echo
      - name: no kind
`))
	if workflow != nil {
		t.Fatalf("workflow: %+v", workflow)
	}
	if len(findings) != 1 {
		t.Fatalf("findings: %v", findings)
	}
	first := findings[0]
	if first.Position.Line != 6 || first.Position.Column != 14 || first.Kind != "syntax-check" ||
		first.Message != `anchor name "a+b" contains '+' which is not allowed by GitHub Actions` {
		t.Fatalf("finding: %+v", first)
	}
}

func TestReusableWorkflowReadingStopsAtAnAnchorNameWithAPlus(t *testing.T) {
	t.Parallel()
	workflow, findings, workflowCallFindings := ParseReusableWorkflow([]byte(`on: workflow_call
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: &a+b echo
      - name: no kind
`))
	if workflow != nil || len(findings) != 1 || len(workflowCallFindings) != 0 {
		t.Fatalf("workflow: %+v, findings: %v, workflow_call findings: %v", workflow, findings, workflowCallFindings)
	}
	if findings[0].Position.Line != 6 || findings[0].Position.Column != 14 {
		t.Fatalf("finding: %+v", findings[0])
	}
}

func TestMappingUnderInsertIsRejectedInEnvAndWith(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on: push
env:
  ${{ insert }}:
    A: x
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
        with:
          ${{ insert }}:
            ref: main
      - uses: docker://alpine:3
        with:
          ${{ insert }}:
            args: echo
      - run: echo
        env:
          ${{ insert }}: ${{ fromJSON('{"A":"x"}') }}
`,
		`4:5: "${{ insert }}" in "env" section takes an expression, and GitHub rejects a mapping here`,
		`12:13: "${{ insert }}" in "with" section takes an expression, and GitHub rejects a mapping here`,
		`16:13: "${{ insert }}" in "with" section takes an expression, and GitHub rejects a mapping here`,
	)
}

func TestSequenceUnderInsertIsRejectedInEnvAndWith(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on: push
env:
  ${{ insert }}:
    - A
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
        with:
          ${{ insert }}: [ref]
      - uses: docker://alpine:3
        with:
          ${{ insert }}:
            - args
      - uses: actions/checkout@v6
        with:
          ${{ insert }}: ${{ fromJSON('{"nested":"x"}') }}
          ${{ insert }}:
            ${{ insert }}: [ref]
`,
		`4:5: "${{ insert }}" in "env" section takes an expression, and GitHub rejects a sequence here`,
		`11:26: "${{ insert }}" in "with" section takes an expression, and GitHub rejects a sequence here`,
		`15:13: "${{ insert }}" in "with" section takes an expression, and GitHub rejects a sequence here`,
		`20:13: "${{ insert }}" in "with" section takes an expression, and GitHub rejects a mapping here`,
		`20:28: "${{ insert }}" in "with" section takes an expression, and GitHub rejects a sequence here`,
	)
}

func TestMappingUnderInsertLoadsInAMatrix(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on: push
jobs:
  test:
    strategy:
      matrix:
        ${{ insert }}:
          os: [ubuntu-latest]
    runs-on: ${{ matrix.os }}
    steps:
      - run: echo
`)
}

// GitHub rejects this file with "Maximum YAML nodes exceeded" and names no position.
// The events before line 13 number 13612. The third *d of line 13 takes the count past 50000.
//
// https://github.com/kjanat/actionlint-rs/actions/runs/49695916225
func TestAliasPastTheYAMLEventLimitIsReported(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on: push
permissions: {}
jobs:
  test:
    runs-on: ubuntu-latest
    strategy:
      matrix:
        include:
          - a: &a [x, x, x, x, x, x, x, x, x, x]
            b: &b [*a, *a, *a, *a, *a, *a, *a, *a, *a, *a]
            c: &c [*b, *b, *b, *b, *b, *b, *b, *b, *b, *b]
            d: &d [*c, *c, *c, *c, *c, *c, *c, *c, *c, *c]
            e: &e [*d, *d, *d, *d, *d, *d, *d, *d, *d, *d]
            f: [*e, *e, *e, *e, *e, *e, *e, *e, *e, *e]
    steps:
      - run: echo
`,
		`13:28: could not parse as YAML: the document expands to more than 50000 YAML events here, and GitHub rejects the file`,
	)
}

func TestAliasExpansionWithinTheYAMLEventLimitLoads(t *testing.T) {
	t.Parallel()
	requireWorkflowSyntaxFindings(t, `on: push
permissions: {}
jobs:
  test:
    runs-on: ubuntu-latest
    strategy:
      matrix:
        include:
          - a: &a [x, x, x, x, x, x, x, x, x, x]
            b: &b [*a, *a, *a, *a, *a, *a, *a, *a, *a, *a]
            c: &c [*b, *b, *b, *b, *b, *b, *b, *b, *b, *b]
            d: &d [*c, *c, *c, *c, *c, *c, *c, *c, *c, *c]
            e: [*d, *d]
    steps:
      - run: echo
`)
}

func TestEachSyntaxFindingRecordsWhetherGitHubLoadsTheFile(t *testing.T) {
	t.Parallel()
	_, findings := ParseWorkflow([]byte(`on:
  push:
    bogus: [a]
  schedule:
    - cron: '0 0 * * *'
      bogus: 1
  workflow_dispatch:
    bogus: 1
    inputs:
      name:
        bogus: 1
  repository_dispatch:
    bogus: 1
  image_version:
    bogus: 1
  workflow_call:
    bogus: 1
bogus: 1
jobs:
  test:
    runs-on: &runner ubuntu-latest
    bogus: 1
    strategy:
      matrix:
        os: [a]
        ${{ insert }}: '${{ fromJSON(''{"os": ["b"]}'') }}'
    steps:
      - run: echo
        bogus: 1
---
bogus: 1
`))
	verdicts := map[LoadVerdict]string{GitHubRejectsTheFile: "rejects", GitHubLoadsTheFile: "loads"}
	got := make([]string, 0, len(findings))
	for _, finding := range findings {
		got = append(got, fmt.Sprintf("%d:%d %s %s", finding.Position.Line, finding.Position.Column, finding.Code, verdicts[finding.LoadVerdict]))
	}
	slices.Sort(got)
	want := []string{
		"11:9 unknown-key loads",
		"13:5 unknown-key loads",
		"15:5 unknown-key loads",
		"17:5 unknown-key rejects",
		"18:1 unknown-key rejects",
		"21:14 alias loads",
		"22:5 unknown-key rejects",
		"26:24 duplicate-key loads",
		"29:9 unknown-key rejects",
		"30:1 multiple-documents loads",
		"3:5 unknown-key loads",
		"6:7 unknown-key loads",
		"8:5 unknown-key loads",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("verdicts differ\n got: %q\nwant: %q", got, want)
	}
}

// The runner counts every YAML event toward the limit, with or without aliases.
// https://github.com/actions/runner/blob/f9900d85bf95e738c59bb801af4757eac7c1cc26/src/Sdk/WorkflowParser/Conversion/YamlObjectReader.cs#L420-L425
func TestPlainDocumentPastTheYAMLEventLimitIsReported(t *testing.T) {
	t.Parallel()
	var source strings.Builder
	source.WriteString("on: push\npermissions: {}\nenv:\n")
	for index := range 25100 {
		fmt.Fprintf(&source, "  V%d: x\n", index)
	}
	source.WriteString("jobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo\n")
	_, findings := ParseWorkflow([]byte(source.String()))
	if !slices.ContainsFunc(findings, func(finding *SyntaxError) bool {
		return strings.Contains(finding.Message, "the document expands to more than 50000 YAML events here, and GitHub rejects the file")
	}) {
		t.Fatalf("findings %v report no YAML event limit", findings)
	}
}
