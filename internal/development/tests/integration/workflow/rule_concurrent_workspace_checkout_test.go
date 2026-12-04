package workflow_test

import (
	"fmt"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/results"
)

func TestConcurrentWorkspaceCheckoutSelectionAndSuppression(t *testing.T) {
	t.Parallel()
	const workflow = "on: push\npermissions: {}\njobs:\n  build:\n    timeout-minutes: 5\n    runs-on: ubuntu-latest\n    steps:\n      - parallel:\n          - uses: actions/checkout@v6%s\n          - uses: actions/checkout@v6\n            with: { repository: octo-org/wiki, path: wiki }\n"
	for _, tc := range []struct {
		name, config, comment, severity string
		strict                          bool
	}{
		{"default", "", "", "", false},
		{"strict", "", "", "", true},
		{"enabled", "lint: {rules: {suspicious: {concurrent-workspace-checkout: on}}}", "", "warning", false},
		{"experimental", "lint: {experimental: true}", "", "warning", false},
		{"configured error", "lint: {rules: {suspicious: {concurrent-workspace-checkout: error}}}", "", "error", false},
		{"suppressed", "lint: {rules: {suspicious: {concurrent-workspace-checkout: on}}}", " # ignore[concurrent-workspace-checkout]", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			findings := slices.DeleteFunc(
				testutil.WorkflowDiagnosticsWithOptions(t, fmt.Sprintf(workflow, tc.comment), tc.config, checking.Options{Presets: configuration.Presets{Strict: tc.strict}}),
				func(finding results.Diagnostic) bool { return finding.Rule == "unpinned-reference" },
			)
			if tc.severity == "" {
				if len(findings) != 0 {
					t.Fatalf("unexpected findings: %+v", findings)
				}
				return
			}
			if len(findings) != 1 || findings[0].Rule != "concurrent-workspace-checkout" || string(findings[0].Severity) != tc.severity || findings[0].Start.Line != 9 || findings[0].Start.Column != 19 {
				t.Fatalf("unexpected findings: %+v", findings)
			}
		})
	}
}
