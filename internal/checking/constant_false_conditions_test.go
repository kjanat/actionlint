package checking_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/tempdir"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
)

const compositeActionWithAnUnknownShell = `name: composite
description: test
runs:
  using: composite
  steps:
    - shell: dash
      run: echo composite
`

const nodeActionWithAMissingMainFile = `name: node
description: test
runs:
  using: node24
  main: missing.js
`

func findingsOfRules(t *testing.T, files map[string]string, workflows []string, rules ...string) []string {
	t.Helper()
	root := tempdir.Physical(t)
	writeGitRepository(t, root)
	for name, content := range files {
		writeFixture(t, root, name, content)
	}
	paths := make([]string, 0, len(workflows))
	for _, name := range workflows {
		paths = append(paths, filepath.Join(root, filepath.FromSlash(name)))
	}
	result, err := checking.Check(t.Context(), checking.Options{WorkingDir: root}, checkrequest.Request{Kind: checkrequest.Files, Paths: paths})
	if err != nil {
		t.Fatal(err)
	}
	findings := []string{}
	for _, diagnostic := range result.Diagnostics {
		for _, rule := range rules {
			if diagnostic.Rule != rule {
				continue
			}
			lines := strings.Split(files[filepath.ToSlash(diagnostic.Path)], "\n")
			findings = append(findings, fmt.Sprintf("%s %s/%s at %q", filepath.ToSlash(diagnostic.Path), diagnostic.Rule, diagnostic.Code, strings.TrimSpace(lines[diagnostic.Start.Line-1])))
		}
	}
	return findings
}

func TestFindingWhereTheStepRunsIsDroppedUnderAConstantFalseStepOrJobCondition(t *testing.T) {
	t.Parallel()
	files := map[string]string{".github/workflows/ci.yml": `on: push
permissions: {}
jobs:
  skipped-job:
    if: false
    runs-on: ubuntu-latest
    steps:
      - shell: dash
        run: echo skipped-job
  running:
    runs-on: ubuntu-latest
    steps:
      - if: ${{ false }}
        shell: ksh
        run: echo skipped-step
      - shell: zsh
        run: echo running
`}
	actual := findingsOfRules(t, files, []string{".github/workflows/ci.yml"}, "shell-name")
	expected := []string{`.github/workflows/ci.yml shell-name/ at "- shell: zsh"`}
	if diff := cmp.Diff(expected, actual); diff != "" {
		t.Errorf("findings (-expected +actual):\n%s", diff)
	}
}

func TestFindingBeforeTheStepConditionIsDroppedOnlyUnderAConstantFalseJobCondition(t *testing.T) {
	t.Parallel()
	files := map[string]string{".github/workflows/ci.yml": `on: push
permissions: {}
jobs:
  skipped-job:
    if: false
    runs-on: ubuntu-latest
    env:
      JOB: ${{ fromJSON('{"job"') }}
    steps:
      - env:
          STEP: ${{ fromJSON('{"skipped-job-step"') }}
        uses: https://github.com/actions/checkout@v4
  running:
    runs-on: ubuntu-latest
    steps:
      - if: false
        env:
          STEP: ${{ fromJSON('{"skipped-step"') }}
        uses: https://github.com/actions/checkout@v4
`}
	actual := findingsOfRules(t, files, []string{".github/workflows/ci.yml"}, "expression-call", "vendor-lock-in")
	expected := []string{
		`.github/workflows/ci.yml expression-call/invalid-json at "STEP: ${{ fromJSON('{\"skipped-step\"') }}"`,
		`.github/workflows/ci.yml vendor-lock-in/ at "uses: https://github.com/actions/checkout@v4"`,
	}
	if diff := cmp.Diff(expected, actual); diff != "" {
		t.Errorf("findings (-expected +actual):\n%s", diff)
	}
}

const workflowWithAnUnknownDefaultShell = `on: push
permissions: {}
defaults:
  run:
    shell: dash
jobs:
  skipped-job:
    if: false
    runs-on: ubuntu-latest
    steps:
      - run: echo skipped-job
%s`

