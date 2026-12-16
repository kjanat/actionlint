package parser_test

import (
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"

	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
)

func TestWorkflowLiteralStaticValues(t *testing.T) {
	t.Parallel()
	source := []byte(`on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - id: ${{ 'build' }}
        run: echo ok
        shell: ${{ 'bash' }}
      - uses: ${{ 'docker://alpine:3' }}
        with: {entrypoint: sh, args: -c}
`)
	w, errs := parser.ParseWorkflow(source)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	steps := w.Jobs["test"].Steps
	if steps[0].ID.Value != "build" || steps[0].ID.Pos.Line != 6 || steps[0].Exec.(*definition.ExecRun).Shell.Value != "bash" {
		t.Fatal("static values or positions changed")
	}
	action := steps[1].Exec.(*definition.ExecAction)
	if action.Uses.Value != "docker://alpine:3" || action.Entrypoint == nil || action.Args == nil || len(action.Inputs) != 0 {
		t.Fatalf("Docker input dispatch lost: %#v", action)
	}
}

func TestDockerBuiltinInputsRequireScalarYAMLValues(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"args", "EnTrYpOiNt"} {
		for _, collection := range []string{"[]", "{}"} {
			text := "on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: docker://alpine:3\n        with:\n          " + name + ": " + collection + "\n"
			_, errors := parser.ParseWorkflow([]byte(text))
			if len(errors) != 1 || errors[0].Position.Line != 8 || errors[0].Position.Column != 13+len(name) || !strings.Contains(errors[0].Message, "expected scalar node") {
				t.Fatalf("%s: %v", text, errors)
			}
		}
	}
}
