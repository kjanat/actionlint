package checking

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"

	"actionlint.kjanat.dev/v2/internal/checking/scriptanalysis/registry"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
	"actionlint.kjanat.dev/v2/internal/model/calls"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/results/finding"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

func TestReusableWorkflowDuplicateRootCacheModeMetadataOrder(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		key, first, second, leaf string
		wantMismatch             bool
	}{
		{"cache-mode", "read", "write", "read", false},
		{"cache-mode", "write", "read", "read", true},
		{"cache-mode", "read", "write", "write", true},
		{"!!str cache-mode", "read", "write", "read", false},
		{"!!str cache-mode", "write", "read", "read", true},
		{"!!str cache-mode", "read", "write", "write", true},
		{`!!str "cache-mode"`, "read", "write", "read", false},
		{`!!str "cache-mode"`, "write", "read", "read", true},
		{`!!str "cache-mode"`, "read", "write", "write", true},
	} {
		t.Run(fmt.Sprintf("%s/%s/%s/leaf=%s", tc.key, tc.first, tc.second, tc.leaf), func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			workflows := createWorkflowsDirectory(t, root)
			project := workspace.Identity(root)
			caller := []byte(`on: push
cache-mode: read
jobs:
  call:
    uses: $/.github/workflows/callee.yaml
permissions: {}
`)
			callee := fmt.Appendf(nil, `on: workflow_call
%s: %s
cache-mode: %s
jobs:
  nested:
    uses: $/.github/workflows/leaf.yaml
permissions: {}
`, tc.key, tc.first, tc.second)
			leaf := fmt.Appendf(nil, `on: workflow_call
cache-mode: %s
jobs:
  build:
    runs-on: ubuntu-latest
    steps: [{run: echo ok}]
permissions: {}
`, tc.leaf)
			for name, source := range map[string][]byte{"caller.yaml": caller, "callee.yaml": callee, "leaf.yaml": leaf} {
				if err := os.WriteFile(filepath.Join(workflows, name), source, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			workflow, diagnostics := parser.ParseWorkflow(callee)
			if len(diagnostics) != 1 || diagnostics[0].Kind != "syntax-check" || diagnostics[0].Position.Line != 3 || !strings.Contains(diagnostics[0].Message, `key "cache-mode" is duplicated`) {
				t.Fatalf("expected the duplicate root declaration diagnostic, got %v", diagnostics)
			}
			_, ok := definition.FindWorkflowCallEvent(workflow)
			if !ok {
				t.Fatal("workflow_call event missing")
			}
			request := analysisRequest{WorkingDir: root, Checks: testChecks(t, nil, registry.Registrations(registry.ToolSelections{"shellcheck": {Command: ""}}))}

			var previousMetadata *calls.Metadata
			var previousDiagnostics []*finding.Finding
			for _, fromAST := range []bool{false, true} {
				cache := newCapturedWorkflowCache(t, project.RootDir(), root, nil)
				if fromAST {
					seedCapturedWorkflow(t, cache, filepath.Join(workflowsDirectory, "callee.yaml"), callee)
				}
				metadata, err := cache.LoadWorkflowMetadata(t.Context(), "./.github/workflows/callee.yaml")
				if err != nil {
					t.Fatalf("AST=%v: duplicate root declaration prevented metadata extraction: %v", fromAST, err)
				}
				if fromAST {
					if diff := cmp.Diff(previousMetadata.JobCacheAccess, metadata.JobCacheAccess); diff != "" {
						t.Fatalf("root cache metadata differs by population order: %s", diff)
					}
				}
				previousMetadata = metadata
				for pass := range 2 {
					errs, err := checkWithCaches(t, t.Context(), request, workspace.InputFile{Path: filepath.Join(workflowsDirectory, "caller.yaml"), Content: caller, Project: project, Config: project.Config()}, nil, nil, cache)
					if err != nil {
						t.Fatal(err)
					}
					want := 0
					if tc.wantMismatch {
						want = 1
						if len(errs) == 1 && (errs[0].Rule != "workflow-call" || errs[0].Start.Line != 5 || !strings.Contains(errs[0].Message, `requests cache-mode "write" but the calling job allows "read"`)) {
							t.Fatalf("unexpected caller diagnostic: %v", errs)
						}
					}
					if len(errs) != want {
						t.Fatalf("AST=%v pass=%d: wanted %d caller diagnostics, got %v", fromAST, pass, want, errs)
					}
					if fromAST {
						// Binding differs between analyses.
						if diff := cmp.Diff(previousDiagnostics, errs, cmp.AllowUnexported(finding.Finding{}), cmpopts.IgnoreFields(finding.Finding{}, "Binding")); diff != "" {
							t.Fatalf("caller diagnostics differ by cache population order: %s", diff)
						}
					}
					previousDiagnostics = errs
				}
				errs, err := checkWithCaches(t, t.Context(), request, workspace.InputFile{Path: filepath.Join(workflowsDirectory, "callee.yaml"), Content: callee, Project: project, Config: project.Config()}, nil, nil, cache)
				if err != nil {
					t.Fatal(err)
				}
				duplicates := 0
				for _, diagnostic := range errs {
					if diagnostic.Rule == "syntax-check" && strings.Contains(diagnostic.Message, `key "cache-mode" is duplicated`) {
						duplicates++
					}
				}
				if duplicates != 1 {
					t.Fatalf("AST=%v: expected one duplicate syntax diagnostic, got %v", fromAST, errs)
				}
			}
		})
	}
}

