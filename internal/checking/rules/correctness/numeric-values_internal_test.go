package correctness

import (
	"testing"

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
