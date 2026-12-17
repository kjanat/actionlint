package workflow_test

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/checking/scriptanalysis/registry"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/finding"

	"golang.org/x/sys/execabs"
)

func TestLinterMissingLocalAction(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	proj := workspace.Identity(root)
	const beforeCheckout, unresolved = "local-action-before-checkout", ""
	for _, tc := range []struct {
		steps string
		want  []string
	}{
		{"      - uses: ./missing\n      - uses: ./missing\n      - uses: $/missing\n", []string{"6:15 " + beforeCheckout, "7:15 " + beforeCheckout, "8:15 " + unresolved}},
		{"      - uses: actions/setup-node@v6\n      - uses: ./missing\n", []string{"7:15 " + unresolved}},
		{"      - uses: ./missing # actionlint:ignore missing-local-action -- downloaded at runtime\n", nil},
		{"      - uses: ./missing\n        id: missing\n", []string{"6:15 " + beforeCheckout}},
		{"      - uses: ./missing # actionlint:ignore missing-local-action -- downloaded at runtime\n        id: missing\n", nil},
	} {
		request := checking.Options{}
		var requestSources []workspace.InputFile
		lConfig, err := checking.ConfigurationRules().ParseConfig([]byte("lint: {rules: {disable: [workspace-relative-uses]}}"))
		if err != nil {
			t.Fatal(err)
		}
		source := "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n" + tc.steps + "permissions: {}\n"
		requestSources = []workspace.InputFile{{Path: "test.yaml", InputPath: "test.yaml", Content: []byte(source), Project: proj, Config: lConfig}}
		errs, err := testutil.Diagnostics(checking.Analyze(t.Context(), request, requestSources))
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, diagnostic := range errs {
			wantMessage := "has no action.yml, action.yaml"
			if diagnostic.Code == beforeCheckout {
				wantMessage = `"./missing" runs from the runner workspace, and no earlier step checks out a repository, so the runner finds no action there`
			}
			if diagnostic.Rule != "missing-local-action" || !strings.Contains(diagnostic.Message, wantMessage) {
				t.Fatalf("unexpected diagnostic: %+v", diagnostic)
			}
			got = append(got, fmt.Sprintf("%d:%d %s", diagnostic.Start.Line, diagnostic.Start.Column, diagnostic.Code))
		}
		if !slices.Equal(got, tc.want) {
			t.Fatalf("got %q, want %q", got, tc.want)
		}
	}
}