func TestWorkflowDefaultsFindingStaysWhileAStepRunningJobRuns(t *testing.T) {
	t.Parallel()
	files := map[string]string{".github/workflows/ci.yml": fmt.Sprintf(workflowWithAnUnknownDefaultShell, `  running:
    runs-on: ubuntu-latest
    steps:
      - run: echo running
`)}
	actual := findingsOfRules(t, files, []string{".github/workflows/ci.yml"}, "shell-name")
	expected := []string{`.github/workflows/ci.yml shell-name/ at "shell: dash"`}
	if diff := cmp.Diff(expected, actual); diff != "" {
		t.Errorf("findings (-expected +actual):\n%s", diff)
	}
}

func TestWorkflowDefaultsFindingIsDroppedWhenEveryStepRunningJobIsSkipped(t *testing.T) {
	t.Parallel()
	files := map[string]string{".github/workflows/ci.yml": fmt.Sprintf(workflowWithAnUnknownDefaultShell, "")}
	actual := findingsOfRules(t, files, []string{".github/workflows/ci.yml"}, "shell-name")
	if diff := cmp.Diff([]string{}, actual); diff != "" {
		t.Errorf("findings (-expected +actual):\n%s", diff)
	}
}

// GitHub fails the run at startup on a `with` value of the wrong type for a number input, also from
// a job with `if: ${{ false }}`.
func TestFindingsAtRunStartupStayInASkippedJob(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		".github/workflows/ci.yml": `on: push
permissions: {}
jobs:
  skipped-call:
    if: ${{ false }}
    uses: ./.github/workflows/called.yml
    with:
      count: many
  skipped-job:
    if: false
    runs-on: ${{ fromJSON('{"runner"') }}
    steps:
      - run: echo skipped-job
`,
		".github/workflows/called.yml": `on:
  workflow_call:
    inputs:
      count:
        type: number
permissions: {}
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
`,
	}
	actual := findingsOfRules(t, files, []string{".github/workflows/ci.yml"}, "expression", "expression-call")
	expected := []string{
		`.github/workflows/ci.yml expression/ at "count: many"`,
		`.github/workflows/ci.yml expression-call/invalid-json at "runs-on: ${{ fromJSON('{\"runner\"') }}"`,
	}
	if diff := cmp.Diff(expected, actual); diff != "" {
		t.Errorf("findings (-expected +actual):\n%s", diff)
	}
}

func TestActionManifestFindingIsDroppedWhenEveryCallIsSkipped(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"composite/action.yml": compositeActionWithAnUnknownShell,
		"node/action.yml":      nodeActionWithAMissingMainFile,
		".github/workflows/ci.yml": `on: push
permissions: {}
jobs:
  skipped-job:
    if: false
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
      - uses: ./composite
  running:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
      - if: false
        uses: ./composite
      - if: false
        uses: ./node
`,
	}
	actual := findingsOfRules(t, files, []string{".github/workflows/ci.yml"}, "shell-name", "missing-file")
	if diff := cmp.Diff([]string{}, actual); diff != "" {
		t.Errorf("findings (-expected +actual):\n%s", diff)
	}
}

func TestActionManifestFindingStaysWhenOneCallInTheSameWorkflowRuns(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"composite/action.yml": compositeActionWithAnUnknownShell,
		"node/action.yml":      nodeActionWithAMissingMainFile,
		".github/workflows/ci.yml": `on: push
permissions: {}
jobs:
  skipped-job:
    if: false
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
      - uses: ./composite
      - uses: ./node
  running:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
      - uses: ./composite
      - uses: ./node
`,
	}
	actual := findingsOfRules(t, files, []string{".github/workflows/ci.yml"}, "shell-name", "missing-file")
	expected := []string{
		`composite/action.yml shell-name/ at "- shell: dash"`,
		`node/action.yml missing-file/missing-file at "main: missing.js"`,
	}
	if diff := cmp.Diff(expected, actual); diff != "" {
		t.Errorf("findings (-expected +actual):\n%s", diff)
	}
}

