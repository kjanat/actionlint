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
		{"composite step run", "action.yml", "name: test\ndescription: test\nruns:\n  using: composite\n  steps:\n    - run: echo \"${{ format('{0}', 'used', 'unused') }}\"\n      shell: bash\n"},
		{"composite step with", "action.yml", "name: test\ndescription: test\nruns:\n  using: composite\n  steps:\n    - uses: actions/checkout@v6\n      with:\n        ref: ${{ format('{0}', 'used', 'unused') }}\n"},
		{"input default", "action.yml", "name: test\ndescription: test\ninputs:\n  value:\n    description: value\n    default: ${{ format('{0}', 'used', 'unused') }}\nruns:\n  using: composite\n  steps:\n    - run: echo\n      shell: bash\n"},
		{"output value", "action.yml", "name: test\ndescription: test\noutputs:\n  value:\n    description: value\n    value: ${{ format('{0}', 'used', 'unused') }}\nruns:\n  using: composite\n  steps:\n    - run: echo\n      shell: bash\n"},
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
