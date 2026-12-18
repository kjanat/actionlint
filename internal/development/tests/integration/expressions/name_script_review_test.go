package expressions_test

import (
	"fmt"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
)

func TestCompositeNameAndScalarDiagnostics(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, script, rule, suggestion string
	}{
		{"context", "echo '${{ githbu.ref }}'", "expression-reference", "github"},
		{"function", "echo '${{ startWith(github.ref, 'refs/') }}'", "expression-call", "startsWith"},
		{"boolean command", "${{ true }}", "script-interpolation", ""},
		{"number command", "${{ 42 }}", "script-interpolation", ""},
		{"serialized null command", "${{ toJSON(null) }}", "script-interpolation", ""},
		{"scalar argument", "echo '${{ true }}' '${{ 42 }}' '${{ toJSON(null) }}'", "", ""},
		{"unknown input", "echo '${{ inputs.text }}'", "expression-reference", ""},
		{"unknown output", "echo '${{ steps.build.outputs.text }}'", "expression-reference", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, _ := testutil.ExecutableFixture(t, "shellcheck")
			fixturefiles.Write(t, root, ".github/actionlint.yaml", "tools: {shellcheck: false, ruff: false}\n")
			fixturefiles.Write(t, root, "inner/action.yml", "name: inner\ndescription: test\nruns:\n  using: composite\n  steps:\n    - shell: bash\n      run: |\n        "+tc.script+"\n")
			result := testutil.Composite(t, root, "- uses: actions/checkout@v6\n- uses: ./inner", checking.Options{})
			if tc.rule == "" {
				if len(result.Diagnostics) != 0 {
					t.Fatal(result.Diagnostics)
				}
				return
			}
			if len(result.Diagnostics) != 1 || result.Diagnostics[0].Rule != tc.rule {
				t.Fatalf("expected one %s finding: %+v", tc.rule, result.Diagnostics)
			}
			if tc.suggestion != "" && !strings.Contains(result.Diagnostics[0].Message, `did you mean "`+tc.suggestion+`"?`) {
				t.Fatal(result.Diagnostics)
			}
		})
	}
}

func TestCompositeInterpolationIndependentOfActionValidation(t *testing.T) {
	t.Parallel()
	for _, standalone := range []bool{false, true} {
		for _, level := range []string{"error", "off"} {
			t.Run(fmt.Sprintf("standalone=%t/%s", standalone, level), func(t *testing.T) {
				t.Parallel()
				root, _ := testutil.ExecutableFixture(t, "shellcheck")
				config := "tools: {shellcheck: false, ruff: false}\nlint: {rules: {correctness: {syntax-check: off, expression: off, script-interpolation: " + level + "}}}\n"
				body := "name: inner\ndescription: test\nruns:\n  using: composite\n  steps:\n    - shell: bash\n      run: ${{ true }}\n"
				fixturefiles.Write(t, root, ".github/actionlint.yaml", config)
				fixturefiles.Write(t, root, "inner/action.yml", body)
				result := testutil.Composite(t, root, "- uses: actions/checkout@v6\n- uses: ./inner", checking.Options{})
				if standalone {
					cfg, err := checking.ConfigurationRules().ParseConfig([]byte(config))
					if err != nil {
						t.Fatal(err)
					}
					result, err = checking.Analyze(t.Context(), checking.Options{WorkingDir: root}, []workspace.InputFile{{Path: "inner/action.yml", Content: []byte(body), Config: cfg}})
					if err != nil {
						t.Fatal(err)
					}
				}
				want := 1
				if level == "off" {
					want = 0
				}
				if len(result.Diagnostics) != want || want == 1 && result.Diagnostics[0].Rule != "script-interpolation" {
					t.Fatalf("action and expression settings must not change the independent script rule: %+v", result.Diagnostics)
				}
			})
		}
	}
}

func TestCompositeInvalidNamePreservesIndependentScriptFinding(t *testing.T) {
	t.Parallel()
	for _, script := range []string{
		"echo '${{ github.ref_name }}' '${{ githbu.ref }}'",
		"echo '${{ githbu.ref }}' '${{ github.ref_name }}'",
	} {
		root, _ := testutil.ExecutableFixture(t, "shellcheck")
		fixturefiles.Write(t, root, ".github/actionlint.yaml", "tools: {shellcheck: false, ruff: false}\n")
		fixturefiles.Write(t, root, "inner/action.yml", "name: inner\ndescription: test\nruns:\n  using: composite\n  steps:\n    - shell: bash\n      run: |\n        "+script+"\n")
		result := testutil.Composite(t, root, "- uses: actions/checkout@v6\n- uses: ./inner", checking.Options{})
		counts := map[string]int{}
		for _, finding := range result.Diagnostics {
			counts[finding.Rule]++
		}
		if len(result.Diagnostics) != 2 || counts["expression-reference"] != 1 || counts["script-interpolation"] != 1 {
			t.Fatalf("independent script finding lost or metadata error duplicated: %+v", result.Diagnostics)
		}
	}
}