func TestActionManifestFindingStaysWhenOneCallInAnotherWorkflowRuns(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"composite/action.yml": compositeActionWithAnUnknownShell,
		"node/action.yml":      nodeActionWithAMissingMainFile,
		".github/workflows/skipped.yml": `on: push
permissions: {}
jobs:
  skipped-job:
    if: false
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
      - uses: ./composite
      - uses: ./node
`,
		".github/workflows/running.yml": `on: push
permissions: {}
jobs:
  running:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
      - uses: ./composite
      - uses: ./node
`,
	}
	actual := findingsOfRules(t, files, []string{".github/workflows/skipped.yml", ".github/workflows/running.yml"}, "shell-name", "missing-file")
	expected := []string{
		`composite/action.yml shell-name/ at "- shell: dash"`,
		`node/action.yml missing-file/missing-file at "main: missing.js"`,
	}
	if diff := cmp.Diff(expected, actual); diff != "" {
		t.Errorf("findings (-expected +actual):\n%s", diff)
	}
}

const compositeActionWithASkippedStep = `name: composite
description: test
runs:
  using: composite
  steps:
    - id: 1-invalid
      if: false
      shell: dash
      run: echo skipped
`

const workflowCallingTheCompositeAction = `on: push
permissions: {}
jobs:
  running:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
      - uses: ./composite
`

func TestFindingWhereACompositeStepRunsIsDroppedUnderItsConstantFalseCondition(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"composite/action.yml":     compositeActionWithASkippedStep,
		".github/workflows/ci.yml": workflowCallingTheCompositeAction,
	}
	actual := findingsOfRules(t, files, []string{".github/workflows/ci.yml"}, "shell-name")
	if diff := cmp.Diff([]string{}, actual); diff != "" {
		t.Errorf("findings (-expected +actual):\n%s", diff)
	}
}

func TestFindingAtActionManifestLoadIgnoresTheConditionOfItsCompositeStep(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"composite/action.yml":     compositeActionWithASkippedStep,
		".github/workflows/ci.yml": workflowCallingTheCompositeAction,
	}
	actual := findingsOfRules(t, files, []string{".github/workflows/ci.yml"}, "id")
	expected := []string{`composite/action.yml id/invalid-step-id at "- id: 1-invalid"`}
	if diff := cmp.Diff(expected, actual); diff != "" {
		t.Errorf("findings (-expected +actual):\n%s", diff)
	}
}

func TestDockerActionOnWindowsIsReportedOnlyWhereTheStepAndJobRun(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"docker/action.yml": `name: docker
description: test
runs:
  using: docker
  image: Dockerfile
`,
		"docker/Dockerfile": "FROM alpine:3\n",
		".github/workflows/ci.yml": `on: push
permissions: {}
jobs:
  skipped-job:
    if: false
    runs-on: windows-latest
    steps:
      - uses: actions/checkout@v6
      - uses: ./docker
  running:
    runs-on: windows-latest
    steps:
      - uses: actions/checkout@v6
      - if: false
        uses: ./docker
      - uses: docker://alpine:3
`,
	}
	actual := findingsOfRules(t, files, []string{".github/workflows/ci.yml"}, "container-runner")
	expected := []string{`.github/workflows/ci.yml container-runner/ at "- uses: docker://alpine:3"`}
	if diff := cmp.Diff(expected, actual); diff != "" {
		t.Errorf("findings (-expected +actual):\n%s", diff)
	}
}

const workflowCallingTheManifestOnlyFromASkippedStep = `on: push
permissions: {}
jobs:
  running:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
      - if: false
        uses: ./composite
`

func TestActionManifestWarningWithoutAGitHubRejectionStaysWhenEveryCallIsSkipped(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"composite/action.yml": `name: composite
description: test
unknown: key
runs:
  using: composite
  steps:
    - shell: bash
      run: echo composite
`,
		".github/workflows/ci.yml": workflowCallingTheManifestOnlyFromASkippedStep,
	}
	actual := findingsOfRules(t, files, []string{".github/workflows/ci.yml"}, "syntax-check")
	expected := []string{`composite/action.yml syntax-check/extra-key at "unknown: key"`}
	if diff := cmp.Diff(expected, actual); diff != "" {
		t.Errorf("findings (-expected +actual):\n%s", diff)
	}
}

