package workflow_test

import (
	"path/filepath"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/model/applicability"
	"actionlint.kjanat.dev/v2/internal/results"
)

const onlyWorkspaceRelativeUses = "tools: {shellcheck: false, ruff: false}\nlint: {rules: {preset: none, correctness: {workspace-relative-uses: on}}}\n"

func TestWorkspaceRelativeUsesSelection(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, config, comment, severity string
	}{
		{"default", "", "", "info"},
		{"warn", "lint: {rules: {correctness: {workspace-relative-uses: warn}}}", "", "warning"},
		{"off", "lint: {rules: {correctness: {workspace-relative-uses: off}}}", "", ""},
		{"disabled", "lint: {rules: {disable: [workspace-relative-uses]}}", "", ""},
		{"suppressed by rule", "", " # ignore[workspace-relative-uses]", ""},
		{"suppressed by code", "", " # ignore[workspace-relative-uses/workspace-path-without-a-known-checkout]", ""},
		{"mapped by local-actions", "local-actions: {./local: ./source}", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := "on: push\npermissions: {}\njobs:\n  test:\n    runs-on: self-hosted\n    timeout-minutes: 5\n    steps:\n      - uses: ./local" + tc.comment + "\n"
			var found []results.Diagnostic
			for _, finding := range testutil.WorkflowDiagnostics(t, source, "tools: {shellcheck: false, ruff: false}\n"+tc.config) {
				if finding.Rule == "workspace-relative-uses" {
					found = append(found, finding)
				}
			}
			if tc.severity == "" {
				if len(found) != 0 {
					t.Fatalf("findings: %+v", found)
				}
				return
			}
			if len(found) != 1 || string(found[0].Severity) != tc.severity || found[0].Code != "workspace-path-without-a-known-checkout" || found[0].Start.Line != 8 || found[0].Start.Column != 15 {
				t.Fatalf("findings: %+v", found)
			}
			if fixes := found[0].Fixes; len(fixes) != 1 || fixes[0].Applicability != applicability.Suggested || len(fixes[0].Edits) != 1 || fixes[0].Edits[0].Replacement != "$" {
				t.Fatalf("fixes: %+v", found[0].Fixes)
			}
		})
	}
}

func TestWorkspaceRelativeUsesInALocalCompositeAction(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, inner string
		want        int
	}{
		{"workspace path", "./inner", 1},
		{"self-repository path", "$/inner", 0},
		{"suppressed workspace path", "./inner # ignore[workspace-relative-uses]", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, _ := testutil.ExecutableFixture(t, "shellcheck")
			fixturefiles.Write(t, root, ".github/actionlint.yaml", onlyWorkspaceRelativeUses)
			fixturefiles.Write(t, root, "inner/action.yml", "name: inner\ndescription: test\nruns:\n  using: composite\n  steps:\n    - run: echo ok\n      shell: bash\n")
			fixturefiles.Write(t, root, "outer/action.yml", "name: outer\ndescription: test\nruns:\n  using: composite\n  steps:\n    - uses: "+tc.inner+"\n")
			result := testutil.Composite(t, root, "- uses: ./outer\n- uses: actions/checkout@v6\n- uses: ./outer", checking.Options{})
			if len(result.Diagnostics) != tc.want {
				t.Fatalf("findings: %+v", result.Diagnostics)
			}
			for _, finding := range result.Diagnostics {
				if finding.Rule != "workspace-relative-uses" || finding.Code != "workspace-path-without-a-known-checkout" || finding.Severity != "warning" ||
					filepath.ToSlash(finding.Path) != "outer/action.yml" || finding.Start.Line != 6 || finding.Start.Column != 13 ||
					finding.Help != `write "$/inner" to run the action from the repository of this action at the same revision` {
					t.Fatalf("finding: %+v", finding)
				}
			}
		})
	}
}
