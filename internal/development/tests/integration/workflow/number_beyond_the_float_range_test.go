package workflow_test

import (
	"strings"
	"testing"
)

var digitsBeyondTheFloatRange = strings.Repeat("9", 400)

func TestMaxParallelBeyondTheFloatRangeIsAnInvalidInteger(t *testing.T) {
	t.Parallel()
	requireWorkflowFindings(t, `on: push
permissions: {}
jobs:
  test:
    runs-on: ubuntu-latest
    strategy:
      max-parallel: `+digitsBeyondTheFloatRange+`
      matrix:
        os: [a]
    steps:
      - run: echo
`,
		`test.yaml:7:21: invalid integer value: "`+digitsBeyondTheFloatRange+`": strconv.Atoi: parsing "`+digitsBeyondTheFloatRange+`": value out of range [syntax-check]`,
	)
}

func TestNumberInputDefaultBeyondTheFloatRangeIsANumber(t *testing.T) {
	t.Parallel()
	requireWorkflowFindings(t, `on:
  workflow_dispatch:
    inputs:
      n:
        type: number
        default: `+digitsBeyondTheFloatRange+`
permissions: {}
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
`)
}

func TestMatrixValueBeyondTheFloatRangeIsANumber(t *testing.T) {
	t.Parallel()
	requireWorkflowFindings(t, `on: push
permissions: {}
jobs:
  test:
    runs-on: ubuntu-latest
    strategy:
      matrix:
        n: [`+digitsBeyondTheFloatRange+`]
    timeout-minutes: ${{ matrix.n }}
    steps:
      - run: echo
`)
}
