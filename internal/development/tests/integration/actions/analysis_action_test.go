package actions_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/results/outline"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/checking/scriptanalysis/registry"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
	"actionlint.kjanat.dev/v2/internal/results"

	"golang.org/x/sys/execabs"
)

func TestStandaloneActionVirtualSourceThroughSymlink(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	physical := filepath.Join(root, "real")
	if err := os.Mkdir(physical, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(physical, alias); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	source := strings.Replace(testutil.CompositeAction, "echo ok", "echo ${{ secrets.TOKEN }}", 1)
	for _, onDisk := range []bool{false, true} {
		if onDisk {
			fixturefiles.Write(t, physical, "action.yml", source)
		}
		result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: alias}, []workspace.InputFile{{Path: "action.yml", Content: []byte(source)}})
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Diagnostics) != 1 || result.Diagnostics[0].Path != "action.yml" {
			t.Fatalf("onDisk=%v: expected one finding in action.yml, got %+v", onDisk, result.Diagnostics)
		}
	}
}

func TestStandaloneActionMetadata(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source, message string
		line                  int
	}{
		{"clean", testutil.CompositeAction, "", 0},
		{"empty name", strings.Replace(testutil.CompositeAction, "name: example", "name: ''", 1), "", 0},
		{"empty description", strings.Replace(testutil.CompositeAction, "description: example", "description: ''", 1), "", 0},
		{"empty description under a literal key", strings.Replace(testutil.CompositeAction, "description: example", "${{ 'description' }}: ''", 1), "", 0},
		{"without name", strings.Replace(testutil.CompositeAction, "name: example\n", "", 1), "", 0},
		{"without description", strings.Replace(testutil.CompositeAction, "description: example\n", "", 1), "", 0},
		{"icon", testutil.CompositeAction + "branding:\n  icon: nonsense\n", "incorrect icon", 9},
		{"color", testutil.CompositeAction + "branding:\n  color: nonsense\n", "incorrect color", 9},
		{"using", strings.Replace(testutil.CompositeAction, "composite", "nonsense", 1), "invalid runner", 4},
		{"missing using", "name: x\ndescription: x\nruns: {}\n", "runs.using", 3},
		{"main", "name: x\ndescription: x\nruns:\n  using: node24\n  main: missing.js\n", "does not exist", 5},
		{"missing main", "name: x\ndescription: x\nruns:\n  using: node24\n", "is required", 4},
		{"invalid field", "name: x\ndescription: x\nruns:\n  using: composite\n  steps: []\n  main: invalid.js\n", "not allowed", 6},
		{"pre-if without pre", "name: x\ndescription: x\nruns:\n  using: node24\n  main: main.js\n  pre-if: success()\n", `"runs" has no "pre"`, 6},
		{"post-if without post", "name: x\ndescription: x\nruns:\n  using: node24\n  main: main.js\n  post-if: success()\n", `"runs" has no "post"`, 6},
		{"input", testutil.CompositeAction + "inputs:\n  old:\n    deprecationMessage: ''\n", "deprecationMessage", 10},
		{"expression", strings.Replace(testutil.CompositeAction, "echo ok", "echo ${{ secrets.TOKEN }}", 1), "secrets", 6},
		{"constant step condition", "name: x\ndescription: x\nruns:\n  using: composite\n  steps:\n    - run: echo ok\n      shell: bash\n      if: fromJSON('[1]') == 'one'\n", "is always falsy", 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			fixturefiles.Write(t, root, "main.js", "")
			result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: root}, []workspace.InputFile{{Path: "action.yml", Content: []byte(tc.source)}})
			if err != nil {
				t.Fatal(err)
			}
			outline, ok := result.Documents[0].(outline.Action)
			if !ok || outline.ParseStatus == "failed" {
				t.Fatalf("expected decoded action outline, got %#v", result.Documents)
			}
			if tc.message == "" {
				if len(result.Diagnostics) != 0 {
					t.Fatalf("clean manifest has findings: %+v", result.Diagnostics)
				}
				return
			}
			matches := slices.DeleteFunc(slices.Clone(result.Diagnostics), func(d results.PublishedDiagnostic) bool { return !strings.Contains(d.Message, tc.message) })
			if len(matches) != 1 || matches[0].Start.Line != tc.line || matches[0].Path != "action.yml" {
				t.Fatalf("want %q at action.yml:%d; got %+v (all: %+v)", tc.message, tc.line, matches, result.Diagnostics)
			}
		})
	}
}

