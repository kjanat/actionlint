package expressions_test

import (
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
)

func TestUnusedFormatArgumentIsAWarning(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, path, source string
	}{
		{"workflow", "workflow.yml", "on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo \"${{ format('{0}', 'used', 'unused') }}\"\npermissions: {}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: t.TempDir()}, []workspace.InputFile{{Path: tc.path, Content: []byte(tc.source)}})
			if err != nil {
				t.Fatal(err)
			}
			var actual []string
			for _, diagnostic := range result.Diagnostics {
				if diagnostic.Rule == "expression-call" {
					actual = append(actual, diagnostic.Code+" "+string(diagnostic.Severity))
				}
			}
			if expected := []string{"unused-format-argument warning"}; !slices.Equal(actual, expected) {
				t.Fatalf("expression-call findings %q, want %q", actual, expected)
			}
		})
	}
}
