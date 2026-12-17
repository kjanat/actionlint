package workflow_test

import (
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/finding"
)

func requireWorkflowFindings(t *testing.T, source string, want ...string) {
	t.Helper()
	diagnostics := testutil.WorkflowDiagnostics(t, source, "")
	slices.SortFunc(diagnostics, func(a, b results.Diagnostic) int {
		return finding.Compare(finding.FromDiagnostic(a), finding.FromDiagnostic(b))
	})
	got := make([]string, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		got = append(got, formatDiagnostic(diagnostic))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("findings differ\n got: %q\nwant: %q", got, want)
	}
}

func TestEmptyKeyFromAnInsertedExpressionIsReportedOnce(t *testing.T) {
	t.Parallel()
	requireWorkflowFindings(t, `on: push
permissions: {}
env:
  ${{ insert }}: ${{ fromJSON('{"":"x"}') }}
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
`,
		`test.yaml:4:18: env has an empty property name [expression]`,
	)
}

func TestJobContainerOnARunnerWithoutDockerIsReportedAtTheContainerValue(t *testing.T) {
	t.Parallel()
	requireWorkflowFindings(t, `on: push
permissions: {}
jobs:
  scalar:
    runs-on: windows-latest
    container: alpine:3
    steps:
      - run: echo
  mapping:
    runs-on: windows-latest
    container:
      image: alpine:3
    steps:
      - run: echo
`,
		`test.yaml:6:16: job container requires a Linux runner with Docker. Runner selection "windows-latest" resolves to a non-Linux runner [container-runner]`,
		`test.yaml:12:7: job container requires a Linux runner with Docker. Runner selection "windows-latest" resolves to a non-Linux runner [container-runner]`,
	)
}

func TestExpressionSyntaxErrorIsReportedAtItsTokenWithTheOffsetInTheExpression(t *testing.T) {
	t.Parallel()
	requireWorkflowFindings(t, `on: push
permissions: {}
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
        env:
          A: ${{ 0x1g }}
`,
		`test.yaml:9:18: got unexpected character 'g' while lexing character following hex integer 0x1, expecting ''', '}', '(', ')', '[', ']', '.', '!', '<', '>', '=', '&', '|', '*', ',', ' '. located at position 1 within the expression [expression-syntax]`,
	)
}

func TestUnclosedExpressionIsReportedAtTheStartOfItsValue(t *testing.T) {
	t.Parallel()
	requireWorkflowFindings(t, `on: push
permissions: {}
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
        env:
          A: x ${{ github.sha
          B: ${{ 'unclosed }}
`,
		`test.yaml:9:14: unexpected EOF while lexing expression [expression-syntax]`,
		`test.yaml:10:14: got unexpected EOF while lexing end of string literal, expecting ''' [expression-syntax]`,
	)
}

func TestContextInAValueThatTakesNoneIsReportedAtTheStartOfTheValue(t *testing.T) {
	t.Parallel()
	requireWorkflowFindings(t, `on: push
permissions: {}
defaults:
  run:
    shell: bash ${{ env.SHELL }}
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
`,
		`test.yaml:5:12: context "env" is not allowed here. no context is available here. see https://docs.github.com/en/actions/learn-github-actions/contexts#context-availability for more details [context-availability]`,
	)
}

func TestExpressionInAStaticFieldIsReportedAtTheStartOfTheValue(t *testing.T) {
	t.Parallel()
	requireWorkflowFindings(t, `name: prefix ${{ 1 }}
on: push
permissions: {}
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
`,
		`test.yaml:1:7: expressions are not allowed in this static workflow field [expression]`,
	)
}

func TestObjectAsTheWholeMatrixIncludeIsRejected(t *testing.T) {
	t.Parallel()
	requireWorkflowFindings(t, `on: push
permissions: {}
jobs:
  test:
    strategy:
      matrix:
        os: [ubuntu-latest]
        include: ${{ fromJSON('{}') }}
    runs-on: ${{ matrix.os }}
    steps:
      - run: echo
  listed:
    strategy:
      matrix:
        os: [ubuntu-latest]
        include: ${{ fromJSON('[{"os":"ubuntu-latest"}]') }}
    runs-on: ${{ matrix.os }}
    steps:
      - run: echo
`,
		`test.yaml:8:18: matrix include must be an array of objects but got {} [expression]`,
	)
}

func TestQueueConflictFromAnExpressionIsReportedAtThatExpression(t *testing.T) {
	t.Parallel()
	const conflict = `"queue: max" cannot be combined with "cancel-in-progress: true" in "concurrency" section [expression]`
	requireWorkflowFindings(t, `on: push
permissions: {}
concurrency:
  group: build
  queue: max
  cancel-in-progress: ${{ true }}
jobs:
  test:
    runs-on: ubuntu-latest
    concurrency:
      group: test
      queue: ${{ 'max' }}
      cancel-in-progress: true
    steps:
      - run: echo
`,
		`test.yaml:6:23: `+conflict,
		`test.yaml:12:14: `+conflict,
	)
}