func TestStandaloneActionMixedInputs(t *testing.T) {
	t.Parallel()
	result, err := checking.Analyze(t.Context(), checking.Options{}, []workspace.InputFile{
		{Path: "ci.yml", Content: []byte(testutil.GoodWorkflow)},
		{Path: "a/action.yml", Content: []byte(testutil.CompositeAction)},
		{Path: "b/action.yaml", Content: []byte("runs: [")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Documents) != 3 || len(result.Diagnostics) != 1 || result.Diagnostics[0].Rule != "syntax-check" {
		t.Fatalf("unexpected mixed result: %+v", result)
	}
	if _, ok := result.Documents[0].(outline.WorkflowOutline); !ok {
		t.Fatalf("workflow routed as %T", result.Documents[0])
	}
	if outline, ok := result.Documents[2].(outline.Action); !ok || outline.ParseStatus != "failed" {
		t.Fatalf("broken action outline: %#v", result.Documents[2])
	}
}

func TestStandaloneActionWorkflowFilename(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, cwd := range []string{".", ".github", ".github/workflows"} {
		for _, name := range []string{"action.yml", "action.yaml"} {
			workingDir := filepath.Join(root, filepath.FromSlash(cwd))
			path, err := filepath.Rel(workingDir, filepath.Join(root, ".github", "workflows", name))
			if err != nil {
				t.Fatal(err)
			}
			result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: workingDir}, []workspace.InputFile{{Path: path, Content: []byte(testutil.GoodWorkflow)}})
			if err != nil || len(result.Diagnostics) != 0 {
				t.Fatalf("cwd=%s path=%s: workflow failed: result=%+v err=%v", cwd, path, result, err)
			}
			if _, ok := result.Documents[0].(outline.WorkflowOutline); !ok {
				t.Fatalf("cwd=%s path=%s: workflow routed to metadata parser: %#v", cwd, path, result.Documents)
			}
		}
	}
}

func TestStandaloneActionExecutableBitRequiresCaller(t *testing.T) {
	t.Parallel()
	root, _ := testutil.ExecutableFixture(t, "shellcheck")
	manifest := strings.Replace(testutil.CompositeAction, "echo ok", "./bad.sh", 1)
	fixturefiles.Write(t, root, "action.yml", manifest)
	workflow := "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v6\n      - uses: ./\npermissions: {}\n"
	for _, source := range []workspace.InputFile{{Path: "action.yml", Content: []byte(manifest)}, {Path: "ci.yml", Content: []byte(workflow)}} {
		source.Project = workspace.Identity(root)
		result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: root}, []workspace.InputFile{source})
		if err != nil {
			t.Fatal(err)
		}
		var found bool
		for _, finding := range result.Diagnostics {
			found = found || finding.Rule == "executable-bit"
		}
		if want := source.Path == "ci.yml"; found != want {
			t.Fatalf("%s: executable-bit=%v, want %v; diagnostics=%+v", source.Path, found, want, result.Diagnostics)
		}
	}
}

func TestStandaloneActionNestedAndReferenced(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	outer := strings.Replace(testutil.CompositeAction, "    - run: echo ok\n      shell: bash", "    - uses: $/inner", 1)
	inner := strings.Replace(testutil.CompositeAction, "echo ok", "echo '::set-output name=x::1'", 1)
	fixturefiles.Write(t, root, "outer/action.yml", outer)
	fixturefiles.Write(t, root, "inner/action.yml", inner)
	workflow := "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v6\n      - uses: ./outer\npermissions: {}\n"
	result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: root}, []workspace.InputFile{
		{Path: "outer/action.yml", Content: []byte(outer), Project: workspace.Identity(root)},
		{Path: "ci.yml", Content: []byte(workflow), Project: workspace.Identity(root)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Documents) != 3 {
		t.Fatalf("expected workflow and two distinct actions: %#v", result.Documents)
	}
	if len(result.Diagnostics) != 1 || result.Diagnostics[0].Rule != "deprecated-commands" || result.Diagnostics[0].Path != filepath.Join("inner", "action.yml") || result.Diagnostics[0].Start.Line != 6 {
		t.Fatalf("expected one nested script diagnostic: %+v", result.Diagnostics)
	}
}

