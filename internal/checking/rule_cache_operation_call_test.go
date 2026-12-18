package checking

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"

	"actionlint.kjanat.dev/v2/internal/checking/scriptanalysis/registry"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
	"actionlint.kjanat.dev/v2/internal/model/calls"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/results/finding"

	"github.com/google/go-cmp/cmp"
)

func TestCacheOperationCallerCeilings(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"", "read", "write", "write-only", "none"} {
		for _, action := range []string{"actions/cache", "actions/cache/save", "actions/cache/restore"} {
			for _, prefix := range []string{"./", "$/"} {
				t.Run(mode+"/"+action+"/"+prefix, func(t *testing.T) {
					t.Parallel()
					grant := ""
					if mode != "" {
						grant = "    cache-mode: " + mode + "\n"
					}
					caller := `on: push
jobs:
  call:
` + grant + "    uses: " + prefix + ".github/workflows/callee.yaml\n"
					callee := `on: workflow_call
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: ` + action + `@v5
        with: {key: test, path: cache}
`
					want := mode == "none" || mode == "read" && action == "actions/cache/save" || mode == "write-only" && action == "actions/cache/restore"
					checkCacheOperationCalls(t, map[string]string{"caller.yaml": caller, "callee.yaml": callee}, "", func(t *testing.T, diagnostics []*finding.Finding) {
						t.Helper()

						if !want {
							if len(diagnostics) != 0 {
								t.Fatal(diagnostics)
							}
							return
						}
						if len(diagnostics) != 1 || diagnostics[0].Rule != "cache-operation" || filepath.Base(diagnostics[0].Path) != "callee.yaml" || diagnostics[0].Start.Line != 6 || !strings.Contains(diagnostics[0].Message, `of "`+prefix+`.github/workflows/callee.yaml"`) || !strings.Contains(diagnostics[0].Message, `caller-imposed cache-mode "`+mode+`"`) {
							t.Fatalf("want exactly one diagnostic at the cache step of the called workflow: %v", diagnostics)
						}
					})
				})
			}
		}
	}
}

func TestCacheOperationCallerBoundaries(t *testing.T) {
	t.Parallel()
	const save = `on: workflow_call
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/cache/save@v5
        with: {key: test, path: cache}
permissions: {}
`
	const caller = `on: push
cache-mode: read
jobs:
  call:
    uses: $/.github/workflows/callee.yaml`
	for _, tc := range []struct {
		name, caller, callee, leaf, config string
		kind, file, fragment               string
	}{
		{name: "inline exception", caller: caller + " # actionlint:ignore cache-operation -- intentionally skip save\n", callee: save},
		{name: "disabled policy", caller: caller, callee: save, config: "policy: {cache-operation: false}"},
		{name: "explicit callee mode reports in callee", caller: caller, callee: "cache-mode: read\n" + save, kind: "cache-operation", file: "callee.yaml", fragment: "effective cache-mode"},
		{name: "escalation reports in caller", caller: caller, callee: "cache-mode: write\n" + save, kind: "workflow-call", file: "caller.yaml", fragment: "requests cache-mode"},
		{name: "nested inherited mode", caller: caller, callee: `on: workflow_call
jobs:
  nested:
    uses: $/.github/workflows/leaf.yaml
permissions: {}
`, leaf: save, kind: "cache-operation", file: "leaf.yaml", fragment: `of "$/.github/workflows/leaf.yaml"`},
		{name: "nested explicit ceiling stays at callee", caller: `on: push
jobs:
  call:
    uses: $/.github/workflows/callee.yaml
permissions: {}
`, callee: `on: workflow_call
jobs:
  nested:
    cache-mode: read
    uses: $/.github/workflows/leaf.yaml
permissions: {}
`, leaf: save},
		{name: "cycle", caller: caller, callee: `on: workflow_call
jobs:
  recurse:
    uses: $/.github/workflows/callee.yaml
permissions: {}
`, kind: "workflow-call", file: "caller.yaml", fragment: "is in a loop of workflow calls"},
		{name: "remote", caller: strings.ReplaceAll(caller, "$/.github/workflows/callee.yaml", "owner/repo/.github/workflows/callee.yaml@main")},
		{name: "missing", caller: caller, kind: "workflow-call", file: "caller.yaml", fragment: "could not read reusable workflow"},
		{name: "malformed", caller: caller, callee: "on: [", kind: "workflow-call", file: "caller.yaml", fragment: "error while parsing reusable workflow"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{"caller.yaml": tc.caller}
			if tc.callee != "" {
				files["callee.yaml"] = tc.callee
			}
			if tc.leaf != "" {
				files["leaf.yaml"] = tc.leaf
			}
			checkCacheOperationCalls(t, files, tc.config, func(t *testing.T, diagnostics []*finding.Finding) {
				t.Helper()

				if tc.kind == "" {
					if len(diagnostics) != 0 {
						t.Fatal(diagnostics)
					}
					return
				}
				if tc.file == "callee.yaml" {
					if len(diagnostics) != 0 {
						t.Fatal(diagnostics)
					}
					local := analyzeConfiguredWorkflow(t, tc.callee, tc.config)
					if len(local) != 1 || local[0].Rule != tc.kind || !strings.Contains(local[0].Message, tc.fragment) {
						t.Fatalf("expected only the callee's own cache-operation diagnostic: %v", local)
					}
					return
				}
				if len(diagnostics) != 1 || diagnostics[0].Rule != tc.kind || filepath.Base(diagnostics[0].Path) != tc.file || !strings.Contains(diagnostics[0].Message, tc.fragment) {
					t.Fatalf("want only %s at %s containing %q: %v", tc.kind, tc.file, tc.fragment, diagnostics)
				}
			})
		})
	}
}

