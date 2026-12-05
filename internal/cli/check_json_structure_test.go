package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixtureregistry"
	"actionlint.kjanat.dev/v2/internal/integrations/dependencycache"
	"actionlint.kjanat.dev/v2/internal/integrations/gitcommand"
	"actionlint.kjanat.dev/v2/internal/results/outline"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

func TestCheckJSONReportsEntryFilesInvocationsRunStepsAndDiagnosticOwnership(t *testing.T) {
	root := t.TempDir()
	for path, content := range map[string]string{
		".github/workflows/ci.yml": "on: push\npermissions: {}\njobs:\n  build:\n    runs-on: ubuntu-latest\n" +
			"    defaults:\n      run:\n        shell: bash\n        working-directory: app\n    steps:\n      - uses: ./.github/actions/setup\n" +
			"      - run: echo ${{ github.head_ref }}\n      - run: echo ok\n        working-directory: missing\n" +
			"  plain:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo plain\n      - run: echo dynamic\n        shell: ${{ vars.SHELL }}\n",
		".github/actions/setup/action.yml": "name: Setup\ndescription: Set up\nruns:\n  using: composite\n  steps:\n" +
			"    - run: echo ${{ github.head_ref }}\n      shell: sh\n    - uses: ./.github/actions/inner\n",
		".github/actions/inner/action.yml": "name: Inner\ndescription: Inner\nruns:\n  using: composite\n  steps:\n    - run: echo inner\n      shell: bash\n",
		".github/workflows/broken.yml":     "on: push\njobs:\n  x: [\n",
		".github/actionlint.yaml":          "self-hosted-runner:\n  labels: []\n",
		"app/.keep":                        "",
	} {
		file := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(root)
	var out, log bytes.Buffer
	command := Command{Stdout: &out, Stderr: &log, Acquisition: dependencycache.Acquisition{UserCacheDir: t.TempDir()}}
	if output, err := gitcommand.Command(t.Context(), "git", root, "init", "--quiet").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, output)
	}
	status := command.MainContext(t.Context(), []string{"actionlint", "check", "--offline", "--no-tool=shellcheck", "--no-tool=ruff", "--json", "--summary=false"})
	var result report.CheckResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || status != 1 {
		t.Fatalf("status=%d error=%v stderr=%s stdout=%s", status, err, &log, &out)
	}

	workflow, broken := filepath.FromSlash(".github/workflows/ci.yml"), filepath.FromSlash(".github/workflows/broken.yml")
	action, inner := filepath.FromSlash(".github/actions/setup/action.yml"), filepath.FromSlash(".github/actions/inner/action.yml")
	if len(result.Configs) != 1 || filepath.Base(result.Configs[0].File) != "actionlint.yaml" {
		t.Fatalf("configurations = %+v, want the repository configuration", result.Configs)
	}
	configuration := []string{result.Configs[0].File}
	wantFiles := []report.EntryFileAnalysis{
		{Path: inner, Status: report.EntryFileAnalysisComplete, ConfigurationSources: configuration},
		{Path: action, Status: report.EntryFileAnalysisComplete, ConfigurationSources: configuration},
		{Path: broken, Status: report.EntryFileAnalysisIncomplete, ConfigurationSources: configuration},
		{Path: workflow, Status: report.EntryFileAnalysisComplete, ConfigurationSources: configuration},
	}
	if !reflect.DeepEqual(result.Files, wantFiles) {
		t.Errorf("files = %+v, want %+v", result.Files, wantFiles)
	}

	if len(result.Invocations) != 3 {
		t.Fatalf("invocations = %+v, want three calls", result.Invocations)
	}
	actionCallsInner, workflowCallsAction, workflowCallsInner := result.Invocations[0].ID, result.Invocations[1].ID, result.Invocations[2].ID
	for _, id := range []string{string(actionCallsInner), string(workflowCallsAction), string(workflowCallsInner)} {
		if len(id) != 64 {
			t.Fatalf("invocation identifier %q is not a SHA-256 digest", id)
		}
	}
	innerCallSite := report.SourceLocation{Path: action, Address: "runs.steps[1]", Start: &sourcetext.Position{Line: 8, Column: 7}}
	innerTarget := &report.SourceLocation{Path: inner, Address: "$"}
	wantInvocations := []report.ActionInvocation{
		{Entry: action, ID: actionCallsInner, Site: innerCallSite, Uses: "./.github/actions/inner", Outcome: "expanded", Target: innerTarget},
		{
			Entry: workflow, ID: workflowCallsAction,
			Site: report.SourceLocation{Path: workflow, Address: `jobs["build"].steps[0]`, Start: &sourcetext.Position{Line: 11, Column: 9}},
			Uses: "./.github/actions/setup", Outcome: "expanded", Target: &report.SourceLocation{Path: action, Address: "$"},
		},
		{Entry: workflow, ID: workflowCallsInner, Parent: workflowCallsAction, Site: innerCallSite, Uses: "./.github/actions/inner", Outcome: "expanded", Target: innerTarget},
	}
	if !reflect.DeepEqual(result.Invocations, wantInvocations) {
		got, _ := json.Marshal(result.Invocations)
		want, _ := json.Marshal(wantInvocations)
		t.Errorf("invocations = %s\nwant %s", got, want)
	}

	actionStep := report.SourceLocation{Path: action, Address: "runs.steps[0]", Start: &sourcetext.Position{Line: 6, Column: 7}}
	innerStep := report.SourceLocation{Path: inner, Address: "runs.steps[0]", Start: &sourcetext.Position{Line: 6, Column: 7}}
	workflowStep := func(address string, line int) report.SourceLocation {
		return report.SourceLocation{Path: workflow, Address: address, Start: &sourcetext.Position{Line: line, Column: 9}}
	}
	wantRunSteps := []report.RunStepExecution{
		{Entry: inner, Step: innerStep, Shell: "bash", WorkingDirectory: "."},
		{Entry: action, Step: actionStep, Shell: "sh", WorkingDirectory: "."},
		{Entry: action, Invocation: actionCallsInner, Step: innerStep, Shell: "bash", WorkingDirectory: "."},
		{Entry: workflow, Invocation: workflowCallsAction, Step: actionStep, Shell: "sh", WorkingDirectory: "."},
		{Entry: workflow, Invocation: workflowCallsInner, Step: innerStep, Shell: "bash", WorkingDirectory: "."},
		{Entry: workflow, Step: workflowStep(`jobs["build"].steps[1]`, 12), Shell: "bash", WorkingDirectory: "app"},
		{Entry: workflow, Step: workflowStep(`jobs["build"].steps[2]`, 13), Shell: "bash"},
		{Entry: workflow, Step: workflowStep(`jobs["plain"].steps[0]`, 18), Shell: "bash", ImplicitShell: true, WorkingDirectory: "."},
		{Entry: workflow, Step: workflowStep(`jobs["plain"].steps[1]`, 19), WorkingDirectory: "."},
	}
	if !reflect.DeepEqual(result.RunSteps, wantRunSteps) {
		got, _ := json.Marshal(result.RunSteps)
		want, _ := json.Marshal(wantRunSteps)
		t.Errorf("run steps = %s\nwant %s", got, want)
	}

	countsByDocument := map[string][]int{}
	for _, document := range result.Documents {
		var counts []int
		switch document := document.(type) {
		case outline.WorkflowOutline:
			counts = append(counts, document.DiagnosticCount)
			for _, job := range document.Jobs {
				counts = append(counts, job.DiagnosticCount)
				for _, step := range job.Steps {
					counts = append(counts, step.DiagnosticCount)
				}
			}
		case outline.Action:
			counts = append(counts, document.DiagnosticCount)
			if runs, composite := document.Runs.(outline.CompositeRuns); composite {
				for _, step := range runs.Steps {
					counts = append(counts, step.DiagnosticCount)
				}
			}
		}
		countsByDocument[document.DocumentPath()] = counts
	}
	wantCounts := map[string][]int{inner: {0, 0}, action: {1, 1, 0}, broken: {1}, workflow: {2, 1, 0, 1, 0, 1, 0, 1}}
	if !reflect.DeepEqual(countsByDocument, wantCounts) {
		t.Errorf("document, job and step diagnostic counts = %v, want %v", countsByDocument, wantCounts)
	}
}