func TestStandaloneActionSuppression(t *testing.T) {
	t.Parallel()
	bad := strings.Replace(testutil.CompositeAction, "echo ok", "echo ${{ secrets.TOKEN }}", 1)
	for _, tc := range []struct{ name, source, config string }{
		{"inline", strings.Replace(bad, "    - run:", "    # actionlint:ignore-next-line context-availability\n    - run:", 1), ""},
		{"file", bad, "ignores: [{rule: context-availability, file: action.yml}]"},
		{"step", strings.Replace(bad, "      shell: bash", "      shell: bash\n      id: lint", 1), "ignores: [{rule: context-availability, step: lint}]"},
		{"off", bad, "lint: {rules: {correctness: {context-availability: off}}}"},
		{"override", bad, "overrides: [{includes: [action.yml], lint: {rules: {correctness: {context-availability: off}}}}]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			config, err := checking.ConfigurationRules().ParseConfig([]byte(tc.config))
			if err != nil {
				t.Fatal(err)
			}
			result, err := checking.Analyze(t.Context(), checking.Options{}, []workspace.InputFile{{Path: "action.yml", Content: []byte(tc.source), Config: config}})
			if err != nil || len(result.Diagnostics) != 0 {
				t.Fatalf("suppression failed: result=%+v err=%v", result, err)
			}
		})
	}
}

func TestStandaloneActionScriptTools(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"shellcheck", "ruff"} {
		t.Run(tool, func(t *testing.T) {
			t.Parallel()
			executable, err := execabs.LookPath(tool)
			if err != nil {
				t.Skipf("%s unavailable: %v", tool, err)
			}
			request := checking.Options{WorkingDir: t.TempDir()}
			var requestSources []workspace.InputFile
			source := strings.Replace(testutil.CompositeAction, "echo ok", "echo $UNQUOTED", 1)
			if tool == "shellcheck" {
				request.Tools = registry.Registrations(registry.ToolSelections{"shellcheck": {Command: executable}})
			} else {
				request.Tools = registry.Registrations(registry.ToolSelections{"ruff": {Command: executable}})
				source = strings.Replace(testutil.CompositeAction, "echo ok", "print(UNDEFINED)", 1)
				source = strings.Replace(source, "shell: bash", "shell: python", 1)
			}
			requestSources = []workspace.InputFile{{Path: filepath.Join(request.WorkingDir, "action.yml"), Content: []byte(source)}}
			result, err := checking.Analyze(t.Context(), request, requestSources)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(result.Diagnostics, func(d results.PublishedDiagnostic) bool {
				return d.Rule == tool && d.Start.Line == 6 && d.Path == "action.yml"
			}) {
				t.Fatalf("missing %s at action.yml:6: %+v", tool, result.Diagnostics)
			}
		})
	}
}

func TestMixedActionShellcheckLevels(t *testing.T) {
	t.Parallel()
	executable, err := execabs.LookPath("shellcheck")
	if err != nil {
		t.Skipf("ShellCheck unavailable: %v", err)
	}
	for _, level := range []string{"warn", "info", "off"} {
		t.Run(level, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			cfg, err := checking.ConfigurationRules().ParseConfig([]byte("overrides: [{includes: [inner/action.yml], lint: {rules: {external: {shellcheck: " + level + "}}}}]"))
			if err != nil {
				t.Fatal(err)
			}
			project := workspace.Identity(root)
			manifest := strings.Replace(testutil.CompositeAction, "echo ok", "echo $UNQUOTED", 1)
			workflow := "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v6\n      - uses: ./inner\npermissions: {}\n"
			result, err := checking.Analyze(t.Context(), checking.Options{
				WorkingDir: root,

				Tools: registry.Registrations(registry.ToolSelections{"shellcheck": {Command: executable}}),
			}, []workspace.InputFile{
				{Path: "ci.yml", Content: []byte(workflow), Project: project, Config: cfg},
				{Path: "inner/action.yml", Content: []byte(manifest), Project: project, Config: cfg},
			},
			)
			if err != nil {
				t.Fatal(err)
			}
			want := 1
			if level == "off" {
				want = 0
			}
			if len(result.Diagnostics) != want {
				t.Fatalf("want %d findings, got %+v", want, result.Diagnostics)
			}
			for _, diagnostic := range result.Diagnostics {
				severity := level
				if severity == "warn" {
					severity = "warning"
				}
				if diagnostic.Rule != "shellcheck" || string(diagnostic.Severity) != severity || filepath.ToSlash(diagnostic.Path) != "inner/action.yml" {
					t.Errorf("want %s ShellCheck finding at inner/action.yml, got %+v", severity, diagnostic)
				}
			}
		})
	}
}
