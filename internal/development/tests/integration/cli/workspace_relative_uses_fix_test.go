package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestWorkspaceRelativeUsesFixKeepsTheWorkflowValid(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, directory, wantUses string
	}{
		{"plain directory", "packages/acme/build", "$/packages/acme/build"},
		{"directory with an at sign", "packages/@acme/build", "./packages/@acme/build"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for _, directory := range []string{".git", ".github/workflows", tc.directory} {
				if err := os.MkdirAll(filepath.Join(dir, directory), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			action := "name: build\ndescription: build\nruns:\n  using: composite\n  steps:\n    - run: echo\n      shell: bash\n"
			if err := os.WriteFile(filepath.Join(dir, tc.directory, "action.yml"), []byte(action), 0o600); err != nil {
				t.Fatal(err)
			}
			workflow := func(uses string) string {
				return "on: push\npermissions: {}\njobs:\n  build:\n    runs-on: self-hosted\n    steps:\n      - uses: " + uses + "\n"
			}
			path := filepath.Join(dir, ".github", "workflows", "build.yml")
			if err := os.WriteFile(path, []byte(workflow("./"+tc.directory)), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := testRunCommand("", "--offline", path); got.Status != 0 {
				t.Fatalf("check before the fix: %+v", got)
			}
			if got := testRunCommand("", "fix", "--offline", "--include-suggested", "--quiet", path); got.Status != 0 {
				t.Fatalf("fix: %+v", got)
			}
			written, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(written) != workflow(tc.wantUses) {
				t.Fatalf("fixed workflow:\n%s\nwant:\n%s", written, workflow(tc.wantUses))
			}
			if got := testRunCommand("", "--offline", path); got.Status != 0 {
				t.Fatalf("check after the fix: %+v", got)
			}
		})
	}
}

func manifestsWithSyntaxFindings(t *testing.T, dir, workflow string) []string {
	t.Helper()
	got := testRunCommand("", "--offline", "--format", "{{json .}}", workflow)
	var diagnostics []struct {
		Filepath string `json:"filepath"`
		Kind     string `json:"kind"`
	}
	if err := json.Unmarshal([]byte(got.Stdout), &diagnostics); err != nil {
		t.Fatalf("decode %q: %v", got.Stdout, err)
	}
	var manifests []string
	for _, diagnostic := range diagnostics {
		if diagnostic.Kind != "syntax-check" {
			continue
		}
		absolute, err := filepath.Abs(diagnostic.Filepath)
		if err != nil {
			t.Fatal(err)
		}
		relative, err := filepath.Rel(dir, absolute)
		if err != nil {
			t.Fatal(err)
		}
		manifests = append(manifests, filepath.ToSlash(relative))
	}
	return manifests
}

func TestWorkspaceRelativeUsesFixAfterACheckoutIntoADirectoryKeepsTheResolvedManifest(t *testing.T) {
	t.Parallel()
	const valid = "name: valid\ndescription: valid\nruns:\n  using: composite\n  steps:\n    - run: echo\n      shell: bash\n"
	const withoutSteps = "name: broken\ndescription: broken\nruns:\n  using: composite\n"
	workflow := func(uses string) string {
		return "on: push\npermissions: {}\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v6\n        with: {path: src}\n      - uses: " + uses + "\n"
	}
	for _, tc := range []struct {
		name, repositoryManifest, checkoutManifest string
		wantManifests                              []string
	}{
		{"defect in the repository directory", withoutSteps, valid, []string{"local/action.yml"}},
		{"defect in a directory named like the checkout", valid, withoutSteps, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for _, directory := range []string{".git", ".github/workflows", "local", "src/local"} {
				if err := os.MkdirAll(filepath.Join(dir, directory), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for name, content := range map[string]string{"local/action.yml": tc.repositoryManifest, "src/local/action.yml": tc.checkoutManifest} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(dir, ".github", "workflows", "build.yml")
			if err := os.WriteFile(path, []byte(workflow("./src/local")), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := manifestsWithSyntaxFindings(t, dir, path); !slices.Equal(got, tc.wantManifests) {
				t.Fatalf("before the fix, manifests with findings %q, want %q", got, tc.wantManifests)
			}
			if got := testRunCommand("", "fix", "--offline", "--include-suggested", "--quiet", path); got.Status > 1 {
				t.Fatalf("fix: %+v", got)
			}
			written, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(written) != workflow("$/local") {
				t.Fatalf("fixed workflow:\n%s\nwant:\n%s", written, workflow("$/local"))
			}
			if got := manifestsWithSyntaxFindings(t, dir, path); !slices.Equal(got, tc.wantManifests) {
				t.Fatalf("after the fix, manifests with findings %q, want %q", got, tc.wantManifests)
			}
		})
	}
}

func TestWorkspaceRelativeUsesFixLeavesAScalarThatAnotherKeyRepeats(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, steps, fixed string
	}{
		{
			name:  "uses repeats the working directory",
			steps: "      - run: echo ok\n        working-directory: &src ./local\n      - uses: *src\n",
		},
		{
			name:  "working directory repeats uses",
			steps: "      - uses: &src ./local\n      - run: echo ok\n        working-directory: *src\n",
		},
		{
			name:  "uses repeats uses",
			steps: "      - uses: &src ./local\n      - uses: *src\n",
			fixed: "      - uses: &src $/local\n      - uses: *src\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for _, directory := range []string{".git", ".github/workflows", "local"} {
				if err := os.MkdirAll(filepath.Join(dir, directory), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			action := "name: build\ndescription: build\nruns:\n  using: composite\n  steps:\n    - run: echo\n      shell: bash\n"
			if err := os.WriteFile(filepath.Join(dir, "local", "action.yml"), []byte(action), 0o600); err != nil {
				t.Fatal(err)
			}
			workflow := func(steps string) string {
				return "on: push\npermissions: {}\njobs:\n  build:\n    runs-on: self-hosted\n    steps:\n" + steps
			}
			path := filepath.Join(dir, ".github", "workflows", "build.yml")
			if err := os.WriteFile(path, []byte(workflow(tc.steps)), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := testRunCommand("", "fix", "--offline", "--include-suggested", "--quiet", path); got.Status != 0 {
				t.Fatalf("fix: %+v", got)
			}
			written, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			want := tc.steps
			if tc.fixed != "" {
				want = tc.fixed
			}
			if string(written) != workflow(want) {
				t.Fatalf("fixed workflow:\n%s\nwant:\n%s", written, workflow(want))
			}
			if got := testRunCommand("", "--offline", path); got.Status != 0 {
				t.Fatalf("check after the fix: %+v", got)
			}
		})
	}
}
