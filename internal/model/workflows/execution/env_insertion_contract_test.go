package execution_test

import (
	"fmt"
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"

	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/model/workflows/mappings"

	"actionlint.kjanat.dev/v2/internal/model/runners"
	"actionlint.kjanat.dev/v2/internal/model/workflows/execution"
)

func TestEnvironmentInsertionInvocationSafety(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, value           string
		checkout, shell, path bool
	}{
		{"unknown", "${{ fromJSON(vars.ENV) }}", true, true, true},
		{"constant object", `${{ fromJSON('{"VALUE":"text"}') }}`, false, false, false},
		{"empty object", `${{ fromJSON('{}') }}`, false, false, false},
		{"constant path", `${{ fromJSON('{"PATH":"custom"}') }}`, true, false, true},
		{"constant startup", `${{ fromJSON('{"BASH_ENV":"startup.sh"}') }}`, false, true, false},
		{"constant empty startup", `${{ fromJSON('{"BASH_ENV":""}') }}`, false, false, false},
		{"constant loader", `${{ fromJSON('{"LD_PRELOAD":"custom.so"}') }}`, true, true, false},
		{"constant empty loader", `${{ fromJSON('{"LD_PRELOAD":""}') }}`, false, false, false},
		{"constant checkout wrapper", `${{ fromJSON('{"GIT_EXEC_PATH":"custom"}') }}`, true, false, false},
		{"evaluated value remains data", `${{ fromJSON('{"BASH_ENV":"${{ '''' }}"}') }}`, false, true, false},
		{"evaluated name remains data", `${{ fromJSON('{"${{ ''PATH'' }}":"custom"}') }}`, false, false, false},
		{"invalid object", `${{ fromJSON('[]') }}`, true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			requireEnvironmentInsertionInvocationSafety(t, tc.value, "[]", tc.checkout, tc.shell, tc.path)
		})
	}
}

func TestRejectedLiteralEnvironmentInsertionKeepsInvocationSafety(t *testing.T) {
	t.Parallel()
	const rejectedMapping = `3:18: "${{ insert }}" in "env" section takes an expression, and GitHub rejects a mapping here [syntax-check]`
	const rejectedNestedMapping = `3:36: "${{ insert }}" in "env" section takes an expression, and GitHub rejects a mapping here [syntax-check]`
	for _, tc := range []struct {
		name, value, syntaxFindings string
		checkout, shell, path       bool
	}{
		{"safe literals", "{VALUE: text}", "[" + rejectedMapping + "]", false, false, false},
		{"nested path", "{'${{ insert }}': {PATH: custom}}", "[" + rejectedMapping + " " + rejectedNestedMapping + "]", true, false, true},
		{"shell startup", "{BASH_ENV: startup.sh}", "[" + rejectedMapping + "]", false, true, false},
		{"checkout wrapper", "{GIT_EXEC_PATH: custom}", "[" + rejectedMapping + "]", true, false, false},
		{"loader", "{LD_PRELOAD: custom.so}", "[" + rejectedMapping + "]", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			requireEnvironmentInsertionInvocationSafety(t, tc.value, tc.syntaxFindings, tc.checkout, tc.shell, tc.path)
		})
	}
}

func requireEnvironmentInsertionInvocationSafety(t *testing.T, value, syntaxFindings string, checkout, shell, path bool) {
	t.Helper()
	workflow, errs := parser.ParseWorkflow([]byte("on: push\nenv:\n  ${{ insert }}: " + value + "\njobs:\n  check:\n    runs-on: ubuntu-latest\n    steps: [{run: echo ok}]\n"))
	if got := fmt.Sprint(errs); got != syntaxFindings {
		t.Fatalf("syntax findings: %s, want %s", got, syntaxFindings)
	}
	env := workflow.Env
	if len(env.Vars) != 0 || len(env.Insertions) != 1 {
		t.Fatalf("directive parsed as an environment variable: %+v", env)
	}
	semantic := mappings.Resolve(definition.EnvMappingView(env))
	if got := execution.CheckoutEnvironmentUnknown(semantic, runners.MacOrLinux); got != checkout {
		t.Errorf("checkout environment unknown: %v, want %v (complete=%v entries=%v)", got, checkout, semantic.Complete(), mappingSummary(semantic))
	}
	if got := execution.ShellEnvironmentUnknown(semantic); got != shell {
		t.Errorf("shell environment unknown: %v, want %v (complete=%v entries=%v)", got, shell, semantic.Complete(), mappingSummary(semantic))
	}
	if got := execution.ShellPathUnknown(semantic); got != path {
		t.Errorf("shell path unknown: %v, want %v (complete=%v entries=%v)", got, path, semantic.Complete(), mappingSummary(semantic))
	}
}

func mappingSummary(resolved mappings.Mapping) []string {
	var summary []string
	for name, item := range resolved.Entries() {
		text, known := item.ScalarString()
		summary = append(summary, fmt.Sprintf("%s=%q (known=%v state=%d kind=%d)", name, text, known, item.State(), item.Kind()))
	}
	return summary
}
