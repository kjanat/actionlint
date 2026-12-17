package expressions

import (
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/input/references/reusableworkflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"
)

func TestFirstLoadRejectionOfACalledWorkflow(t *testing.T) {
	t.Parallel()
	const jobs = "jobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo\n"
	for _, tc := range []struct {
		name, workflow, message string
		line, column            int
	}{
		{
			name:     "unknown variable in a workflow_call output",
			workflow: "on:\n  workflow_call:\n    outputs:\n      version:\n        value: ${{ outputs.version }}\n" + jobs,
			line:     5, column: 20, message: `undefined variable "outputs"`,
		},
		{
			name:     "unknown variable in a step script",
			workflow: "on: workflow_call\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo '${{ outputs.required_input }}'\n",
			line:     6, column: 24, message: `undefined variable "outputs"`,
		},
		{
			name:     "expression of 21001 characters",
			workflow: "on: workflow_call\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ${{ '" + strings.Repeat("x", 20999) + "' }}\n",
			line:     6, column: 19, message: "the expression is 21001 characters long",
		},
		{
			name:     "unknown function",
			workflow: "on: workflow_call\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ${{ unknownfn() }}\n",
			line:     6, column: 23, message: `undefined function "unknownfn"`,
		},
		{
			name:     "even argument count of case",
			workflow: "on: workflow_call\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ${{ case(true, 'a') }}\n",
			line:     6, column: 23, message: "number of arguments is wrong",
		},
		{
			name:     "function name without a call",
			workflow: "on: workflow_call\njobs:\n  test:\n    if: ${{ toJSON }}\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo\n",
			line:     4, column: 13, message: `function "toJSON" must be called with parentheses`,
		},
		{
			name:     "context unavailable at the key",
			workflow: "on: workflow_call\njobs:\n  test:\n    runs-on: ${{ steps.x.outputs.y }}\n    steps:\n      - run: echo\n",
			line:     4, column: 18, message: `context "steps" is not allowed here`,
		},
		{
			name:     "function unavailable at the key",
			workflow: "on: workflow_call\njobs:\n  test:\n    if: ${{ hashFiles('x') }}\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo\n",
			line:     4, column: 13, message: `calling function "hashFiles" is not allowed here`,
		},
		{
			name:     "expression syntax error",
			workflow: "on: workflow_call\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ${{ github. }}\n",
			line:     6, column: 29, message: "unexpected end of input",
		},
		{
			name:     "unknown key at the workflow root",
			workflow: "on: workflow_call\nbogus: 1\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo\n",
			line:     2, column: 1, message: `unexpected key "bogus" for "workflow" section`,
		},
		{
			name:     "unknown key on a step",
			workflow: "on: workflow_call\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo\n        bogus: 1\n",
			line:     7, column: 9, message: `unexpected key "bogus" for step to run shell command`,
		},
		{
			name:     "first of two defects in source order",
			workflow: "on: workflow_call\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ${{ unknownfn() }}\n      - run: echo ${{ outputs.x }}\n  first:\n    if: ${{ toJSON }}\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo\n",
			line:     6, column: 23, message: `undefined function "unknownfn"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rejection, rejected, err := FirstLoadRejection([]byte(tc.workflow))
			if err != nil || !rejected || rejection.Line != tc.line || rejection.Column != tc.column || !strings.Contains(rejection.Message, tc.message) {
				t.Fatalf("rejection=%+v rejected=%v error=%v, want %d:%d containing %q", rejection, rejected, err, tc.line, tc.column, tc.message)
			}
		})
	}
}

func TestCalledWorkflowThatGitHubLoadsHasNoLoadRejection(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, workflow string }{
		{
			name:     "job output read by a workflow_call output",
			workflow: "on:\n  workflow_call:\n    outputs:\n      version:\n        value: ${{ jobs.test.outputs.version }}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    outputs:\n      version: ${{ steps.v.outputs.version }}\n    steps:\n      - run: echo\n        id: v\n",
		},
		{
			name:     "undeclared input property",
			workflow: "on: workflow_call\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ${{ inputs.missing }}\n",
		},
		{
			name:     "input default of another type than the input",
			workflow: "on:\n  workflow_call:\n    inputs:\n      count:\n        type: number\n        default: abc\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo\n",
		},
		{
			name:     "unknown key, filter and activity type under events",
			workflow: "on:\n  workflow_call:\n  push:\n    bogus: [a]\n  pull_request:\n    types: [bogus]\n  schedule:\n    - cron: '0 0 * * *'\n      bogus: 1\n  workflow_dispatch:\n    bogus: 1\n    inputs:\n      name:\n        bogus: 1\n  repository_dispatch:\n    bogus: 1\n  image_version:\n    bogus: 1\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo\n",
		},
		{
			name:     "second YAML document",
			workflow: "on: workflow_call\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo\n---\nbogus: 1\n",
		},
		{
			name:     "inserted key that repeats a key",
			workflow: "on: workflow_call\njobs:\n  test:\n    runs-on: ubuntu-latest\n    strategy:\n      matrix:\n        os: [a]\n        ${{ insert }}: '${{ fromJSON(''{\"os\": [\"b\"]}'') }}'\n    steps:\n      - run: echo\n",
		},
		{
			name:     "key that repeats an inserted key",
			workflow: "on: workflow_call\njobs:\n  test:\n    runs-on: ubuntu-latest\n    strategy:\n      matrix:\n        ${{ insert }}: '${{ fromJSON(''{\"os\": [\"b\"]}'') }}'\n        os: [a]\n    steps:\n      - run: echo\n",
		},
		{
			name:     "strategy that inserts max-parallel",
			workflow: "on: workflow_call\njobs:\n  test:\n    runs-on: ubuntu-slim\n    strategy:\n      fail-fast: true\n      ${{ insert }}:\n        max-parallel: 2\n      matrix:\n        os: [literal]\n    steps:\n      - run: echo\n",
		},
		{
			name:     "anchor without an alias",
			workflow: "on: workflow_call\njobs:\n  test:\n    runs-on: &runner ubuntu-latest\n    steps:\n      - run: echo\n",
		},
		{
			name:     "expression of 21000 characters",
			workflow: "on: workflow_call\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: ${{ '" + strings.Repeat("x", 20998) + "' }}\n",
		},
		{
			name:     "file the workflow parser cannot read",
			workflow: "on: [\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if workflow, _ := parser.ParseWorkflow([]byte(tc.workflow)); (workflow == nil) != (tc.name == "file the workflow parser cannot read") {
				t.Fatalf("parsed=%v, want the parser to read every other file", workflow != nil)
			}
			if rejection, rejected, err := FirstLoadRejection([]byte(tc.workflow)); err != nil || rejected || rejection != (reusableworkflows.LoadRejection{}) {
				t.Fatalf("rejection=%+v rejected=%v error=%v, want none", rejection, rejected, err)
			}
		})
	}
}
