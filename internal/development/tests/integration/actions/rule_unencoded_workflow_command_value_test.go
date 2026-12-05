package actions_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

func TestUnencodedWorkflowCommandValueCompositeSteps(t *testing.T) {
	t.Parallel()
	const rules = "lint: {rules: {preset: none, security: {unencoded-workflow-command-value: on}}}"
	for _, tc := range []struct {
		name, script string
		want         []string
	}{
		{"pull request title", `echo "::warning::The requested version '${VERSION}' is not the latest release"`, []string{"10:49-10:59"}},
		{"line feed encoded", "VERSION=\"${VERSION//$'\\n'/%0A}\"\n        echo \"::warning::${VERSION}\"", []string{"11:26-11:36"}},
		{"line breaks encoded", "VERSION=\"${VERSION//[$'\\r\\n']/ }\"\n        echo \"::warning::${VERSION}\"", nil},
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
				var found []string
				for _, d := range result.Diagnostics {
					if d.Rule != "unencoded-workflow-command-value" {
						continue
					}
					if !strings.HasSuffix(filepath.ToSlash(d.Path), "action.yml") {
						t.Fatalf("wrong declaring source: %+v", d)
					}
					found = append(found, fmt.Sprintf("%d:%d-%d:%d", d.Start.Line, d.Start.Column, d.End.Line, d.End.Column))
				}
				if !slices.Equal(found, tc.want) {
					t.Fatalf("got %q, want %q (all %+v)", found, tc.want, result.Diagnostics)
				}
			})
		}
	}
}

func TestUnencodedWorkflowCommandValueCompositeReviewFixture(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(filepath.Join("internal", "development", "tests", "integration", "actions", "testdata", "unencoded-workflow-command-value", "action.yml"))
	if err != nil {
		t.Fatal(err)
	}
	config, err := checking.ConfigurationRules().ParseConfig([]byte("lint: {rules: {preset: none, security: {unencoded-workflow-command-value: on}}}"))
	if err != nil {
		t.Fatal(err)
	}
	result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: t.TempDir()}, []workspace.InputFile{{Path: "action.yml", Content: content, Config: config}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, d := range result.Diagnostics {
		got = append(got, fmt.Sprintf("%s %d:%d-%d:%d", d.Rule, d.Start.Line, d.Start.Column, d.End.Line, d.End.Column))
	}
	want := []string{"unencoded-workflow-command-value 14:25-14:33", "unencoded-workflow-command-value 15:32-15:40"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}