func TestMissingLocalActionRuleSelection(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		rules string
		want  []string
	}{
		{"invalid-action-reference: off", []string{"6:15 missing-local-action/local-action-before-checkout"}},
		{"workspace-relative-uses: off", []string{"6:15 missing-local-action/local-action-before-checkout", "7:15 invalid-action-reference/invalid-reference"}},
		{"missing-local-action: off", []string{"7:15 invalid-action-reference/invalid-reference"}},
	} {
		t.Run(tc.rules, func(t *testing.T) {
			t.Parallel()
			cfg, err := checking.ConfigurationRules().ParseConfig([]byte("lint: {rules: {correctness: {" + tc.rules + "}}}"))
			if err != nil {
				t.Fatal(err)
			}
			request := checking.Options{}
			var requestSources []workspace.InputFile
			lConfig := cfg
			source := "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: ./missing\n      - uses: invalid\npermissions: {}\n"
			requestSources = []workspace.InputFile{{Path: "workflow.yml", InputPath: "workflow.yml", Content: []byte(source), Project: workspace.Identity(t.TempDir()), Config: lConfig}}
			findings, err := testutil.Diagnostics(checking.Analyze(t.Context(), request, requestSources))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, finding := range findings {
				got = append(got, fmt.Sprintf("%d:%d %s/%s", finding.Start.Line, finding.Start.Column, finding.Rule, finding.Code))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestWorkflowFixturesOK(t *testing.T) {
	t.Parallel()
	dir := filepath.Join("internal", "development", "tests", "integration", "workflow", "testdata", "ok")

	es, err := os.ReadDir(dir)
	if err != nil {
		panic(err)
	}

	fs := make([]string, 0, len(es))
	for _, e := range es {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		if strings.HasSuffix(n, ".yaml") || strings.HasSuffix(n, ".yml") {
			fs = append(fs, filepath.Join(dir, n))
		}
	}

	proj := workspace.Identity(dir)
	shellcheck, _ := execabs.LookPath("shellcheck")

	for _, f := range fs {
		t.Run(filepath.Base(f), func(t *testing.T) {
			t.Parallel()
			if strings.Contains(f, "shellcheck") && shellcheck == "" {
				t.Skip("skipping", f, "because \"shellcheck\" command does not exist in system")
			}

			request := testutil.WithFixtureKnowledge(t, checking.Options{Tools: registry.Registrations(registry.ToolSelections{"shellcheck": {Command: shellcheck}})})
			requestSources := testutil.FixtureSources(t, []string{f}, proj, &configuration.Config{})
			errs, err := testutil.Diagnostics(checking.Analyze(t.Context(), request, requestSources))
			if err != nil {
				t.Fatal(err)
			}
			if len(errs) > 0 {
				t.Fatal(errs)
			}
		})
	}
}

func testFindAllWorkflowsInDir(subdir string) (string, []string, error) {
	dir := filepath.Join("internal", "development", "tests", "integration", "workflow", "testdata", subdir)

	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", nil, err
	}

	fs := make([]string, 0, len(entries))
	for _, info := range entries {
		if info.IsDir() {
			continue
		}
		n := info.Name()
		if strings.HasSuffix(n, ".yaml") || strings.HasSuffix(n, ".yml") {
			fs = append(fs, filepath.Join(dir, n))
		}
	}

	return dir, fs, nil
}

func checkErrors(t *testing.T, outfile string, errs []results.Diagnostic) {
	t.Helper()
	t.Logf("Checking %d errors with %q", len(errs), outfile)
	for i, err := range errs {
		t.Logf("  Error[%d]: %s", i, formatDiagnostic(err))
	}

	expected := []string{}
	{
		f, err := os.Open(outfile)
		if err != nil {
			panic(err)
		}
		s := bufio.NewScanner(f)
		for s.Scan() {
			expected = append(expected, s.Text())
		}
		if err := s.Err(); err != nil {
			panic(err)
		}
	}

	slices.SortFunc(errs, func(a, b results.Diagnostic) int {
		return finding.Compare(finding.FromDiagnostic(a), finding.FromDiagnostic(b))
	})

	if len(errs) != len(expected) {
		ms := make([]string, 0, len(errs))
		for _, err := range errs {
			ms = append(ms, formatDiagnostic(err))
		}
		t.Fatalf("%d errors are expected but actually got %d errors:\n%v", len(expected), len(errs), strings.Join(ms, "\n"))
	}

	for i := range errs {
		errs[i].Path = filepath.ToSlash(errs[i].Path) // For Windows
		want, have := expected[i], formatDiagnostic(errs[i])
		if strings.HasPrefix(want, "/") && strings.HasSuffix(want, "/") {
			want := regexp.MustCompile(want[1 : len(want)-1])
			if !want.MatchString(have) {
				t.Errorf(`error message mismatch at %dth error does not match to regular expression
  want: /%s/
  have: %q`, i+1, want, have)
			}
		} else if want != have {
			t.Errorf(`error message mismatch at %dth error does not match exactly
  want: %q
  have: %q`, i+1, want, have)
		}
	}
}

func TestWorkflowFixtureDiagnostics(t *testing.T) {
	t.Parallel()
	for _, subdir := range []string{"examples", "err"} {
		dir, infiles, err := testFindAllWorkflowsInDir(subdir)
		if err != nil {
			panic(err)
		}

		proj := workspace.Identity(dir)

		shellcheck := ""
		if p, err := execabs.LookPath("shellcheck"); err == nil {
			shellcheck = p
		}

		for _, infile := range infiles {
			base := strings.TrimSuffix(infile, filepath.Ext(infile))
			testName := filepath.Base(base)
			t.Run(subdir+"/"+testName, func(t *testing.T) {
				t.Parallel()
				t.Log("Linting workflow file", infile)
				b, err := os.ReadFile(infile)
				if err != nil {
					panic(err)
				}

				tool := ""
				if strings.Contains(testName, "shellcheck") {
					if shellcheck == "" {
						t.Skip("ShellCheck required")
					}
					tool = shellcheck
				}
				request := testutil.WithFixtureKnowledge(t, checking.Options{Tools: registry.Registrations(registry.ToolSelections{"shellcheck": {Command: tool}})})
				requestSources := []workspace.InputFile{{Path: "test.yaml", Content: b, Project: proj, Config: &configuration.Config{}}}
				errs, err := testutil.Diagnostics(checking.Analyze(t.Context(), request, requestSources))
				if err != nil {
					t.Fatal(err)
				}

				checkErrors(t, base+".out", errs)
			})
		}
	}
}

func TestWorkflowFixturesBatch(t *testing.T) {
	t.Parallel()
	shellcheck, err := execabs.LookPath("shellcheck")
	if err != nil {
		t.Skipf("shellcheck is not found: %s", err)
	}

	dir, files, err := testFindAllWorkflowsInDir("examples")
	if err != nil {
		panic(err)
	}

	// Root directory must be internal/development/tests/integration/workflow/testdata/examples/. Some workflow assumes it.
	proj := workspace.Identity(dir)

	_, fs, err := testFindAllWorkflowsInDir("err")
	if err != nil {
		panic(err)
	}
	files = append(files, fs...)

	request := testutil.WithFixtureKnowledge(t, checking.Options{Tools: registry.Registrations(registry.ToolSelections{"shellcheck": {Command: shellcheck}})})
	requestSources := testutil.FixtureSources(t, files, proj, &configuration.Config{})
	errs, err := testutil.Diagnostics(checking.Analyze(t.Context(), request, requestSources))
	if err != nil {
		t.Fatal(err)
	}

	findingsInCalledLocalAction := map[string]string{
		filepath.Join(dir, "action_metadata_syntax_validation.yaml"): filepath.Join(dir, ".github", "actions", "my-invalid-action", "action.yml"),
	}
CheckFiles:
	for _, f := range files {
		reported := f
		if manifest, moved := findingsInCalledLocalAction[f]; moved {
			reported = manifest
		}
		for _, e := range errs {
			if e.Path == reported {
				continue CheckFiles
			}
		}
		if !strings.Contains(f, "pyflakes") && !strings.Contains(f, "shellcheck") {
			t.Errorf("Workflow %q caused no error: %v", f, errs)
		}
	}
}

func TestProjectWorkflowFixtures(t *testing.T) {
	t.Parallel()
	root := filepath.Join("internal", "development", "tests", "integration", "workflow", "testdata", "projects")
	entries, err := os.ReadDir(root)
	if err != nil {
		panic(err)
	}

	for _, info := range entries {
		if !info.IsDir() {
			continue
		}

		name := info.Name()
		t.Run("project/"+name, func(t *testing.T) {
			t.Parallel()
			repo := filepath.Join(root, name)
			t.Log("Linting project at", repo)

			opts := workspace.Options{
				WorkingDir: repo, Rules: checking.ConfigurationRules(),
			}
			cfg := filepath.Join(repo, "actionlint.yaml")
			if _, err := os.Stat(cfg); err == nil {
				opts.ConfigFile = "actionlint.yaml"
			}
			session, err := workspace.New(t.Context(), opts)
			if err != nil {
				t.Fatal(err)
			}

			proj := workspace.Identity(repo)
			selection, err := session.Directory(projectWorkflowsDirectory(repo), proj)
			if err != nil {
				t.Fatal(err)
			}
			cwd, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			errs, err := testutil.Diagnostics(checking.Analyze(t.Context(), testutil.WithFixtureKnowledge(t, checking.Options{WorkingDir: cwd}), selection.Sources))
			if err != nil {
				t.Fatal(err)
			}

			checkErrors(t, repo+".out", errs)
		})
	}
}

func projectWorkflowsDirectory(repo string) string {
	directory := filepath.Join(repo, "workflows")
	if _, err := os.Stat(directory); err == nil {
		return directory
	}
	return filepath.Join(repo, ".github", "workflows")
}

func formatDiagnostic(d results.Diagnostic) string {
	return fmt.Sprintf("%s:%d:%d: %s [%s]", d.Path, d.Start.Line, d.Start.Column, d.Message, d.Rule)
}
