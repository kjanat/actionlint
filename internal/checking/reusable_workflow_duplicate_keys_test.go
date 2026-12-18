package checking

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"

	"actionlint.kjanat.dev/v2/internal/checking/scriptanalysis/registry"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
	"actionlint.kjanat.dev/v2/internal/model/calls"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/results/finding"

	"github.com/google/go-cmp/cmp"
)

func TestReusableWorkflowDuplicateKeyMetadataOrder(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, jobs string }{
		{"cache-mode", `  call:
    uses: ./.github/workflows/leaf.yaml
    cache-mode: read
    cache-mode: write
`},
		{"uses", `  call:
    uses: ./.github/workflows/leaf.yaml
    uses: ./.github/workflows/missing.yaml
`},
		{"permissions", `  call:
    uses: ./.github/workflows/leaf.yaml
    permissions: {contents: read}
    permissions: {contents: write}
`},
		{"job", `  call:
    uses: ./.github/workflows/leaf.yaml
  call:
    uses: ./.github/workflows/missing.yaml
`},
		{"job casing", `  call:
    uses: ./.github/workflows/leaf.yaml
  CALL:
    uses: ./.github/workflows/missing.yaml
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			workflows := createWorkflowsDirectory(t, root)
			project := workspace.Identity(root)
			caller := []byte(`on: push
cache-mode: read
permissions: {contents: read}
jobs:
  call:
    uses: ./.github/workflows/callee.yaml
`)
			callee := []byte(`on: workflow_call
cache-mode: read
jobs:
` + tc.jobs)
			leaf := []byte(`on: workflow_call
jobs:
  build:
    runs-on: ubuntu-latest
    steps: [{run: echo ok}]
`)
			for name, source := range map[string][]byte{"caller.yaml": caller, "callee.yaml": callee, "leaf.yaml": leaf} {
				if err := os.WriteFile(filepath.Join(workflows, name), source, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			workflow, errs := parser.ParseWorkflow(callee)
			if len(errs) != 1 || !strings.Contains(errs[0].Message, "is duplicated") {
				t.Fatalf("expected one duplicate key diagnostic, got %v", errs)
			}
			_, ok := definition.FindWorkflowCallEvent(workflow)
			if !ok {
				t.Fatal("workflow_call event missing")
			}
			astCache := newCapturedWorkflowCache(t, project.RootDir(), root, nil)
			seedCapturedWorkflow(t, astCache, filepath.Join(workflowsDirectory, "callee.yaml"), callee)
			fromAST, _, _ := astCache.Lookup("./.github/workflows/callee.yaml")
			fromFile, err := calls.ParseMetadata(callee)
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(fromAST.JobCacheAccess, fromFile.JobCacheAccess); diff != "" {
				t.Fatal(diff)
			}
			if diff := cmp.Diff(fromAST.JobPermissions, fromFile.JobPermissions); diff != "" {
				t.Fatal(diff)
			}
			request := analysisRequest{WorkingDir: root, Checks: testChecks(t, nil, registry.Registrations(registry.ToolSelections{"shellcheck": {Command: ""}}))}

			check := func(errs []*finding.Finding, want int) {
				t.Helper()
				if len(errs) != want {
					t.Fatalf("wanted %d duplicate-key diagnostics, got %v", want, errs)
				}
				for _, err := range errs {
					if err.Rule != "syntax-check" || !strings.Contains(err.Message, "is duplicated") || filepath.Base(err.Path) != "callee.yaml" {
						t.Fatalf("unexpected diagnostic: %v", err)
					}
				}
			}
			for _, order := range [][]string{{"caller.yaml", "callee.yaml"}, {"callee.yaml", "caller.yaml"}} {
				cache := newCapturedWorkflowCache(t, project.RootDir(), root, nil)
				for _, name := range order {
					source, want := caller, 0
					if name == "callee.yaml" {
						source, want = callee, 1
					}
					errs, err := checkWithCaches(t, t.Context(), request, workspace.InputFile{Path: filepath.Join(workflowsDirectory, name), Content: source, Project: project, Config: project.Config()}, nil, nil, cache)
					if err != nil {
						t.Fatal(err)
					}
					check(errs, want)
				}
				if _, _, found := cache.Lookup("./.github/workflows/missing.yaml"); found {
					t.Fatal("discarded duplicate populated missing workflow cache")
				}
				request.Sources = readFixtureSources(t, []string{filepath.Join(workflows, order[0]), filepath.Join(workflows, order[1])}, project, nil)
				errs, err := testFindings(runTestAnalysis(t.Context(), request))
				if err != nil {
					t.Fatal(err)
				}
				index := slices.IndexFunc(errs, func(err *finding.Finding) bool { return filepath.Base(err.Path) == "callee.yaml" })
				if index < 0 {
					t.Fatalf("no duplicate-key diagnostic in the callee: %v", errs)
				}
				check(withoutTheCallerLoadRejection(t, errs, errs[index].Start.Line, errs[index].Start.Column), 1)
			}
		})
	}
}
