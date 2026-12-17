package workflow_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
	"actionlint.kjanat.dev/v2/internal/integrations/network"
)

func findingsOfTheWorkflowFile(t *testing.T, root, workflowPath string) []string {
	t.Helper()
	result, err := checking.Check(t.Context(), checking.Options{WorkingDir: root}, checkrequest.Request{Kind: checkrequest.Files, Paths: []string{filepath.Join(root, filepath.FromSlash(workflowPath))}})
	if err != nil {
		t.Fatal(err)
	}
	var reported []string
	for _, diagnostic := range result.Diagnostics {
		reported = append(reported, fmt.Sprintf("%s:%d:%d %s", filepath.ToSlash(diagnostic.Path), diagnostic.Start.Line, diagnostic.Start.Column, diagnostic.Rule))
	}
	return reported
}

func TestLocalCallsOfAFileInTheWorkflowsDirectoryAreCheckedWithAndWithoutAGitDirectory(t *testing.T) {
	t.Parallel()
	const callerOfAWorkflow = "on: push\npermissions: {}\njobs:\n  call:\n    uses: ./.github/workflows/callee.yml\n"
	const callerOfAnAction = "on: push\npermissions: {}\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v6\n      - uses: ./local-action\n"
	for _, tc := range []struct {
		name, caller string
		otherFiles   map[string]string
		want         []string
	}{
		{name: "the called workflow file is absent", caller: callerOfAWorkflow, want: []string{".github/workflows/caller.yml:5:11 workflow-call"}},
		{
			name: "the called workflow requires an input", caller: callerOfAWorkflow,
			otherFiles: map[string]string{".github/workflows/callee.yml": "on:\n  workflow_call:\n    inputs:\n      level:\n        type: number\n        required: true\npermissions: {}\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v6\n"},
			want:       []string{".github/workflows/caller.yml:5:11 workflow-call"},
		},
		{name: "the local action directory is absent", caller: callerOfAnAction, want: []string{".github/workflows/caller.yml:8:15 missing-local-action"}},
		{
			name: "the local action requires an input", caller: callerOfAnAction,
			otherFiles: map[string]string{"local-action/action.yml": "name: local\ndescription: local\ninputs:\n  level:\n    required: true\nruns:\n  using: composite\n  steps:\n    - uses: actions/checkout@v6\n"},
			want:       []string{".github/workflows/caller.yml:8:15 required-input"},
		},
	} {
		for _, gitDirectory := range []string{"without a Git directory", "with a Git directory"} {
			t.Run(tc.name+" "+gitDirectory, func(t *testing.T) {
				t.Parallel()
				root := t.TempDir()
				if gitDirectory == "with a Git directory" {
					fixturefiles.Write(t, root, ".git/HEAD", "ref: refs/heads/main\n")
				}
				fixturefiles.Write(t, root, ".github/workflows/caller.yml", tc.caller)
				for path, content := range tc.otherFiles {
					fixturefiles.Write(t, root, path, content)
				}
				if reported := findingsOfTheWorkflowFile(t, root, ".github/workflows/caller.yml"); !slices.Equal(reported, tc.want) {
					t.Fatalf("got %q, want %q", reported, tc.want)
				}
			})
		}
	}
}

func TestLocalCallWithoutAProjectRootIsNamedInAWarning(t *testing.T) {
	t.Parallel()
	const caller = "on: push\npermissions: {}\njobs:\n  call:\n    uses: ./.github/workflows/callee.yml\n"
	const warning = `local call "./.github/workflows/callee.yml" not checked: no project root`
	for _, tc := range []struct {
		name    string
		request func(root string) checkrequest.Request
	}{
		{"a file outside .github/workflows", func(root string) checkrequest.Request {
			return checkrequest.Request{Kind: checkrequest.Files, Paths: []string{fixturefiles.Write(t, root, "workflows/caller.yml", caller)}}
		}},
		{"standard input", func(string) checkrequest.Request {
			return checkrequest.Request{Kind: checkrequest.Stdin, Name: "caller.yml", Reader: strings.NewReader(caller)}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			ctx, session := network.WithSession(t.Context(), network.Options{Offline: true})
			result, err := checking.Check(ctx, checking.Options{WorkingDir: root}, tc.request(root))
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Diagnostics) != 0 {
				t.Fatalf("got findings %v, want none", result.Diagnostics)
			}
			if warnings := session.Warnings(); !slices.Equal(warnings, []string{warning}) {
				t.Fatalf("got warnings %q, want %q", warnings, []string{warning})
			}
		})
	}
}
