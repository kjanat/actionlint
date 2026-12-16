package checking

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking/scriptanalysis/registry"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/configuration/tools"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
	"actionlint.kjanat.dev/v2/internal/model/scriptengine"
)

func writeReviewFixture(t *testing.T, root, path, content string) {
	t.Helper()
	file := filepath.Join(root, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestBrokenActionMetadataReportsOneSyntaxCheck(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeReviewFixture(t, root, "broken/action.yml", "runs: [")
	source := []byte(`on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v6
      - uses: ./broken
        id: broken
      - env: {RESULT: '${{ steps.broken.outputs.result }}'}
        run: echo "$RESULT"
permissions: {}
`)
	result, err := runTestAnalysis(t.Context(), analysisRequest{WorkingDir: root, Sources: []workspace.InputFile{{Path: "ci.yml", Content: source, Project: workspace.Identity(root)}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Diagnostics) != 1 || result.Diagnostics[0].Rule != "syntax-check" || filepath.ToSlash(result.Diagnostics[0].Path) != "broken/action.yml" || result.Diagnostics[0].Start.Line != 2 || result.Diagnostics[0].Start.Column != 1 {
		t.Fatalf("metadata failure should belong to action rule at the YAML error in the manifest: %v", result.Diagnostics)
	}
}

type reviewShellcheckBackend struct{ calls int }

func (b *reviewShellcheckBackend) Check(context.Context, scriptengine.Request) ([]scriptengine.Diagnostic, error) {
	b.calls++
	return nil, nil
}

func TestNestedCompositeHonorsInnerShellcheckOverride(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeReviewFixture(t, root, "inner/action.yml", "name: inner\ndescription: test\nruns:\n  using: composite\n  steps:\n    - shell: bash\n      run: echo inner\n")
	writeReviewFixture(t, root, "outer/action.yml", "name: outer\ndescription: test\nruns:\n  using: composite\n  steps:\n    - uses: $/inner\n")
	cfg, err := ConfigurationRules().ParseConfig([]byte("tools: {shellcheck: true, ruff: false}\noverrides:\n  - includes: ['inner/action.yml']\n    tools: {shellcheck: false}\n"))
	if err != nil {
		t.Fatal(err)
	}
	backend := &reviewShellcheckBackend{}
	_, err = runTestAnalysis(t.Context(), analysisRequest{
		WorkingDir: root, Checks: testChecks(t, nil, registry.Registrations(registry.ToolSelections{"shellcheck": {Backend: backend}})),
		Sources: []workspace.InputFile{{
			Path: "workflow.yml", Config: cfg, Project: workspace.Identity(root),
			Content: []byte("on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: $/outer\n"),
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if backend.calls != 0 {
		t.Fatalf("disabled inner action reached ShellCheck %d times", backend.calls)
	}
}

func TestRepositoryProcessHelper(t *testing.T) {
	t.Parallel()
	if os.Getenv("ACTIONLINT_REPOSITORY_PROCESS") != "1" {
		return
	}
	if err := os.WriteFile(os.Getenv("ACTIONLINT_REPOSITORY_PROCESS_MARKER"), []byte("executed"), 0o600); err != nil {
		os.Exit(2)
	}
	switch {
	case os.Getenv("ACTIONLINT_REPOSITORY_TOOL") == "shellcheck":
		fmt.Print(`{"comments":[]}`)
	case slices.Contains(os.Args, "--version"):
		// The bundled Ruff provider checks the minimum version first.
		fmt.Print("ruff 0.17.0\n")
	default:
		fmt.Print(`[]`)
	}
	os.Exit(0)
}

func TestRepositorySelectedProcessRequiresHostOptIn(t *testing.T) {
	t.Parallel()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"ruff", "shellcheck"} {
		t.Run(tool, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			marker := filepath.Join(root, "executed")
			command, err := tools.NewCommand(executable,
				[]string{"-test.run=^TestRepositoryProcessHelper$", "--"},
				map[string]string{"ACTIONLINT_REPOSITORY_PROCESS": "1", "ACTIONLINT_REPOSITORY_PROCESS_MARKER": marker, "ACTIONLINT_REPOSITORY_TOOL": tool})
			if err != nil {
				t.Fatal(err)
			}
			backend := tools.ProcessBackend(command)
			cfg := &configuration.Config{Tools: configuration.ToolsConfig{tool: {Backend: backend}}}
			options := registry.ToolSelections{tool: {Command: tool}}
			shell := "python"
			if tool == "shellcheck" {
				shell = "bash"
			}
			request := analysisRequest{WorkingDir: root, Checks: testChecks(t, nil, registry.Registrations(options)), Sources: []workspace.InputFile{{
				Path: "ci.yml", Config: cfg,
				Content: []byte("on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - shell: " + shell + "\n        run: echo\n"),
			}}}
			_, err = runTestAnalysis(t.Context(), request)
			if err == nil || !strings.Contains(err.Error(), "--allow-config-processes") {
				t.Errorf("repository process selection needs an actionable opt-in error: %v", err)
			}
			if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("repository-selected executable ran without host approval: %v", err)
			}
			request.AllowConfigProcesses = true
			if _, err := runTestAnalysis(t.Context(), request); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(marker); err != nil {
				t.Fatalf("explicit host opt-in did not run configured process: %v", err)
			}
		})
	}
}
