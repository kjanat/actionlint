package checking_test

import (
	"os"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/checking/scriptanalysis/registry"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
	"actionlint.kjanat.dev/v2/internal/integrations/hostprocess"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

func TestConfiguredIgnoreRepositoryScanError(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeGitRepository(t, root)
	entry := writeFixture(t, root, ".github/workflows/ci.yaml", goodWorkflow)
	writeFixture(t, root, ".github/actionlint.yaml", "ignores: [{rule: script-interpolation, job: absent}]\n")
	writeFixture(t, root, ".git/index", strings.Repeat("broken index ", 12))
	result, err := checking.Check(t.Context(), checking.Options{WorkingDir: root}, checkrequest.Request{Kind: checkrequest.Files, Paths: []string{entry}})
	if err != nil || result == nil || result.FileCount != 1 {
		t.Fatalf("explicit workflow did not run: %+v, %v", result, err)
	}
	if !slices.ContainsFunc(result.IncompleteChecks, func(check report.IncompleteCheck) bool {
		return check.Rule == "unused-suppression" && strings.Contains(check.Reason, "could not list files for configured ignores")
	}) || slices.ContainsFunc(result.Diagnostics, func(d results.PublishedDiagnostic) bool { return d.Rule == "unused-suppression" }) {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestConfiguredIgnoreNoticeSurvivesUnrelatedExecutionFailure(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeGitRepository(t, root)
	success := writeFixture(t, root, ".github/workflows/success.yaml", strings.Replace(goodWorkflow, "      - run: echo ok", "      - run: Write-Host ok\n        shell: pwsh", 1))
	failure := writeFixture(t, root, ".github/workflows/failure.yaml", strings.Replace(goodWorkflow, "      - run: echo ok", "      - run: echo FAIL_ANALYZER\n        shell: bash", 1))
	writeFixture(t, root, ".github/actionlint.yaml", `ignores:
  - rule: expression-reference
    file: .github/workflows/success.yaml
  - rule: expression-reference
    file: .github/workflows/failure.yaml
`)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tools := registry.Registrations(registry.ToolSelections{"shellcheck": {Process: &hostprocess.CommandOptions{
		Executable: &executable, Arguments: []string{"-test.run=^TestAnalysisPartialAnalyzerHelper$", "--", "shellcheck"},
	}}})
	result, err := checking.Check(t.Context(), checking.Options{WorkingDir: root, Tools: tools},
		checkrequest.Request{Kind: checkrequest.Files, Paths: []string{success, failure}})
	if err == nil || !strings.Contains(err.Error(), "exited with status 2") || result == nil {
		t.Fatalf("expected partial result with analyzer exit: %+v, %v", result, err)
	}
	var lines []int
	for _, d := range result.Diagnostics {
		if d.Rule == "unused-suppression" {
			lines = append(lines, d.Start.Line)
		}
	}
	if !slices.Equal(lines, []int{2}) {
		t.Fatalf("unused notices at lines %v, want notice for successful workflow, diagnostics: %+v", lines, result.Diagnostics)
	}
}