func TestReusableWorkflowInvalidRootKeyMetadataOrder(t *testing.T) {
	t.Parallel()
	for _, entry := range []struct{ key, message string }{
		{"!!int cache-mode", `invalid value "cache-mode" for "!!int" tag`},
		{"!!bool cache-mode", `invalid value "cache-mode" for "!!bool" tag`},
		{"!invalid cache-mode", "tag of a YAML scalar must be one of"},
		{`!!int "cache-mode"`, "tag of a quoted or block scalar must be"},
		{"[cache-mode]", "expected scalar node for string value but found sequence node"},
		{"{cache-mode: ignored}", "expected scalar node for string value but found mapping node"},
		{"''", "string should not be empty"},
		{"<<", `GitHub Actions does not support YAML merge key "<<"`},
		{"!!int 1", `unexpected key "1"`},
		{"!!bool true", `unexpected key "true"`},
		{"!!float 1.5", `unexpected key "1.5"`},
		{"!!null null", `unexpected key "null"`},
	} {
		for _, tc := range []struct {
			invalid, valid, leaf string
			wantMismatch         bool
		}{
			{"read", "write", "read", true},
			{"write", "read", "read", false},
			{"write", "read", "write", true},
		} {
			t.Run(fmt.Sprintf("%s/%s/%s/leaf=%s", entry.key, tc.invalid, tc.valid, tc.leaf), func(t *testing.T) {
				t.Parallel()
				root := t.TempDir()
				workflows := createWorkflowsDirectory(t, root)
				project := workspace.Identity(root)
				caller := []byte(`on: push
cache-mode: read
jobs:
  call:
    uses: $/.github/workflows/callee.yaml
permissions: {}
`)
				callee := fmt.Appendf(nil, `on: workflow_call
%s: %s
cache-mode: %s
jobs:
  nested:
    uses: $/.github/workflows/leaf.yaml
permissions: {}
`, entry.key, tc.invalid, tc.valid)
				leaf := fmt.Appendf(nil, `on: workflow_call
cache-mode: %s
jobs:
  build:
    runs-on: ubuntu-latest
    steps: [{run: echo ok}]
permissions: {}
`, tc.leaf)
				for name, source := range map[string][]byte{"caller.yaml": caller, "callee.yaml": callee, "leaf.yaml": leaf} {
					if err := os.WriteFile(filepath.Join(workflows, name), source, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				workflow, diagnostics := parser.ParseWorkflow(callee)
				if len(diagnostics) != 1 || diagnostics[0].Kind != "syntax-check" || diagnostics[0].Position.Line != 2 || !strings.Contains(diagnostics[0].Message, entry.message) {
					t.Fatalf("expected only the invalid root key diagnostic, got %v", diagnostics)
				}
				_, ok := definition.FindWorkflowCallEvent(workflow)
				if !ok {
					t.Fatal("workflow_call event missing")
				}
				request := analysisRequest{WorkingDir: root, Checks: testChecks(t, nil, registry.Registrations(registry.ToolSelections{"shellcheck": {Command: ""}}))}

				var previousMetadata *calls.Metadata
				var previousDiagnostics []*finding.Finding
				for _, fromAST := range []bool{false, true} {
					cache := newCapturedWorkflowCache(t, project.RootDir(), root, nil)
					if fromAST {
						seedCapturedWorkflow(t, cache, filepath.Join(workflowsDirectory, "callee.yaml"), callee)
					}
					for pass := range 2 {
						errs, err := checkWithCaches(t, t.Context(), request, workspace.InputFile{Path: filepath.Join(workflowsDirectory, "caller.yaml"), Content: caller, Project: project, Config: project.Config()}, nil, nil, cache)
						if err != nil {
							t.Fatal(err)
						}
						want := 0
						if tc.wantMismatch {
							want = 1
							if len(errs) == 1 && (errs[0].Rule != "workflow-call" || errs[0].Start.Line != 5 || !strings.Contains(errs[0].Message, `requests cache-mode "write" but the calling job allows "read"`)) {
								t.Fatalf("AST=%v pass=%d: unexpected caller diagnostic: %v", fromAST, pass, errs)
							}
						}
						if len(errs) != want {
							t.Fatalf("AST=%v pass=%d: wanted %d caller diagnostics, got %v", fromAST, pass, want, errs)
						}
						if fromAST {
							// Binding differs between analyses.
							if diff := cmp.Diff(previousDiagnostics, errs, cmp.AllowUnexported(finding.Finding{}), cmpopts.IgnoreFields(finding.Finding{}, "Binding")); diff != "" {
								t.Fatalf("caller diagnostics differ by cache population order: %s", diff)
							}
						}
						previousDiagnostics = errs
					}
					metadata, err := cache.LoadWorkflowMetadata(t.Context(), "./.github/workflows/callee.yaml")
					if err != nil || metadata == nil {
						t.Fatalf("AST=%v: invalid root key prevented metadata extraction: %v", fromAST, err)
					}
					if fromAST {
						if diff := cmp.Diff(previousMetadata.JobCacheAccess, metadata.JobCacheAccess); diff != "" {
							t.Fatalf("root cache metadata differs by population order: %s", diff)
						}
					}
					previousMetadata = metadata
					errs, err := checkWithCaches(t, t.Context(), request, workspace.InputFile{Path: filepath.Join(workflowsDirectory, "callee.yaml"), Content: callee, Project: project, Config: project.Config()}, nil, nil, cache)
					if err != nil {
						t.Fatal(err)
					}
					var syntax []*finding.Finding
					for _, diagnostic := range errs {
						if diagnostic.Rule == "syntax-check" {
							syntax = append(syntax, diagnostic)
						}
					}
					if len(syntax) != 1 || syntax[0].Start.Line != 2 || syntax[0].Message != diagnostics[0].Message {
						t.Fatalf("AST=%v: invalid key diagnostic changed: %v", fromAST, errs)
					}
				}
			})
		}
	}
}