func TestActionManifestFindingOutsideEveryStepIsDroppedWhenEveryCallIsSkipped(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"composite/action.yml": `name: composite
description: test
outputs:
  value:
    description: test
    value: ${{ fromJSON('{"output"') }}
runs:
  using: composite
  steps:
    - shell: bash
      run: echo composite
`,
		".github/workflows/ci.yml": workflowCallingTheManifestOnlyFromASkippedStep,
	}
	actual := findingsOfRules(t, files, []string{".github/workflows/ci.yml"}, "expression-call")
	if diff := cmp.Diff([]string{}, actual); diff != "" {
		t.Errorf("findings (-expected +actual):\n%s", diff)
	}
}

func TestMissingFormatPlaceholderIsDroppedUnderAConstantFalseStepConditionAndAnUnusedArgumentStays(t *testing.T) {
	t.Parallel()
	files := map[string]string{".github/workflows/ci.yml": `on: push
permissions: {}
jobs:
  running:
    runs-on: ubuntu-latest
    steps:
      - if: false
        run: echo "${{ format('{0}{1}', 'missing') }}"
      - if: false
        run: echo "${{ format('{0}', 'used', 'unused') }}"
      - run: echo "${{ format('{0}{1}', 'running') }}"
`}
	actual := findingsOfRules(t, files, []string{".github/workflows/ci.yml"}, "expression-call")
	expected := []string{
		`.github/workflows/ci.yml expression-call/unused-format-argument at "run: echo \"${{ format('{0}', 'used', 'unused') }}\""`,
		`.github/workflows/ci.yml expression-call/format-placeholder at "- run: echo \"${{ format('{0}{1}', 'running') }}\""`,
	}
	if diff := cmp.Diff(expected, actual); diff != "" {
		t.Errorf("findings (-expected +actual):\n%s", diff)
	}
}

func TestJobConditionWithAFailingOperandBeforeFalseKeepsTheFindingsOfTheJob(t *testing.T) {
	t.Parallel()
	files := map[string]string{".github/workflows/ci.yml": `on: push
permissions: {}
jobs:
  failing-job:
    if: ${{ fromJSON('{"bad"') && false }}
    runs-on: ubuntu-latest
    env:
      JOB: ${{ fromJSON('{"job"') }}
    steps:
      - run: echo
`}
	actual := findingsOfRules(t, files, []string{".github/workflows/ci.yml"}, "expression-call")
	expected := []string{
		`.github/workflows/ci.yml expression-call/invalid-json at "if: ${{ fromJSON('{\"bad\"') && false }}"`,
		`.github/workflows/ci.yml expression-call/invalid-json at "JOB: ${{ fromJSON('{\"job\"') }}"`,
	}
	if diff := cmp.Diff(expected, actual); diff != "" {
		t.Errorf("findings (-expected +actual):\n%s", diff)
	}
}

// GitHub skipped the steps of the first two cases quietly or ran them, and failed the step of the
// third case on fromJSON (runs 49976527338, 49976527299 and 49976527321 of kjanat/actionlint-rs).
// It ran the steps with an unchosen case() branch and failed the step whose case() predicate calls
// fromJSON (runs 49977279261, 49977279374 and 49977280446).
func TestInvalidJSONIsReportedUnlessGitHubNeverEvaluatesTheOperand(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		condition string
		expected  []string
	}{
		{"false && fromJSON('bad')", []string{}},
		{"true || fromJSON('bad')", []string{}},
		{"fromJSON('bad') && false", []string{`.github/workflows/ci.yml expression-call/invalid-json at "- if: ${{ fromJSON('bad') && false }}"`}},
		{"github.ref == 'refs/heads/main' || fromJSON('bad')", []string{`.github/workflows/ci.yml expression-call/invalid-json at "- if: ${{ github.ref == 'refs/heads/main' || fromJSON('bad') }}"`}},
		{"github.ref == 'refs/heads/main' && fromJSON('bad')", []string{`.github/workflows/ci.yml expression-call/invalid-json at "- if: ${{ github.ref == 'refs/heads/main' && fromJSON('bad') }}"`}},
		{"case(true, 'a', fromJSON('bad')) == 'a'", []string{}},
		{"case(false, fromJSON('bad'), 'b') == 'b'", []string{}},
		{"case(fromJSON('bad'), 'a', 'b') == 'a'", []string{`.github/workflows/ci.yml expression-call/invalid-json at "- if: ${{ case(fromJSON('bad'), 'a', 'b') == 'a' }}"`}},
	} {
		t.Run(tc.condition, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{".github/workflows/ci.yml": "on: push\npermissions: {}\njobs:\n  probe:\n    runs-on: ubuntu-slim\n    steps:\n      - if: ${{ " + tc.condition + " }}\n        run: echo\n"}
			actual := findingsOfRules(t, files, []string{".github/workflows/ci.yml"}, "expression-call")
			if diff := cmp.Diff(tc.expected, actual); diff != "" {
				t.Errorf("findings (-expected +actual):\n%s", diff)
			}
		})
	}
}

