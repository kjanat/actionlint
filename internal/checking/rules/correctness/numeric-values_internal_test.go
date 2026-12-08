package correctness

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
)

func TestQuotedScalarEditRequiresMatchingSource(t *testing.T) {
	t.Parallel()
	for name, source := range map[string]*definition.ScriptSource{
		"missing":       nil,
		"other text":    definition.NewScriptSource("3.1"),
		"unmapped text": definition.NewScriptSource("3.10"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if edit, ok := quotedScalarEdit(source, "3.10"); ok {
				t.Fatalf("edit without a mapped source: %+v", edit)
			}
		})
	}
}

func TestTrailingZeroFloatsSkipAbsentDeclarations(t *testing.T) {
	t.Parallel()
	if got := TrailingZeroFloatsInWorkflow(workflows.BoundWorkflow{}); got != nil {
		t.Fatalf("absent workflow: %+v", got)
	}
	if got := TrailingZeroFloatsInJob(workflows.BoundJob{}, nil); got != nil {
		t.Fatalf("absent job: %+v", got)
	}
	if got := TrailingZeroFloatsInStep(workflows.BoundStep{}); got != nil {
		t.Fatalf("absent step: %+v", got)
	}
	floats := &trailingZeroFloats{}
	floats.scalar(nil)
	floats.inputMapping(nil)
	floats.inputs(map[string]*definition.ActionArgument{"missing": nil})
	floats.env(&definition.Env{Vars: map[string]*definition.EnvVar{"MISSING": nil}})
	floats.workflowCall(nil, nil)
	floats.workflowCall(&definition.WorkflowCall{}, nil)
	floats.workflowCall(&definition.WorkflowCall{Uses: &definition.String{Value: "${{ vars.WORKFLOW }}"}}, nil)
	floats.workflowCall(&definition.WorkflowCall{Uses: &definition.String{Value: "./workflows/reusable.yaml"}}, nil)
	floats.matrix(nil)
	floats.matrix(&definition.Matrix{
		Rows:    map[string]*definition.MatrixRow{"missing": nil},
		Include: &definition.MatrixCombinations{Combinations: []*definition.MatrixCombination{nil, {Assigns: map[string]*definition.MatrixAssign{"missing": nil}}}},
	})
	if len(floats.out) != 0 {
		t.Fatalf("findings from absent declarations: %+v", floats.out)
	}
}
