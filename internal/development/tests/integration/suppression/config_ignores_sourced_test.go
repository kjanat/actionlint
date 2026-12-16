package suppression_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/checking/scriptanalysis/registry"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/integrations/hostprocess"
	"actionlint.kjanat.dev/v2/internal/results"
)

func TestReusableIgnoreSourcedFile(t *testing.T) {
	t.Parallel()
	command := testutil.RequireTool(t, "shellcheck")
	for _, composite := range []bool{false, true} {
		for _, tc := range []struct {
			selector                string
			workflow, withComposite []string
		}{
			{"file: scripts/check.sh", nil, nil},
			{"file: scripts/check.sh, step: lint", nil, nil},
			{"file: scripts/check.sh, step: other", []string{"shellcheck", "unused-suppression"}, []string{"shellcheck"}},
			{"file: scripts/other.sh", []string{"shellcheck", "unused-suppression"}, []string{"shellcheck"}},
			{"file: '.github/workflows/**'", []string{"shellcheck", "unused-suppression"}, []string{"shellcheck", "unused-suppression"}},
			{"file: local/action.yml", []string{"shellcheck", "unused-suppression"}, []string{"shellcheck"}},
		} {
			t.Run(fmt.Sprintf("composite=%t/%s", composite, tc.selector), func(t *testing.T) {
				t.Parallel()
				root, _ := testutil.ExecutableFixture(t, "shellcheck")
				fixturefiles.Write(t, root, ".github/actionlint.yaml", "tools: {shellcheck: true}\nignores: [{rule: shellcheck, "+tc.selector+"}]\n")
				fixturefiles.Write(t, root, "scripts/check.sh", "echo $VALUE\n")
				steps := "- run: . ./scripts/check.sh\n  id: lint\n  shell: bash\n  working-directory: ."
				if composite {
					fixturefiles.Write(t, root, "local/action.yml", "name: local\ndescription: test\nruns:\n  using: composite\n  steps:\n    "+strings.ReplaceAll(steps, "\n", "\n    ")+"\n")
					steps = "- uses: actions/checkout@v6\n- uses: ./local"
				}
				result := testutil.Composite(t, root, steps, checking.Options{Tools: registry.Registrations(registry.ToolSelections{"shellcheck": {Command: command, Process: &hostprocess.CommandOptions{Arguments: []string{"--check-sourced"}}}})})
				want := tc.workflow
				if composite {
					want = tc.withComposite
				}
				if got := diagnosticRules(result.Diagnostics); !slices.Equal(got, want) {
					t.Fatalf("got %v, want %v: %+v", got, want, result.Diagnostics)
				}
			})
		}
	}
}

func diagnosticRules(diagnostics []results.PublishedDiagnostic) []string {
	rules := make([]string, len(diagnostics))
	for i, diagnostic := range diagnostics {
		rules[i] = diagnostic.Rule
	}
	return rules
}
