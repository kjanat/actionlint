package actions_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
)

func TestExplicitActionSnapshotAliasedRoot(t *testing.T) {
	t.Parallel()
	for _, disk := range []bool{false, true} {
		for _, tc := range []struct {
			manifest string
			want     int
		}{
			{testutil.CompositeAction, 0},
			{"name: inner\ndescription: inner\nruns: {using: node24}\n", 1},
			{"name: [\n", 1},
			{strings.Replace(testutil.CompositeAction, "name: example\n", "", 1), 0},
			{strings.Replace(testutil.CompositeAction, "description: example\n", "", 1), 0},
			{testutil.CompositeAction + "branding: {icon: invalid-icon}\n", 1},
		} {
			manifest, want := tc.manifest, tc.want
			t.Run(fmt.Sprintf("disk=%t/manifest=%q", disk, manifest), func(t *testing.T) {
				t.Parallel()
				root := t.TempDir()
				if disk {
					fixturefiles.Write(t, root, "inner/action.yml", "stale: true\n")
				}
				alias := filepath.Join(t.TempDir(), "alias")
				if err := os.Symlink(root, alias); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
				project := workspace.Identity(root)
				workflow := "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v6\n      - uses: ./inner\npermissions: {}\n"
				result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: alias}, []workspace.InputFile{
					{Path: "ci.yml", Content: []byte(workflow), Project: project},
					{Path: "inner/action.yml", Content: []byte(manifest), Project: project},
				})
				if err != nil {
					t.Fatal(err)
				}
				if len(result.Diagnostics) != want {
					t.Fatalf("want %d snapshot findings, got %+v", want, result.Diagnostics)
				}
				if len(result.Documents) != 2 {
					t.Errorf("want one workflow and one action outline, got %+v", result.Documents)
				}
				for _, diagnostic := range result.Diagnostics {
					if filepath.Base(diagnostic.Path) != "action.yml" {
						t.Errorf("finding must belong to explicit declaration: %+v", diagnostic)
					}
				}
			})
		}
	}
}

func TestExplicitActionSnapshotAndDeduplication(t *testing.T) {
	t.Parallel()
	for _, disk := range []bool{false, true} {
		for _, reverse := range []bool{false, true} {
			for _, runner := range []string{"ubuntu-latest", "windows-latest"} {
				t.Run(fmt.Sprintf("disk=%t/reverse=%t/%s", disk, reverse, runner), func(t *testing.T) {
					t.Parallel()
					root := t.TempDir()
					if disk {
						fixturefiles.Write(t, root, "inner/action.yml", testutil.CompositeAction)
					}
					manifest := "name: inner\ndescription: inner\nruns:\n  using: node24\n"
					workflow := "on: push\njobs:\n  test:\n    runs-on: " + runner + "\n    steps:\n      - uses: actions/checkout@v6\n      - uses: ./inner\n        with: {unknown: value}\n" + "\npermissions: {}\n"
					project := workspace.Identity(root)
					sources := []workspace.InputFile{
						{Path: "ci.yml", Content: []byte(workflow), Project: project},
						{Path: "inner/action.yml", Content: []byte(manifest), Project: project},
					}
					if reverse {
						sources[0], sources[1] = sources[1], sources[0]
					}
					result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: root}, sources)
					if err != nil {
						t.Fatal(err)
					}
					missingMain, unknownInput := 0, 0
					for _, d := range result.Diagnostics {
						switch {
						case strings.Contains(d.Message, "main") && strings.Contains(d.Message, "required"):
							missingMain++
							if d.Path != filepath.Join("inner", "action.yml") {
								t.Errorf("metadata finding should use declaration, got %+v", d)
							}
						case strings.Contains(d.Message, "unknown"):
							unknownInput++
						default:
							t.Errorf("unexpected diagnostic %+v", d)
						}
					}
					if missingMain != 1 || unknownInput != 1 {
						t.Fatalf("want one declaration error and one caller input error; main=%d input=%d diagnostics=%+v", missingMain, unknownInput, result.Diagnostics)
					}
				})
			}
		}
	}
}

func TestRelativeProjectExplicitActionSnapshot(t *testing.T) {
	for _, projectRoot := range []string{".", "repo"} {
		for _, disk := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/disk=%t", projectRoot, disk), func(t *testing.T) {
				cwd := t.TempDir()
				t.Chdir(cwd)
				root := filepath.Join(cwd, projectRoot)
				if err := os.MkdirAll(root, 0o755); err != nil {
					t.Fatal(err)
				}
				if disk {
					fixturefiles.Write(t, root, "inner/action.yml", "name: stale\nruns: {using: node24}\n")
				}
				project, err := workspace.NewProject(checking.ConfigurationRules(), projectRoot)
				if err != nil {
					t.Fatal(err)
				}
				workflow := "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v6\n      - uses: ./inner\npermissions: {}\n"
				result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: cwd}, []workspace.InputFile{
					{Path: filepath.Join(projectRoot, "ci.yml"), Content: []byte(workflow), Project: project},
					{Path: filepath.Join(projectRoot, "inner/action.yml"), Content: []byte(testutil.CompositeAction), Project: project},
				})
				if err != nil {
					t.Fatal(err)
				}
				if len(result.Diagnostics) != 0 {
					t.Fatalf("explicit valid snapshot should override missing/stale disk metadata: %+v", result.Diagnostics)
				}
				if project.RootDir() != projectRoot {
					t.Fatalf("analysis mutated caller project: root=%q", project.RootDir())
				}
			})
		}
	}
}

func TestSelectedActionDeclarationPreference(t *testing.T) {
	t.Parallel()
	for _, reverse := range []bool{false, true} {
		for _, tc := range []struct {
			name, manifest, config, rule, path, severity string
		}{
			{"stricter caller severity", "name: inner\ndescription: inner\nruns: {using: node24}\n", "overrides: [{includes: [inner/action.yml], lint: {rules: {correctness: {syntax-check: warn}}}}]", "syntax-check", "inner/action.yml", ""},
			{"malformed", "name: [\n", "", "syntax-check", "inner/action.yml", ""},
			{"malformed-declaration-disabled", "name: [\n", "overrides: [{includes: [inner/action.yml], lint: {rules: {correctness: {syntax-check: off}}}}]", "syntax-check", "inner/action.yml", ""},
		} {
			t.Run(fmt.Sprintf("%s/reverse=%t", tc.name, reverse), func(t *testing.T) {
				t.Parallel()
				root := t.TempDir()
				cfg, err := checking.ConfigurationRules().ParseConfig([]byte(tc.config))
				if err != nil {
					t.Fatal(err)
				}
				project := workspace.Identity(root)
				workflow := "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v6\n      - uses: ./inner\npermissions: {}\n"
				sources := []workspace.InputFile{
					{Path: "ci.yml", Content: []byte(workflow), Project: project, Config: cfg},
					{Path: "inner/action.yml", Content: []byte(tc.manifest), Project: project, Config: cfg},
				}
				if reverse {
					sources[0], sources[1] = sources[1], sources[0]
				}
				result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: root}, sources)
				if err != nil {
					t.Fatal(err)
				}
				if len(result.Diagnostics) != 1 {
					t.Fatalf("want exactly one visible finding, got %+v", result.Diagnostics)
				}
				d := result.Diagnostics[0]
				if d.Rule != tc.rule || filepath.ToSlash(d.Path) != tc.path || string(d.Severity) != tc.severity {
					t.Fatalf("want %s at %s with severity %q, got %+v", tc.rule, tc.path, tc.severity, d)
				}
			})
		}
	}
}
