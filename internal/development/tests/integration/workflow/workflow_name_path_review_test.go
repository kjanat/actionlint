package workflow_test

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
)

func TestWorkflowRunSymlinkCheckout(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	realRoot := filepath.Join(base, "checkout")
	fixturefiles.Write(t, realRoot, ".github/workflows/build.yml", "name: [\n")
	alias := filepath.Join(base, "linked-checkout")
	if err := os.Symlink(realRoot, alias); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	for _, roots := range [][2]string{{realRoot, alias}, {alias, realRoot}} {
		for _, name := range []string{"New", "Missing"} {
			t.Run(roots[0]+name, func(t *testing.T) {
				t.Parallel()
				project := workspace.Identity(roots[1])
				consumer := "on: {workflow_run: {workflows: [" + name + `], types: [completed]}}
jobs:
  test:
    runs-on: ubuntu-latest
    steps: [{run: echo ok}]
permissions: {}
`
				result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: roots[0]}, []workspace.InputFile{
					{Path: ".github/workflows/build.yml", Content: []byte("name: New\n" + testutil.GoodWorkflow), Project: project},
					{Path: ".github/workflows/consumer.yml", Content: []byte(consumer), Project: project},
				})
				want := 0
				if name == "Missing" {
					want = 1
				}
				if err != nil || len(result.Diagnostics) != want || want == 1 && result.Diagnostics[0].Rule != "workflow-run-names" {
					t.Fatalf("got %+v, %v; want %d findings", result.Diagnostics, err, want)
				}
				if !slices.Contains(result.Inputs, filepath.Join(roots[0], ".github/workflows/build.yml")) {
					t.Fatalf("original overlay path missing from inputs: %v", result.Inputs)
				}
			})
		}
	}
}

func TestWorkflowRunPatternLineBreaks(t *testing.T) {
	t.Parallel()
	for _, pattern := range []string{"Build\nCI", "Build\rCI", "Build\r\nCI", "!Build\nCI", "Build\\\nCI", "\nBuild", "Build\r"} {
		for _, ending := range []string{"\n", "\r\n"} {
			t.Run(strconv.Quote(pattern)+strconv.Quote(ending), func(t *testing.T) {
				t.Parallel()
				root := t.TempDir()
				rule := "workflow-run-names"
				if strings.HasPrefix(pattern, "!") {
					rule = "glob"
				}
				source := `on:
  workflow_run:
    workflows: [` + strconv.Quote(pattern) + `]
    types: [completed]
jobs:
  test:
    runs-on: ubuntu-latest
    steps: [{run: echo ok}]
permissions: {}
`
				result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: root}, []workspace.InputFile{{Path: ".github/workflows/consumer.yml", Content: []byte(strings.ReplaceAll(source, "\n", ending)), Project: workspace.Identity(root)}})
				if err != nil || len(result.Diagnostics) != 1 || result.Diagnostics[0].Rule != rule || result.Diagnostics[0].Start.Line != 3 {
					t.Fatalf("expected %s finding on line 3: %v, %v", rule, result.Diagnostics, err)
				}
			})
		}
	}
}

func TestWorkflowRunPatternScalarLineBreaks(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, scalar, rule string
	}{
		{"literal expression", strconv.Quote("${{ 'Build\nCI' }}"), "workflow-run-names"},
		{"negative literal expression", strconv.Quote("${{ '!Build\rCI' }}"), "glob"},
		{"literal block", "|-\n        Build\n        CI", "workflow-run-names"},
		{"folded block", ">-\n        Build\n        CI", ""},
		{"escaped backslash", `'Build\nCI'`, ""},
	} {
		for _, ending := range []string{"\n", "\r\n"} {
			t.Run(tc.name+strconv.Quote(ending), func(t *testing.T) {
				t.Parallel()
				root := t.TempDir()
				project := workspace.Identity(root)
				source := `on:
  workflow_run:
    workflows:
      - ` + tc.scalar + `
    types: [completed]
jobs:
  test:
    runs-on: ubuntu-latest
    steps: [{run: echo ok}]
permissions: {}
`
				result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: root}, []workspace.InputFile{
					{Path: ".github/workflows/consumer.yml", Content: []byte(strings.ReplaceAll(source, "\n", ending)), Project: project},
					{Path: ".github/workflows/build.yml", Content: []byte("name: Build CI\n" + testutil.GoodWorkflow), Project: project},
					{Path: ".github/workflows/backslash.yml", Content: []byte("name: 'Build\\nCI'\n" + testutil.GoodWorkflow), Project: project},
				})
				want := 0
				if tc.rule != "" {
					want = 1
				}
				if err != nil || len(result.Diagnostics) != want || want > 0 && (result.Diagnostics[0].Rule != tc.rule || result.Diagnostics[0].Start.Line != 4) {
					t.Fatalf("expected %d %s findings at line 4: %v, %v", want, tc.rule, result.Diagnostics, err)
				}
			})
		}
	}
}
