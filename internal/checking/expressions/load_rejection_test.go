package expressions

import (
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/input/references/reusableworkflows"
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
			name:     "first of two defects in source order",
			workflow: "on: workflow_call\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ${{ unknownfn() }}\n      - run: echo ${{ outputs.x }}\n  first:\n    if: ${{ toJSON }}\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo\n",
			line:     6, column: 23, message: `undefined function "unknownfn"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rejection, rejected := FirstLoadRejection([]byte(tc.workflow))
			if !rejected || rejection.Line != tc.line || rejection.Column != tc.column || !strings.Contains(rejection.Message, tc.message) {
				t.Fatalf("rejection=%+v rejected=%v, want %d:%d containing %q", rejection, rejected, tc.line, tc.column, tc.message)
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
			name:     "file the workflow parser cannot read",
			workflow: "on: [\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if rejection, rejected := FirstLoadRejection([]byte(tc.workflow)); rejected || rejection != (reusableworkflows.LoadRejection{}) {
				t.Fatalf("rejection=%+v rejected=%v, want none", rejection, rejected)
			}
		})
	}
}