func TestCacheOperationDistinctCallerCeilings(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	workflows := createWorkflowsDirectory(t, root)
	callee := `on: workflow_call
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - parallel:
          - uses: actions/cache/save@v5
            with: {key: test, path: cache}
permissions: {}
`
	files := map[string]string{
		"callee.yaml": callee,
		"read.yaml": `on: push
cache-mode: read
jobs:
  call:
    uses: $/.github/workflows/callee.yaml
permissions: {}
`,
		"write.yaml": `on: push
cache-mode: write
jobs:
  call:
    uses: $/.github/workflows/callee.yaml
permissions: {}
`,
	}
	for name, source := range files {
		if err := os.WriteFile(filepath.Join(workflows, name), []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	project := workspace.Identity(root)
	request := analysisRequest{WorkingDir: root, Checks: testChecks(t, nil, registry.Registrations(registry.ToolSelections{"shellcheck": {Command: ""}}))}

	for _, order := range [][]string{{"read.yaml", "write.yaml", "callee.yaml"}, {"callee.yaml", "write.yaml", "read.yaml"}} {
		cache := newCapturedWorkflowCache(t, project.RootDir(), root, nil)
		for range 2 {
			for _, name := range order {
				diagnostics, err := checkWithCaches(t, t.Context(), request, workspace.InputFile{Path: filepath.Join(workflowsDirectory, name), Content: []byte(files[name]), Project: project, Config: project.Config()}, nil, nil, cache)
				if err != nil {
					t.Fatal(err)
				}
				if name == "read.yaml" {
					if len(diagnostics) != 1 || diagnostics[0].Rule != "cache-operation" {
						t.Fatal(diagnostics)
					}
				} else if len(diagnostics) != 0 {
					t.Fatal(diagnostics)
				}
			}
		}
		paths := make([]string, 0, len(order))
		for _, name := range order {
			paths = append(paths, filepath.Join(workflows, name))
		}
		request.Sources = readFixtureSources(t, paths, project, nil)
		diagnostics, err := testFindings(runTestAnalysis(t.Context(), request))
		if err != nil {
			t.Fatal(err)
		}
		if len(diagnostics) != 1 || diagnostics[0].Rule != "cache-operation" || filepath.Base(diagnostics[0].Path) != "callee.yaml" || !strings.Contains(diagnostics[0].Message, `caller-imposed cache-mode "read"`) {
			t.Fatal(diagnostics)
		}
	}
}

func TestCacheOperationReportedAtNarrowestCeilingFile(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, ancestor, intermediate, owner string
		workflow                            bool
	}{
		{"intermediate job ceiling", "", "read", "callee.yaml", false},
		{"intermediate workflow ceiling", "", "read", "callee.yaml", true},
		{"same ancestor ceiling", "read", "read", "callee.yaml", false},
		{"narrower intermediate ceiling", "write", "read", "callee.yaml", false},
		{"no access", "none", "none", "callee.yaml", false},
		{"inherited ancestor ceiling", "read", "", "caller.yaml", false},
	} {
		for _, suppressed := range []string{"", "caller.yaml", "callee.yaml"} {
			t.Run(tc.name+"/suppress="+suppressed, func(t *testing.T) {
				t.Parallel()
				caller := "on: push\n"
				if tc.ancestor != "" {
					caller += "cache-mode: " + tc.ancestor + "\n"
				}
				caller += `jobs:
  call:
    uses: $/.github/workflows/callee.yaml`
				callee := "on: workflow_call\n"
				if tc.workflow {
					callee += "cache-mode: " + tc.intermediate + "\n"
				}
				callee += `jobs:
  nested:
`
				if tc.intermediate != "" && !tc.workflow {
					callee += "    cache-mode: " + tc.intermediate + "\n"
				}
				callee += "    uses: $/.github/workflows/leaf.yaml"
				files := map[string]string{
					"caller.yaml": caller,
					"callee.yaml": callee,
					"leaf.yaml": `on: workflow_call
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/cache/save@v5
        with: {key: test, path: cache}
permissions: {}
`,
				}
				if suppressed != "" {
					files[suppressed] += " # actionlint:ignore cache-operation -- reviewed skipped save\n"
				}
				files["caller.yaml"] = strings.TrimRight(files["caller.yaml"], "\n") + "\npermissions: {}\n"
				root := t.TempDir()
				workflows := createWorkflowsDirectory(t, root)
				for name, source := range files {
					if err := os.WriteFile(filepath.Join(workflows, name), []byte(source), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				project := workspace.Identity(root)
				request := analysisRequest{WorkingDir: root, Checks: testChecks(t, nil, registry.Registrations(registry.ToolSelections{"shellcheck": {Command: ""}}))}

				check := func(diagnostics []*finding.Finding, entry string) {
					t.Helper()
					wantOperation := (entry == "" || entry == tc.owner) && suppressed != tc.owner
					wantUnused := suppressed != "" && suppressed != tc.owner && (entry == "" || entry == suppressed)
					wantCount := 0
					if wantOperation {
						wantCount++
					}
					if wantUnused {
						wantCount++
					}
					if len(diagnostics) != wantCount {
						t.Fatalf("want operation=%t unused=%t in %q, got %v", wantOperation, wantUnused, entry, diagnostics)
					}
					for _, finding := range diagnostics {
						switch {
						case wantOperation && finding.Rule == "cache-operation" && filepath.Base(finding.Path) == "leaf.yaml" && finding.Start.Line == 6 && strings.Contains(finding.Message, `of "$/.github/workflows/leaf.yaml"`):
							wantOperation = false
						case wantUnused && finding.Rule == "unused-suppression" && finding.UnusedSuppressionRule == "cache-operation" && filepath.Base(finding.Path) == suppressed:
							wantUnused = false
						default:
							t.Fatalf("unexpected diagnostic: %v", finding)
						}
					}
				}
				for _, order := range [][]string{{"caller.yaml", "callee.yaml", "leaf.yaml"}, {"leaf.yaml", "callee.yaml", "caller.yaml"}} {
					cache := newCapturedWorkflowCache(t, project.RootDir(), root, nil)
					for range 2 {
						for _, name := range order {
							diagnostics, err := checkWithCaches(t, t.Context(), request, workspace.InputFile{Path: filepath.Join(workflowsDirectory, name), Content: []byte(files[name]), Project: project, Config: project.Config()}, nil, nil, cache)
							if err != nil {
								t.Fatal(err)
							}
							check(diagnostics, name)
						}
					}
					paths := make([]string, 0, len(order))
					for _, name := range order {
						paths = append(paths, filepath.Join(workflows, name))
					}
					request.Sources = readFixtureSources(t, paths, project, nil)
					diagnostics, err := testFindings(runTestAnalysis(t.Context(), request))
					if err != nil {
						t.Fatal(err)
					}
					check(diagnostics, "")
				}
			})
		}
	}
}

func TestCacheOperationParallelCallerCeilings(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"read", "write", "write-only", "none"} {
		for _, action := range []string{"actions/cache", "actions/cache/save", "actions/cache/restore"} {
			for _, suppressed := range []bool{false, true} {
				t.Run(mode+"/"+action+"/suppressed="+strconv.FormatBool(suppressed), func(t *testing.T) {
					t.Parallel()
					caller := "on: push\ncache-mode: " + mode + `
jobs:
  call:
    uses: $/.github/workflows/callee.yaml`
					if suppressed {
						caller += " # actionlint:ignore cache-operation -- reviewed skipped operation"
					}
					callee := `on: workflow_call
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - parallel:
          - run: echo ok
          - uses: ${{ '` + action + `@v5' }}
            with: {key: test, path: cache}
`
					violates := mode == "none" || mode == "read" && action == "actions/cache/save" || mode == "write-only" && action == "actions/cache/restore"
					wantRule := ""
					if !suppressed && violates {
						wantRule = "cache-operation"
					} else if suppressed && !violates {
						wantRule = "unused-suppression"
					}
					checkCacheOperationCalls(t, map[string]string{"caller.yaml": caller, "callee.yaml": callee}, "", func(t *testing.T, diagnostics []*finding.Finding) {
						t.Helper()

						if wantRule == "" {
							if len(diagnostics) != 0 {
								t.Fatal(diagnostics)
							}
							return
						}
						wantFile, wantLine := "caller.yaml", 5
						if wantRule == "cache-operation" {
							wantFile, wantLine = "callee.yaml", 8
						}
						if len(diagnostics) != 1 || diagnostics[0].Rule != wantRule || filepath.Base(diagnostics[0].Path) != wantFile || diagnostics[0].Start.Line != wantLine || wantRule == "cache-operation" && !strings.Contains(diagnostics[0].Message, action) {
							t.Fatalf("wanted one %s diagnostic at %s:%d: %v", wantRule, wantFile, wantLine, diagnostics)
						}
					})
				})
			}
		}
	}
}

func checkCacheOperationCalls(t *testing.T, sources map[string]string, config string, check func(*testing.T, []*finding.Finding)) {
	t.Helper()
	if caller := sources["caller.yaml"]; !strings.Contains(caller, "permissions:") {
		sources["caller.yaml"] = strings.TrimRight(caller, "\n") + "\npermissions: {}\n"
	}
	root := t.TempDir()
	workflows := createWorkflowsDirectory(t, root)
	for name, source := range sources {
		if err := os.WriteFile(filepath.Join(workflows, name), []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	project := workspace.Identity(root)
	request := analysisRequest{WorkingDir: root, Checks: testChecks(t, nil, registry.Registrations(registry.ToolSelections{"shellcheck": {Command: ""}}))}
	var lConfig *configuration.Config
	var err error

	if config != "" {
		lConfig, err = ConfigurationRules().ParseConfig([]byte(config))
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, astFirst := range []bool{false, true} {
		cache := newCapturedWorkflowCache(t, project.RootDir(), root, nil)
		if astFirst {
			for name, source := range sources {
				w, errs := parser.ParseWorkflow([]byte(source))
				if w == nil || len(errs) != 0 {
					continue
				}
				_, found := definition.FindWorkflowCallEvent(w)
				if !found {
					continue
				}
				seedCapturedWorkflow(t, cache, filepath.Join(workflowsDirectory, name), []byte(source))
				fromAST, _, _ := cache.Lookup("./" + workflowsDirectory + "/" + name)
				fromFile, err := calls.ParseMetadata([]byte(source))
				if err != nil {
					t.Fatal(err)
				}
				if diff := cmp.Diff(fromAST.JobCacheAccess, fromFile.JobCacheAccess); diff != "" {
					t.Fatal(diff)
				}
			}
		}
		for range 2 {
			diagnostics, err := checkWithCaches(t, t.Context(), request, workspace.InputFile{Path: filepath.Join(workflowsDirectory, "caller.yaml"), Content: []byte(sources["caller.yaml"]), Project: project, Config: lConfig}, nil, nil, cache)
			if err != nil {
				t.Fatal(err)
			}
			check(t, diagnostics)
		}
	}
}
