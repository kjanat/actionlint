package checking_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
)

func manifestCheckResults(t *testing.T, root string, paths ...string) []string {
	t.Helper()
	result, err := checking.Check(t.Context(), checking.Options{WorkingDir: root}, checkrequest.Request{Kind: checkrequest.Files, Paths: paths})
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(result.Diagnostics))
	for _, d := range result.Diagnostics {
		got = append(got, fmt.Sprintf("%s:%d %s/%s %s", filepath.ToSlash(d.Path), d.Start.Line, d.Rule, d.Code, d.Severity.Effective()))
	}
	slices.Sort(got)
	return got
}

func TestManifestSuppressionAppliesAtTheReportedLineForEveryInputSet(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, manifest string
		want           []string
	}{
		{
			name:     "comment on the reported line",
			manifest: "name: inner\ndescription: test\nruns:\n  using: composite # actionlint:ignore syntax-check -- covered\n",
			want:     []string{},
		},
		{
			name:     "comment on the line above",
			manifest: "name: inner\ndescription: test\nruns: # actionlint:ignore syntax-check -- covered\n  using: composite\n",
			want:     []string{"inner/action.yml:3 unused-suppression/ info", "inner/action.yml:4 syntax-check/missing-field error"},
		},
	} {
		for _, inputs := range []string{"manifest", "caller", "both"} {
			t.Run(tc.name+"/"+inputs, func(t *testing.T) {
				t.Parallel()
				root, _ := executableFixture(t)
				writeFixture(t, root, ".github/actionlint.yaml", "tools: {shellcheck: false, ruff: false}\n")
				manifest := writeFixture(t, root, "inner/action.yml", tc.manifest)
				caller := writeFixture(t, root, ".github/workflows/caller.yml", "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: $/inner\npermissions: {}\n")
				paths := map[string][]string{"manifest": {manifest}, "caller": {caller}, "both": {caller, manifest}}[inputs]
				if got := manifestCheckResults(t, root, paths...); !slices.Equal(got, tc.want) {
					t.Fatalf("got %q, want %q", got, tc.want)
				}
			})
		}
	}
}

func TestManifestFindingKeepsTheStricterSeverityOfItsCallerAndItsOverride(t *testing.T) {
	t.Parallel()
	for _, order := range []string{"caller first", "manifest first"} {
		t.Run(order, func(t *testing.T) {
			t.Parallel()
			root, _ := executableFixture(t)
			writeFixture(t, root, ".github/actionlint.yaml", "tools: {shellcheck: false, ruff: false}\nlint: {rules: {correctness: {syntax-check: error}}}\noverrides:\n  - includes: ['inner/action.yml']\n    lint: {rules: {correctness: {syntax-check: warn}}}\n")
			manifest := writeFixture(t, root, "inner/action.yml", "name: inner\ndescription: test\nruns:\n  using: composite\n")
			caller := writeFixture(t, root, ".github/workflows/caller.yml", "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: $/inner\npermissions: {}\n")
			paths := []string{caller, manifest}
			if order == "manifest first" {
				paths = []string{manifest, caller}
			}
			want := []string{"inner/action.yml:4 syntax-check/missing-field error"}
			if got := manifestCheckResults(t, root, caller); !slices.Equal(got, want) {
				t.Fatalf("caller alone: got %q, want %q", got, want)
			}
			if got := manifestCheckResults(t, root, paths...); !slices.Equal(got, want) {
				t.Fatalf("both: got %q, want %q", got, want)
			}
		})
	}
}