func TestShellOptionDefectIsReportedAtTheOption(t *testing.T) {
	t.Parallel()
	requireWorkflowFindings(t, `on: push
permissions: {}
defaults:
  run:
    shell: bash -Z {0}
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
        shell: bash -euo -pipefail {0}
      - run: echo
        shell: bash --rcfile {0} -o
      - run: echo
        shell: bash -e --noprofile {0}
      - run: echo
        shell: "bash -Z {0}"
`,
		`test.yaml:5:17: unknown option "-Z" for bash [shell-name]`,
		`test.yaml:11:26: invalid set option "-pipefail" [shell-name]`,
		`test.yaml:13:34: option "o" requires an argument [shell-name]`,
		`test.yaml:15:24: long option "--noprofile" must precede short options [shell-name]`,
		`test.yaml:17:16: unknown option "-Z" for bash [shell-name]`,
	)
}

// GitHub rejects on: {pull_request:} with "(Line: 2, Col: 38): Unexpected value 'pull_request:'".
//
// https://github.com/kjanat/actionlint-rs/actions/runs/49687104971
// https://github.com/kjanat/actionlint-rs/actions/runs/49687108743
func TestFlowEventKeyWithColonAndNoValueIsAnUnknownEvent(t *testing.T) {
	t.Parallel()
	const job = `permissions: {}
jobs:
  probe:
    runs-on: ubuntu-latest
    steps:
      - run: echo
`
	const unknownEvent = `. see https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#webhook-events for list of all Webhook event names [events]`
	requireWorkflowFindings(t, `name: probe
on: {push: {branches: ['probe/**']}, pull_request:}
`+job,
		`test.yaml:2:38: unknown Webhook event "pull_request:"`+unknownEvent,
	)
	requireWorkflowFindings(t, `name: probe
on: {workflow_dispatch:, push: {branches: ['probe/**']}}
`+job,
		`test.yaml:2:6: unknown Webhook event "workflow_dispatch:"`+unknownEvent,
	)
	requireWorkflowFindings(t, `name: probe
on: {push: {branches: ['probe/**']}, pull_request: }
env: {A:}
`+job)
}

// GitHub reads a flow event key with a colon as a name of its own, then compares names for
// duplicates. It rejected the first file with "(Line: 1, Col: 38): Unexpected value 'push:'",
// rejected the second without a message, and rejected the third with "(Line: 1, Col: 6):
// Unexpected value 'push:', (Line: 1, Col: 41): 'push:' is already defined".
//
// https://github.com/kjanat/actionlint-rs/actions/runs/49801510444
// https://github.com/kjanat/actionlint-rs/actions/runs/49801504373
// https://github.com/kjanat/actionlint-rs/actions/runs/49801507783
func TestFlowEventKeyWithColonIsComparedForDuplicatesWithItsColon(t *testing.T) {
	t.Parallel()
	const job = `permissions: {}
jobs:
  probe:
    runs-on: ubuntu-slim
    steps:
      - run: echo
`
	const unknownEvent = `. see https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#webhook-events for list of all Webhook event names [events]`
	requireWorkflowFindings(t, "on: {push: {branches: ['probe/**']}, push:}\n"+job,
		`test.yaml:1:38: unknown Webhook event "push:"`+unknownEvent,
	)
	requireWorkflowFindings(t, "on: {push:, push: {branches: ['probe/**']}}\n"+job,
		`test.yaml:1:6: unknown Webhook event "push:"`+unknownEvent,
	)
	requireWorkflowFindings(t, "on: {\"push:\": {branches: ['probe/**']}, push:}\n"+job,
		`test.yaml:1:6: unknown Webhook event "push:"`+unknownEvent,
		`test.yaml:1:41: key "push:" is duplicated in "on" section. previously defined at line:1,col:6 [syntax-check]`,
	)
}

// GitHub runs a workflow with an input type "notatype" under Workflow_Call, and rejects the same
// type under workflow_call with "(Line: 8, Col: 15): Unexpected value 'notatype'".
//
// https://github.com/kjanat/actionlint-rs/actions/runs/49687092990
// https://github.com/kjanat/actionlint-rs/actions/runs/49687101441
func TestWorkflowCallKeyInAnotherCaseHasUncheckedContent(t *testing.T) {
	t.Parallel()
	const afterTheKey = `    inputs:
      x:
        type: notatype
permissions: {}
jobs:
  probe:
    runs-on: ubuntu-latest
    steps:
      - run: echo
`
	const before = `name: probe
on:
  push:
    branches: ['probe/**']
`
	requireWorkflowFindings(t, before+"  Workflow_Call:\n"+afterTheKey)
	requireWorkflowFindings(t, before+"  workflow_call:\n"+afterTheKey,
		`test.yaml:8:15: invalid value "notatype" for input type of workflow_call event. it must be one of "boolean", "number", or "string" [syntax-check]`,
	)
}

