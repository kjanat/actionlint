package workflow_test

import (
	"fmt"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/checking/scriptanalysis/registry"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
)

func TestStrategyExpressionParallelism(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, value string
		messages    []string
	}{
		{"fraction", "1.5", []string{`"max-parallel" value 1.5 is truncated to 1`}},
		{"fraction below one", "0.5", []string{`"max-parallel" value 0.5 is truncated to 0`, `"max-parallel" must be greater than zero but is 0`}},
		{"zero", "0", []string{`"max-parallel" must be greater than zero but is 0`}},
		{"negative", "-2", []string{`"max-parallel" must be greater than zero but is -2`}},
		{"positive", "2", nil},
		{"integral float", "2.0", nil},
		{"exponent", "2e1", nil},
	} {
		for _, form := range []string{"strategy", "field", "JSON field"} {
			t.Run(form+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				field := fmt.Sprintf(`strategy: ${{ fromJSON('{"Max-Parallel":%s}') }}`, tc.value)
				switch form {
				case "field":
					field = "strategy:\n      max-parallel: ${{ " + tc.value + " }}"
				case "JSON field":
					field = "strategy:\n      max-parallel: ${{ fromJSON('" + tc.value + "') }}"
				}
				request := checking.Options{Tools: registry.Registrations(registry.ToolSelections{"shellcheck": {Command: ""}})}
				var requestSources []workspace.InputFile
				var err error

				source := `on: push
jobs:
  build:
    runs-on: ubuntu-latest
    ` + field + `
    steps:
      - run: echo ok
permissions: {}
`
				requestSources = []workspace.InputFile{{Path: "workflow.yml", InputPath: "workflow.yml", Content: []byte(source), Project: nil}}
				errs, err := testutil.Diagnostics(checking.Analyze(t.Context(), request, requestSources))
				if err != nil {
					t.Fatal(err)
				}
				want := tc.messages
				if form == "strategy" {
					want = nil
				}
				var got []string
				for _, diagnostic := range errs {
					if diagnostic.Rule != "numeric-values" {
						t.Fatalf("parallelism finding of another rule: %v", errs)
					}
					got = append(got, diagnostic.Message)
				}
				slices.Sort(got)
				want = slices.Sorted(slices.Values(want))
				if !slices.Equal(got, want) {
					t.Fatalf("messages = %q, want %q", got, want)
				}
			})
		}
	}
}
