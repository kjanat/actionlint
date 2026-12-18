package actions_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
)

func TestCompositeSuggestionPositions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, declaration, token string
		fallback                 bool
	}{
		{"plain", "run: echo ${{ github_repository }}", "github_repository", false},
		{"unicode", "run: echo café ${{ github_repository }}", "github_repository", false},
		{"later-expression", "run: echo ${{ github.ref }} ${{ github_repository }}", "github_repository", false},
		{"literal", "run: |\n        echo before\n        echo ${{ github_repository }}", "github_repository", false},
		{"multiline-plain", "run: echo before\n        ${{ github_repository }}", "github_repository", false},
		{"bare-if", "run: echo ok\n      if: github_repository == 'x'", "github_repository", false},
		{"declared-input", "run: echo ${{ custom_name }}", "custom_name", false},
		{"quoted", `run: "echo ${{ github_repository }}"`, "github_repository", false},
		{"tagged-quoted", `run: !!str "echo ${{ github_repository }}"`, "github_repository", false},
		{"anchored-quoted", `run: &script "echo ${{ github_repository }}"`, "github_repository", false},
		{"tagged-anchored-folded", "run: !!str &script >\n        echo ${{ github_repository }}", "github_repository", false},
		{"escaped", `run: "echo ${{ \u0067ithub_repository }}"`, `\u0067ithub_repository`, false},
		{"single-quoted", `run: 'echo ''hello'' ${{ github_repository }}'`, "github_repository", false},
		{"folded", "run: >\n        echo ${{ github_repository }}", "github_repository", false},
		{"folded-lines", "run: >\n        echo first\n        ${{ github_repository }}", "github_repository", false},
		{"folded-condition", "run: echo ok\n      if: ${{ 'github_repository' }}", "github_repository", true},
	} {
		for _, ending := range []string{"\n", "\r\n"} {
			t.Run(tc.name+ending, func(t *testing.T) {
				t.Parallel()
				root, _ := testutil.ExecutableFixture(t, "shellcheck")
				fixturefiles.Write(t, root, ".github/actionlint.yaml", "tools: {shellcheck: false, ruff: false}\n")
				metadata := "name: inner\ndescription: test\ninputs:\n  custom_name:\n    description: custom\nruns:\n  using: composite\n  steps:\n    - shell: bash\n      " + tc.declaration + "\n"
				fixturefiles.Write(t, root, "inner/action.yml", strings.ReplaceAll(metadata, "\n", ending))
				result := testutil.Composite(t, root, "- uses: actions/checkout@v6\n- uses: ./inner", checking.Options{})
				suggestion := 0
				if tc.name == "later-expression" {
					if len(result.Diagnostics) != 2 || result.Diagnostics[0].Rule != "script-interpolation" || result.Diagnostics[0].Code != "unknown-script-value" || result.Diagnostics[0].Start != (sourcetext.Position{Line: 10, Column: 21}) {
						t.Fatalf("first expression must retain its independent script finding: %+v", result.Diagnostics)
					}
					suggestion = 1
				}
				if strings.Contains(tc.declaration, "&script") {
					if len(result.Diagnostics) != 2 || result.Diagnostics[0].Rule != "syntax-check" || result.Diagnostics[0].Start.Line != 10 || result.Diagnostics[0].Message != `YAML anchors are not supported in action metadata; remove anchor "script"` {
						t.Fatalf("anchored source must report its unsupported syntax alongside the expression suggestion: %+v", result.Diagnostics)
					}
					suggestion = 1
				}
				if len(result.Diagnostics) != suggestion+1 || result.Diagnostics[suggestion].Rule != "expression-reference" || !strings.Contains(result.Diagnostics[suggestion].Message, "did you mean") {
					t.Fatalf("expected one action suggestion: %+v", result.Diagnostics)
				}
				var want sourcetext.Position
				for i, line := range strings.Split(metadata, "\n") {
					if tc.fallback {
						key := "run: "
						if tc.name == "folded-condition" {
							key = "if: "
						}
						if col := strings.Index(line, key); col >= 0 {
							want = sourcetext.Position{Line: i + 1, Column: col + len(key) + 1}
							break
						}
					} else if col := strings.Index(line, tc.token); col >= 0 && !strings.Contains(line, tc.token+":") {
						want = sourcetext.Position{Line: i + 1, Column: utf8.RuneCountInString(line[:col]) + 1}
						break
					}
				}
				if got := result.Diagnostics[suggestion].Start; got != want {
					t.Fatalf("want %+v got %+v: %+v", want, got, result.Diagnostics[suggestion])
				}
			})
		}
	}
}
