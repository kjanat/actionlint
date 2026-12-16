package actions_test

import (
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
)

func TestMetadataFindingIsSuppressedByAnIgnoreOfAnyCallingJob(t *testing.T) {
	t.Parallel()
	for _, metadata := range []struct {
		name, source, rule string
		line               int
	}{
		{"declaration", "name: inner\nruns: {using: node24}\n", "syntax-check", 2},
		{"expression", "name: inner\ndescription: test\ninputs:\n  token:\n    description: token\n    default: ${{ secrets.TOKEN }}\nruns: {using: node24, main: index.js}\n", "context-availability", 6},
	} {
		t.Run(metadata.name, func(t *testing.T) {
			t.Parallel()
			root, _ := testutil.ExecutableFixture(t, "shellcheck")
			fixturefiles.Write(t, root, "inner/action.yml", metadata.source)
			fixturefiles.Write(t, root, "inner/index.js", "")
			for _, tc := range []struct {
				name, ignores string
				want          int
			}{
				{"none", "[]", 1},
				{"unmatched job", "[{rule: $RULE, job: missing}]", 1},
				{"unmatched file", "[{rule: $RULE, file: missing.yml}]", 1},
				{"metadata file", "[{rule: $RULE, file: inner/action.yml}]", 0},
				{"other rule", "[{rule: shellcheck, job: a}]", 1},
				{"first", "[{rule: $RULE, job: c}]", 0},
				{"second", "[{rule: $RULE, job: b}]", 0},
				{"first two", "[{rule: $RULE, job: c}, {rule: $RULE, job: b}]", 0},
				{"all", "[{rule: $RULE, job: a}, {rule: $RULE, job: b}, {rule: $RULE, job: c}]", 0},
			} {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					config, err := checking.ConfigurationRules().ParseConfig([]byte("tools: {shellcheck: false, ruff: false}\nignores: " + strings.ReplaceAll(tc.ignores, "$RULE", metadata.rule)))
					if err != nil {
						t.Fatal(err)
					}
					var source strings.Builder
					source.WriteString("on: push\njobs:\n")
					for _, job := range []string{"c", "b", "a"} {
						source.WriteString("  ")
						source.WriteString(job)
						source.WriteString(":\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v6\n      - uses: ./inner\n")
					}
					source.WriteString("permissions: {}\n")
					result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: root}, []workspace.InputFile{{Path: filepath.Join(root, ".github/workflows/ci.yml"), Content: []byte(source.String()), Config: config, Project: workspace.Identity(root)}})
					if err != nil {
						t.Fatal(err)
					}
					if len(result.Diagnostics) != tc.want {
						t.Fatalf("findings: %+v", result.Diagnostics)
					}
					if tc.want == 0 {
						return
					}
					d := result.Diagnostics[0]
					if d.Rule != metadata.rule || d.Path != filepath.Join("inner", "action.yml") || d.Start.Line != metadata.line {
						t.Fatalf("lost metadata position: %+v", d)
					}
				})
			}
		})
	}
}
