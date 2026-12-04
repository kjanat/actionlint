package actions_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

func TestUnencodedWorkflowCommandValueCompositeSteps(t *testing.T) {
	t.Parallel()
	const rules = "lint: {rules: {preset: none, security: {unencoded-workflow-command-value: on}}}"
	for _, tc := range []struct {
		name, script string
		want         int
	}{
		{"pull request title", `echo "::warning::The requested version '${VERSION}' is not the latest release"`, 1},
		{"encoded", "VERSION=\"${VERSION//$'\\n'/%0A}\"\n        echo \"::warning::${VERSION}\"", 0},
	} {
		for _, called := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/called=%v", tc.name, called), func(t *testing.T) {
				t.Parallel()
				root, _ := testutil.ExecutableFixture(t)
				configPath := fixturefiles.Write(t, root, ".github/actionlint.yaml", rules+"\n")
				action := "name: Setup pandoc\ndescription: Install pandoc\nruns:\n  using: composite\n  steps:\n    - shell: bash\n      env:\n        VERSION: ${{ github.event.pull_request.title }}\n      run: |\n        " + tc.script + "\n"
				var result *report.Analysis
				if called {
					fixturefiles.Write(t, root, "inner/action.yml", action)
					result = testutil.Composite(t, root, "- uses: ./inner", checking.Options{ConfigFile: configPath})
				} else {
					config, err := checking.ConfigurationRules().ParseConfig([]byte(rules))
					if err != nil {
						t.Fatal(err)
					}
					result, err = checking.Analyze(t.Context(), checking.Options{WorkingDir: root}, []workspace.InputFile{{Path: "action.yml", Content: []byte(action), Config: config}})
					if err != nil {
						t.Fatal(err)
					}
				}
				var found []results.Diagnostic
				for _, d := range result.Diagnostics {
					if d.Rule == "unencoded-workflow-command-value" {
						found = append(found, d.Diagnostic)
					}
				}
				if len(found) != tc.want {
					t.Fatalf("got %+v, want %d (all %+v)", found, tc.want, result.Diagnostics)
				}
				for _, d := range found {
					if d.Start.Line != 10 || d.Start.Column != 49 || d.End.Column != 59 || !strings.HasSuffix(filepath.ToSlash(d.Path), "action.yml") {
						t.Fatalf("wrong declaring source or range: %+v", d)
					}
				}
			})
		}
	}
}
