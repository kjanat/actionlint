package checking

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking/scriptanalysis/registry"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
	"actionlint.kjanat.dev/v2/internal/results/finding"
)

func TestWorkflowCallMetadataFailureSpelling(t *testing.T) {
	t.Parallel()
	for _, malformed := range []bool{false, true} {
		for _, prefix := range []string{"./", "$/", "$//"} {
			t.Run(fmt.Sprintf("malformed=%v/prefix=%s", malformed, prefix), func(t *testing.T) {
				t.Parallel()
				root := t.TempDir()
				workflows := createWorkflowsDirectory(t, root)
				if malformed {
					if err := os.WriteFile(filepath.Join(workflows, "broken.yaml"), []byte("on: ["), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				proj := workspace.Identity(root)
				cache := newCapturedWorkflowCache(t, proj.RootDir(), root, nil)
				request := analysisRequest{WorkingDir: root}
				var err error

				uses := prefix + ".github/workflows/broken.yaml"
				source := []byte(`on: push
jobs:
  call:
    uses: ` + uses + `
    with: {arg: '${{ github.ref }}'}
  consumer:
    needs: call
    runs-on: ubuntu-latest
    steps:
      - run: printf '%s\n' "$RESULT"
        env: {RESULT: '${{ needs.call.outputs.result }}'}
permissions: {}
`)
				for _, pass := range []string{"cold cache", "warm cache"} {
					errs, err := checkWithCaches(t, t.Context(), request, workspace.InputFile{Path: filepath.Join(workflowsDirectory, "caller.yaml"), Content: source, Project: proj, Config: proj.Config()}, nil, nil, cache)
					if err != nil {
						t.Fatal(err)
					}
					if len(errs) != 1 || errs[0].Rule != "workflow-call" || errs[0].Start.Line != 4 || errs[0].Start.Column != 11 {
						t.Fatalf("%s: want one failure at the uses value, got %v", pass, errs)
					}
					if !strings.Contains(errs[0].Message, fmt.Sprintf("%q", uses)) {
						t.Fatalf("%s: original reference lost: %v", pass, errs)
					}
				}
				request.Sources = []workspace.InputFile{{Path: "caller.yaml", InputPath: "caller.yaml", Content: source, Project: proj, Config: proj.Config()}}
				errs, err := testFindings(runTestAnalysis(t.Context(), request))
				if err != nil {
					t.Fatal(err)
				}
				if len(errs) != 1 || errs[0].Start.Line != 4 || errs[0].Start.Column != 11 || !strings.Contains(errs[0].Message, fmt.Sprintf("%q", uses)) {
					t.Fatalf("Lint: want one failure using the source reference, got %v", errs)
				}
				// Rendering a caller's spelling must not alter the cached error.
				_, err = cache.LoadWorkflowMetadata(t.Context(), "./.github/workflows/broken.yaml")
				if err == nil || !strings.Contains(err.Error(), `"./.github/workflows/broken.yaml"`) {
					t.Fatalf("cache no longer retains its lookup failure: %v", err)
				}
			})
		}
	}
}

func TestWorkflowCallInvalidJobKeyDiagnostics(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, key, value, leaf string
	}{
		{"cache mode", "CACHE-MODE", "write", ""},
		{"permissions", "PERMISSIONS", "{contents: write}", ""},
		{"missing unintended callee", "USES", "./.github/workflows/leaf.yaml", ""},
		{"malformed unintended callee", "USES", "./.github/workflows/leaf.yaml", "on: ["},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			workflows := createWorkflowsDirectory(t, root)
			caller := []byte(`on: push
cache-mode: read
permissions: {contents: read}
jobs:
  call:
    uses: ./.github/workflows/callee.yaml
`)
			callee := []byte(`on: workflow_call
jobs:
  build:
    ` + tc.key + ": " + tc.value + `
    runs-on: ubuntu-latest
    steps:
      - run: echo ok
`)
			for name, source := range map[string][]byte{"caller.yaml": caller, "callee.yaml": callee} {
				if err := os.WriteFile(filepath.Join(workflows, name), source, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.leaf != "" {
				if err := os.WriteFile(filepath.Join(workflows, "leaf.yaml"), []byte(tc.leaf), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			project := workspace.Identity(root)
			request := analysisRequest{WorkingDir: root, Checks: testChecks(t, nil, registry.Registrations(registry.ToolSelections{"shellcheck": {Command: ""}}))}

			checkDiagnostics := func(diagnostics []*finding.Finding, includeCallee bool) {
				t.Helper()
				if !includeCallee {
					if len(diagnostics) != 0 {
						t.Fatalf("invalid callee key affected caller: %v", diagnostics)
					}
					return
				}
				if len(diagnostics) != 1 || diagnostics[0].Rule != "syntax-check" || diagnostics[0].Start.Line != 4 || diagnostics[0].Start.Column != 5 || filepath.Base(diagnostics[0].Path) != "callee.yaml" || !strings.Contains(diagnostics[0].Message, fmt.Sprintf("unexpected key %q", tc.key)) {
					t.Fatalf("expected only the invalid key at callee.yaml:4:5, got %v", diagnostics)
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
						checkDiagnostics(diagnostics, name == "callee.yaml")
					}
				}
				paths := []string{filepath.Join(workflows, order[0]), filepath.Join(workflows, order[1])}
				request.Sources = readFixtureSources(t, paths, project, nil)
				diagnostics, err := testFindings(runTestAnalysis(t.Context(), request))
				if err != nil {
					t.Fatal(err)
				}
				checkDiagnostics(withoutTheCallerLoadRejection(t, diagnostics, 4, 5), true)
			}
		})
	}
}

// withoutTheCallerLoadRejection checks the one finding at the caller for a callee that GitHub
// rejects at load because of its defect at line:column, and returns the other findings.
func withoutTheCallerLoadRejection(t *testing.T, diagnostics []*finding.Finding, line, column int) []*finding.Finding {
	t.Helper()
	var rest, rejections []*finding.Finding
	for _, diagnostic := range diagnostics {
		if diagnostic.Rule == "workflow-call" && filepath.Base(diagnostic.Path) == "caller.yaml" && strings.Contains(diagnostic.Message, "has an error that GitHub rejects at load") {
			rejections = append(rejections, diagnostic)
			continue
		}
		rest = append(rest, diagnostic)
	}
	if len(rejections) != 1 || !strings.Contains(rejections[0].Message, fmt.Sprintf("line:%d, column:%d:", line, column)) {
		t.Fatalf("want one load rejection at the caller for the callee defect at %d:%d, got %v", line, column, rejections)
	}
	return rest
}