func TestFailedCheckJSONKeepsEntryFilesInvocationsAndDiagnosticCounts(t *testing.T) {
	t.Parallel()
	registry := fixtureregistry.NewPluginRegistry(t)
	registry.SetOffline(true)
	acquisition := dependencycache.Acquisition{UserCacheDir: registry.UserCacheDir(), Connections: registry.Connections()}
	input := "on: push\npermissions: {}\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: example/action@" + strings.Repeat("a", 40) + "\n"
	status, out, log := runOfflineCommand(t, acquisition, input, "cache", "warm", "--no-tool=shellcheck", "--no-tool=ruff", "--no-config", "--json", "-")
	var result report.CheckResult
	if err := json.Unmarshal([]byte(log), &result); err != nil || status != 3 || result.Status != "failure" {
		t.Fatalf("status=%d error=%v stdout=%s stderr=%s", status, err, out, log)
	}
	wantFiles := []report.EntryFileAnalysis{{Path: "<stdin>", Status: report.EntryFileAnalysisComplete}}
	if !reflect.DeepEqual(result.Files, wantFiles) {
		t.Errorf("files = %+v, want %+v", result.Files, wantFiles)
	}
	if len(result.Invocations) != 1 || result.Invocations[0].Outcome != "unavailable" || result.Invocations[0].Site.Address != `jobs["build"].steps[0]` {
		t.Errorf("invocations = %+v, want the unavailable action call", result.Invocations)
	}
	if len(result.Documents) != 1 {
		t.Fatalf("documents = %+v", result.Documents)
	}
	workflow, isWorkflow := result.Documents[0].(outline.WorkflowOutline)
	if !isWorkflow || workflow.DiagnosticCount != len(result.Diagnostics) {
		t.Errorf("document = %+v, want diagnostic_count %d", result.Documents[0], len(result.Diagnostics))
	}
}
