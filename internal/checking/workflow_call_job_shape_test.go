package checking

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking/scriptanalysis/registry"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
	"actionlint.kjanat.dev/v2/internal/model/calls"
	"actionlint.kjanat.dev/v2/internal/results/finding"

	"github.com/google/go-cmp/cmp"
)

func TestWorkflowCallMixedJobMetadataOrder(t *testing.T) {
	t.Parallel()
	for _, field := range []struct{ key, value string }{
		{"runs-on", "ubuntu-latest"},
		{"steps", "[{run: echo ok}]"},
		{"environment", "production"},
		{"outputs", "{result: value}"},
		{"env", "{FLAG: value}"},
		{"defaults", "{run: {shell: bash}}"},
		{"timeout-minutes", "10"},
		{"continue-on-error", "false"},
		{"container", "ubuntu:latest"},
		{"services", "{redis: {image: redis:latest}}"},
		{"snapshot", "{image-name: test-image}"},
		{"cancel-timeout-minutes", "5"},
	} {
		for _, leaf := range []struct{ name, source string }{
			{"missing", ""},
			{"malformed", "on: ["},
			{"cache mismatch", `on: workflow_call
cache-mode: write
jobs:
  build:
    runs-on: ubuntu-latest
    steps: [{run: echo ok}]
permissions: {}
`},
		} {
			t.Run(field.key+"/"+leaf.name, func(t *testing.T) {
				t.Parallel()
				root := t.TempDir()
				workflows := createWorkflowsDirectory(t, root)
				caller := []byte(`on: push
cache-mode: read
jobs:
  call:
    uses: $/.github/workflows/callee.yaml
permissions: {}
`)
				callee := []byte(`on: workflow_call
jobs:
  mixed:
    uses: $/.github/workflows/leaf.yaml
    ` + field.key + ": " + field.value + "\n")
				for name, source := range map[string][]byte{"caller.yaml": caller, "callee.yaml": callee} {
					if err := os.WriteFile(filepath.Join(workflows, name), source, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if leaf.source != "" {
					if err := os.WriteFile(filepath.Join(workflows, "leaf.yaml"), []byte(leaf.source), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				project := workspace.Identity(root)
				request := analysisRequest{WorkingDir: root, Checks: testChecks(t, nil, registry.Registrations(registry.ToolSelections{"shellcheck": {Command: ""}}))}
				var err error

				check := func(diagnostics []*finding.Finding, includeCallee bool) {
					t.Helper()
					if !includeCallee {
						if len(diagnostics) != 0 {
							t.Fatalf("invalid job created a caller diagnostic: %v", diagnostics)
						}
						return
					}
					if len(diagnostics) != 1 || diagnostics[0].Rule != "syntax-check" || diagnostics[0].Start.Line != 5 || filepath.Base(diagnostics[0].Path) != "callee.yaml" || !strings.Contains(diagnostics[0].Message, fmt.Sprintf("%q is not available", field.key)) {
						t.Fatalf("expected only the mixed-job syntax error: %v", diagnostics)
					}
				}
				for _, order := range [][]string{{"caller.yaml", "callee.yaml"}, {"callee.yaml", "caller.yaml"}} {
					cache := newCapturedWorkflowCache(t, project.RootDir(), root, nil)
					for range 2 {
						for _, name := range order {
							source := caller
							if name == "callee.yaml" {
								source = callee
							}
							diagnostics, err := checkWithCaches(t, t.Context(), request, workspace.InputFile{Path: filepath.Join(workflowsDirectory, name), Content: source, Project: project, Config: project.Config()}, nil, nil, cache)
							if err != nil {
								t.Fatal(err)
							}
							check(diagnostics, name == "callee.yaml")
						}
					}
					if _, _, found := cache.Lookup("./.github/workflows/leaf.yaml"); found {
						t.Fatal("invalid job populated leaf cache")
					}
					request.Sources = readFixtureSources(t, []string{filepath.Join(workflows, order[0]), filepath.Join(workflows, order[1])}, project, nil)
					diagnostics, err := testFindings(runTestAnalysis(t.Context(), request))
					if err != nil {
						t.Fatal(err)
					}
					check(withoutTheCallerLoadRejection(t, diagnostics, 5, 5), true)
				}
				cache := newCapturedWorkflowCache(t, project.RootDir(), root, nil)
				seedCapturedWorkflow(t, cache, filepath.Join(workflowsDirectory, "callee.yaml"), callee)
				fromAST, _, _ := cache.Lookup("./.github/workflows/callee.yaml")
				fromFile, err := calls.ParseMetadata(callee)
				if err != nil {
					t.Fatal(err)
				}
				if diff := cmp.Diff(fromAST.JobCacheAccess, fromFile.JobCacheAccess); diff != "" {
					t.Fatal(diff)
				}
			})
		}
	}
}