func TestActionManifestOutputAfterASkippedStepTakesTheConditionOfTheCall(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, workflow string
		expected       []string
	}{
		{"the call runs", workflowCallingTheCompositeAction, []string{`composite/action.yml expression-call/invalid-json at "value: ${{ fromJSON('{\"output\"') }}"`}},
		{"every call is skipped", workflowCallingTheManifestOnlyFromASkippedStep, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{
				"composite/action.yml": `name: composite
description: test
runs:
  using: composite
  steps:
    - if: false
      shell: bash
      run: echo skipped
outputs:
  value:
    description: test
    value: ${{ fromJSON('{"output"') }}
`,
				".github/workflows/ci.yml": tc.workflow,
			}
			actual := findingsOfRules(t, files, []string{".github/workflows/ci.yml"}, "expression-call")
			if diff := cmp.Diff(tc.expected, actual); diff != "" {
				t.Errorf("findings (-expected +actual):\n%s", diff)
			}
		})
	}
}

func TestSnapshotAfterTheStepsTakesTheConditionOfTheJob(t *testing.T) {
	t.Parallel()
	files := map[string]string{".github/workflows/ci.yml": `on: push
permissions: {}
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - if: false
        run: echo
    snapshot:
      image-name: ${{ fromJSON('{"image"') }}
`}
	actual := findingsOfRules(t, files, []string{".github/workflows/ci.yml"}, "expression-call")
	expected := []string{`.github/workflows/ci.yml expression-call/invalid-json at "image-name: ${{ fromJSON('{\"image\"') }}"`}
	if diff := cmp.Diff(expected, actual); diff != "" {
		t.Errorf("findings (-expected +actual):\n%s", diff)
	}
}

func TestExpressionInsertedIntoStrategyIsChecked(t *testing.T) {
	t.Parallel()
	files := map[string]string{".github/workflows/ci.yml": `on: push
permissions: {}
jobs:
  build:
    runs-on: ubuntu-latest
    strategy:
      ${{ insert }}: ${{ fromJSON('{"strategy"') }}
    steps:
      - run: echo
`}
	actual := findingsOfRules(t, files, []string{".github/workflows/ci.yml"}, "expression-call")
	expected := []string{`.github/workflows/ci.yml expression-call/invalid-json at "${{ insert }}: ${{ fromJSON('{\"strategy\"') }}"`}
	if diff := cmp.Diff(expected, actual); diff != "" {
		t.Errorf("findings (-expected +actual):\n%s", diff)
	}
}

// The runner requires a mapping for each item of include and exclude.
// https://github.com/actions/runner/blob/f9900d85bf95e738c59bb801af4757eac7c1cc26/src/Sdk/WorkflowParser/Conversion/MatrixBuilder.cs#L428-L437
func TestEveryElementOfAMatrixFilterExpressionIsAMapping(t *testing.T) {
	t.Parallel()
	for _, section := range []string{"include", "exclude"} {
		t.Run(section, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{".github/workflows/ci.yml": `on: push
permissions: {}
jobs:
  build:
    runs-on: ubuntu-latest
    strategy:
      matrix:
        lane: [a, b]
        ` + section + `: ${{ fromJSON('[{"lane":"a"},42]') }}
    steps:
      - run: echo
`}
			actual := findingsOfRules(t, files, []string{".github/workflows/ci.yml"}, "expression")
			expected := []string{".github/workflows/ci.yml expression/ at \"" + section + ": ${{ fromJSON('[{\\\"lane\\\":\\\"a\\\"},42]') }}\""}
			if diff := cmp.Diff(expected, actual); diff != "" {
				t.Errorf("findings (-expected +actual):\n%s", diff)
			}
		})
	}
}