func TestExpressionThatEndsTooEarlyIsReportedAtItsLastToken(t *testing.T) {
	t.Parallel()
	// On github.com, run 49587819243 failed with "Unexpected end of expression: '=='. Located at position 3 within expression: 1 ==".
	requireWorkflowFindings(t, `on: push
permissions: {}
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
        env:
          A: ${{ github.sha == }}
          B: ${{ toJson(hashFiles('a') }}
          C: ${{ github.event. }}
`,
		`test.yaml:9:29: unexpected end of input while parsing variable access, function call, null, bool, int, float or string. expecting "IDENT", "(", "INTEGER", "FLOAT", "STRING". located at position 12 within the expression [expression-syntax]`,
		`test.yaml:10:38: unexpected end of input while parsing arguments of function call. expecting ",", ")". located at position 21 within the expression [expression-syntax]`,
		`test.yaml:11:30: unexpected end of input while parsing object property dereference like 'a.b' or array element dereference like 'a.*'. expecting "IDENT", "*". located at position 13 within the expression [expression-syntax]`,
	)
}

func TestTrailingTextInAConditionIsReportedAtTheClosingBraces(t *testing.T) {
	t.Parallel()
	requireWorkflowFindings(t, `on: push
permissions: {}
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
        if: github.sha }} x
`,
		`test.yaml:8:24: unexpected trailing text in condition. located at position 12 within the expression [expression-syntax]`,
	)
}

func TestPropertyOfAnUnavailableContextGetsTheContextFindingOnly(t *testing.T) {
	t.Parallel()
	requireWorkflowFindings(t, `on: push
permissions: {}
jobs:
  test:
    runs-on: ubuntu-latest
    container:
      image: node:24
      env:
        A: ${{ runner.unknown }}
    env:
      B: ${{ runner.unknown }}
    steps:
      - run: echo
`,
		`test.yaml:9:23: property "unknown" is not defined in runner [expression-reference]`,
		`test.yaml:11:14: context "runner" is not allowed here. available contexts are "github", "inputs", "matrix", "needs", "secrets", "strategy", "vars". see https://docs.github.com/en/actions/learn-github-actions/contexts#context-availability for more details [context-availability]`,
	)
}

// GitHub ran this workflow, which inserts max-parallel into strategy (run 48331006818 of
// kjanat/action-ref-lab, file probe-strategy-insert-max-parallel.yml at b6b5ad2ec).
func TestStrategyThatInsertsMaxParallelLoads(t *testing.T) {
	t.Parallel()
	requireWorkflowFindings(t, `name: probe strategy insert max parallel
on:
  push:
    branches: ['probe/**']
permissions: {}
jobs:
  probe:
    runs-on: ubuntu-slim
    strategy:
      fail-fast: true
      ${{ insert }}:
        max-parallel: 2
      matrix:
        os: [literal]
    steps:
      - run: echo "${OS}"
        env:
          OS: ${{ matrix.os }}
`)
}

func TestMatrixKeyThatRepeatsAnInsertedKeyIsADuplicateInBothOrders(t *testing.T) {
	t.Parallel()
	const insertion = "        ${{ insert }}: '${{ fromJSON(''{\"os\": [\"b\"]}'') }}'\n"
	const literal = "        os: [a]\n"
	for name, matrix := range map[string]string{"insertion first": insertion + literal, "insertion last": literal + insertion} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			source := "on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    strategy:\n      matrix:\n" + matrix + "    steps:\n      - run: echo\n"
			var codes []string
			for _, diagnostic := range testutil.WorkflowDiagnostics(t, source, "") {
				codes = append(codes, diagnostic.Rule+"/"+diagnostic.Code)
			}
			if want := []string{"syntax-check/duplicate-key"}; !slices.Equal(codes, want) {
				t.Fatalf("codes %q, want %q", codes, want)
			}
		})
	}
}

// https://github.com/kjanat/actionlint-rs/actions/runs/50149528590
func TestNaNJobTimeoutLoadsWithoutFindings(t *testing.T) {
	t.Parallel()
	requireWorkflowFindings(t, `on: push
permissions: {}
jobs:
  test:
    runs-on: ubuntu-latest
    timeout-minutes: ${{ NaN }}
    steps:
      - run: echo
`)
}