const actionWithAnUnsupportedRuntime = `name: broken
description: test
runs:
  using: node0
  main: index.js
`

// The runner prepares a $/ action and loads its manifest at job setup, before any step condition.
// It loads a ./ action when its step runs.
// https://github.com/actions/runner/blob/f9900d85bf95e738c59bb801af4757eac7c1cc26/src/Runner.Worker/ActionManager.cs#L272-L280
func TestManifestLoadFindingOfASkippedStepFollowsWhenGitHubLoadsTheManifest(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		uses     string
		expected []string
	}{
		{"$/broken", []string{`broken/action.yml action-runtime/runtime-unsupported at "using: node0"`}},
		{"./broken", []string{}},
	} {
		t.Run(tc.uses, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{
				"broken/action.yml": actionWithAnUnsupportedRuntime,
				"broken/index.js":   "",
				".github/workflows/ci.yml": `on: push
permissions: {}
jobs:
  running:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
      - if: false
        uses: ` + tc.uses + `
`,
			}
			actual := findingsOfRules(t, files, []string{".github/workflows/ci.yml"}, "action-runtime")
			if diff := cmp.Diff(tc.expected, actual); diff != "" {
				t.Errorf("findings (-expected +actual):\n%s", diff)
			}
		})
	}
}

// The runner evaluates the job container and the service containers only for a job that runs.
// https://github.com/actions/runner/blob/f9900d85bf95e738c59bb801af4757eac7c1cc26/src/Runner.Worker/JobExtension.cs#L250-L273
func TestContainerAndServiceFieldsTakeTheConditionOfTheJob(t *testing.T) {
	t.Parallel()
	files := map[string]string{".github/workflows/ci.yml": `on: push
permissions: {}
jobs:
  skipped:
    if: false
    runs-on: ubuntu-latest
    container:
      image: node:24
      options: ${{ fromJSON('{"options"') }}
    services:
      database:
        image: postgres:18
        credentials:
          username: user
          password: ${{ fromJSON('{"password"') }}
        env:
          NAME: ${{ fromJSON('{"env"') }}
    steps:
      - run: echo
`}
	actual := findingsOfRules(t, files, []string{".github/workflows/ci.yml"}, "expression-call")
	if diff := cmp.Diff([]string{}, actual); diff != "" {
		t.Errorf("findings (-expected +actual):\n%s", diff)
	}
}

func TestMissingSelfRepositoryActionOfASkippedStepStays(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		uses     string
		expected []string
	}{
		{"$/missing", []string{`.github/workflows/ci.yml missing-local-action/ at "uses: $/missing"`}},
		{"./missing", []string{}},
	} {
		t.Run(tc.uses, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{".github/workflows/ci.yml": `on: push
permissions: {}
jobs:
  running:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
      - if: false
        uses: ` + tc.uses + `
`}
			actual := findingsOfRules(t, files, []string{".github/workflows/ci.yml"}, "missing-local-action")
			if diff := cmp.Diff(tc.expected, actual); diff != "" {
				t.Errorf("findings (-expected +actual):\n%s", diff)
			}
		})
	}
}

func TestWorkflowLevelFindingKeepsItsGuardOnlyInEnvAndDefaults(t *testing.T) {
	t.Parallel()
	files := map[string]string{".github/workflows/ci.yml": `on:
  workflow_call:
    outputs:
      result:
        value: ${{ fromJSON('{"output"') }}
permissions: {}
env:
  WORKFLOW: ${{ fromJSON('{"env"') }}
jobs:
  skipped:
    if: false
    runs-on: ubuntu-latest
    steps:
      - run: echo
`}
	actual := findingsOfRules(t, files, []string{".github/workflows/ci.yml"}, "expression-call")
	expected := []string{`.github/workflows/ci.yml expression-call/invalid-json at "value: ${{ fromJSON('{\"output\"') }}"`}
	if diff := cmp.Diff(expected, actual); diff != "" {
		t.Errorf("findings (-expected +actual):\n%s", diff)
	}
}
