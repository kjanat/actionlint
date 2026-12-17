package workflow_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/references/reusableworkflows"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
)

const callerOfVersionOutput = `on: push
jobs:
  call:
    uses: ./.github/workflows/called.yml
permissions: {}
`

// Runs 49750411848 and 49750412345 of kjanat/actionlint-rs measured the first two callees. Run
// 49801519262 measured the flow event key with a colon.
func TestCallOfAWorkflowThatGitHubRejectsAtLoad(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, called string
		want         []string
	}{
		{
			name: "unknown context in an output value",
			called: `on:
  workflow_call:
    outputs:
      version:
        value: ${{ outputs.version }}
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
permissions: {}
`,
			want: []string{`caller.yml:4:11: reusable workflow "./.github/workflows/called.yml" has an error that GitHub rejects at load, and GitHub rejects the workflow that calls it. line:5, column:20: undefined variable "outputs". available variables are "env", "github", "inputs", "job", "jobs", "matrix", "needs", "runner", "secrets", "steps", "strategy", "vars" [workflow-call]`},
		},
		{
			name: "job output in an output value",
			called: `on:
  workflow_call:
    outputs:
      version:
        value: ${{ jobs.test.outputs.version }}
jobs:
  test:
    runs-on: ubuntu-latest
    outputs:
      version: ${{ steps.v.outputs.version }}
    steps:
      - run: echo
        id: v
permissions: {}
`,
			want: []string{},
		},
		{
			name: "unknown key at the workflow root",
			called: `on: workflow_call
bogus: 1
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
permissions: {}
`,
			want: []string{`caller.yml:4:11: reusable workflow "./.github/workflows/called.yml" has an error that GitHub rejects at load, and GitHub rejects the workflow that calls it. line:2, column:1: unexpected key "bogus" for "workflow" section. expected one of "cache-mode", "concurrency", "defaults", "description", "env", "jobs", "name", "on", "permissions", "run-name" [workflow-call]`},
		},
		{
			name: "unknown key on a step",
			called: `on: workflow_call
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
        bogus: 1
permissions: {}
`,
			want: []string{`caller.yml:4:11: reusable workflow "./.github/workflows/called.yml" has an error that GitHub rejects at load, and GitHub rejects the workflow that calls it. line:7, column:9: unexpected key "bogus" for step to run shell command. expected one of "background", "continue-on-error", "env", "id", "if", "name", "run", "shell", "timeout-minutes", "working-directory" [workflow-call]`},
		},
		{
			name: "unknown key under an event",
			called: `on:
  workflow_call:
  push:
    bogus: [a]
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
permissions: {}
`,
			want: []string{},
		},
		{
			name: "expression longer than 21000 characters",
			called: `on: workflow_call
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo ${{ '` + strings.Repeat("x", 20999) + `' }}
permissions: {}
`,
			want: []string{`caller.yml:4:11: reusable workflow "./.github/workflows/called.yml" has an error that GitHub rejects at load, and GitHub rejects the workflow that calls it. line:6, column:19: the expression is 21001 characters long, and GitHub rejects an expression longer than 21000 characters when it loads the workflow [workflow-call]`},
		},
		{
			name: "flow event key with a colon",
			called: `on: {workflow_call: {}, pull_request:}
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
permissions: {}
`,
			want: []string{`caller.yml:4:11: reusable workflow "./.github/workflows/called.yml" has an error that GitHub rejects at load, and GitHub rejects the workflow that calls it. line:1, column:25: unknown Webhook event "pull_request:" [workflow-call]`},
		},
		{
			name: "input default that fails the run at startup",
			called: `on:
  workflow_call:
    inputs:
      count:
        type: number
        default: ${{ 'text' }}
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
permissions: {}
`,
			want: []string{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			fixturefiles.Write(t, root, ".github/workflows/called.yml", tc.called)
			result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: root}, []workspace.InputFile{{Path: "caller.yml", Content: []byte(callerOfVersionOutput), Project: workspace.Identity(root)}})
			if err != nil {
				t.Fatal(err)
			}
			got := make([]string, 0, len(result.Diagnostics))
			for _, diagnostic := range result.Diagnostics {
				got = append(got, formatDiagnostic(diagnostic.Diagnostic))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("findings differ\n got: %q\nwant: %q", got, tc.want)
			}
		})
	}
}

// GitHub rejected the entry file of run 49801519527 of kjanat/actionlint-rs: "error parsing called
// workflow ... -> wrapper -> callee: (Line: 2, Col: 1): Unexpected value 'bogus'". It ran the
// control of run 49801519941.
func TestCallThroughAWrapperOfAWorkflowThatGitHubRejectsAtLoad(t *testing.T) {
	t.Parallel()
	const wrapper = `on: workflow_call
jobs:
  wrapper:
    uses: ./.github/workflows/broken.yml
permissions: {}
`
	for _, tc := range []struct {
		name, broken string
		want         []string
	}{
		{
			name: "unknown key at the workflow root",
			broken: `on: workflow_call
bogus: 1
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
permissions: {}
`,
			want: []string{`caller.yml:4:11: reusable workflow "./.github/workflows/called.yml" leads to "./.github/workflows/broken.yml", which has an error that GitHub rejects at load, and GitHub rejects the workflow that calls it. line:2, column:1: unexpected key "bogus" for "workflow" section. expected one of "cache-mode", "concurrency", "defaults", "description", "env", "jobs", "name", "on", "permissions", "run-name" [workflow-call]`},
		},
		{
			name: "valid callee",
			broken: `on: workflow_call
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
permissions: {}
`,
			want: []string{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			fixturefiles.Write(t, root, ".github/workflows/called.yml", wrapper)
			fixturefiles.Write(t, root, ".github/workflows/broken.yml", tc.broken)
			result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: root}, []workspace.InputFile{{Path: "caller.yml", Content: []byte(callerOfVersionOutput), Project: workspace.Identity(root)}})
			if err != nil {
				t.Fatal(err)
			}
			got := make([]string, 0, len(result.Diagnostics))
			for _, diagnostic := range result.Diagnostics {
				got = append(got, formatDiagnostic(diagnostic.Diagnostic))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("findings differ\n got: %q\nwant: %q", got, tc.want)
			}
		})
	}
}

type remoteWorkflowFiles map[string]string

func (files remoteWorkflowFiles) LookupWorkflow(_ context.Context, spec string) (reusableworkflows.RemoteFile, error) {
	return reusableworkflows.NewRemoteFile(spec, strings.Repeat("a", 40), []byte(files[spec]))
}

// A local reference in a remote workflow names a file of the remote repository, so a rejected
// local file at the same path in the caller's repository says nothing about the remote call. The
// local call of that file still reports the rejection.
func TestRemoteCallIgnoresALocalFileAtTheSamePathAsItsNestedCall(t *testing.T) {
	t.Parallel()
	const (
		spec   = "example/workflows/.github/workflows/remote.yml@v1"
		caller = `on: push
jobs:
  local:
    uses: ./.github/workflows/nested.yml
  remote:
    uses: example/workflows/.github/workflows/remote.yml@v1
permissions: {}
`
	)
	remote := remoteWorkflowFiles{spec: `on: workflow_call
jobs:
  nested:
    uses: ./.github/workflows/nested.yml
permissions: {}
`}
	root := t.TempDir()
	fixturefiles.Write(t, root, ".github/workflows/nested.yml", `on: workflow_call
bogus: 1
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
permissions: {}
`)
	result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: root, RemoteWorkflows: remote}, []workspace.InputFile{{Path: "caller.yml", Content: []byte(caller), Project: workspace.Identity(root)}})
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, diagnostic := range result.Diagnostics {
		if finding := formatDiagnostic(diagnostic.Diagnostic); strings.Contains(finding, "[workflow-call]") {
			got = append(got, finding)
		}
	}
	want := []string{`caller.yml:4:11: reusable workflow "./.github/workflows/nested.yml" has an error that GitHub rejects at load, and GitHub rejects the workflow that calls it. line:2, column:1: unexpected key "bogus" for "workflow" section. expected one of "cache-mode", "concurrency", "defaults", "description", "env", "jobs", "name", "on", "permissions", "run-name" [workflow-call]`}
	if !slices.Equal(got, want) {
		t.Fatalf("findings differ\n got: %q\nwant: %q", got, want)
	}
}

func TestCallThroughAWrapperOfAFileOutsideTheWorkflowsDirectory(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	fixturefiles.Write(t, root, ".github/workflows/called.yml", `on: workflow_call
jobs:
  wrapper:
    uses: ./outside.yml
permissions: {}
`)
	fixturefiles.Write(t, root, "outside.yml", `on: workflow_call
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
permissions: {}
`)
	result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: root}, []workspace.InputFile{{Path: "caller.yml", Content: []byte(callerOfVersionOutput), Project: workspace.Identity(root)}})
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(result.Diagnostics))
	for _, diagnostic := range result.Diagnostics {
		got = append(got, formatDiagnostic(diagnostic.Diagnostic))
	}
	want := []string{`caller.yml:4:11: reusable workflow "./.github/workflows/called.yml" leads to a call of "./outside.yml", a file outside ".github/workflows", and GitHub rejects the workflow that calls it [workflow-call]`}
	if !slices.Equal(got, want) {
		t.Fatalf("findings differ\n got: %q\nwant: %q", got, want)
	}
}

func TestCallThroughAWrapperOfARemoteFileOutsideTheWorkflowsDirectory(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	fixturefiles.Write(t, root, ".github/workflows/called.yml", `on: workflow_call
jobs:
  wrapper:
    uses: owner/repo/workflows/build.yml@v1
permissions: {}
`)
	result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: root}, []workspace.InputFile{{Path: "caller.yml", Content: []byte(callerOfVersionOutput), Project: workspace.Identity(root)}})
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(result.Diagnostics))
	for _, diagnostic := range result.Diagnostics {
		got = append(got, formatDiagnostic(diagnostic.Diagnostic))
	}
	want := []string{`caller.yml:4:11: reusable workflow "./.github/workflows/called.yml" leads to a call of "owner/repo/workflows/build.yml@v1", a file outside ".github/workflows", and GitHub rejects the workflow that calls it [workflow-call]`}
	if !slices.Equal(got, want) {
		t.Fatalf("findings differ\n got: %q\nwant: %q", got, want)
	}
}

func TestRemoteCallOfAFileOutsideTheWorkflowsDirectoryOfItsRepository(t *testing.T) {
	t.Parallel()
	const spec = "example/workflows/.github/workflows/remote.yml@v1"
	remote := remoteWorkflowFiles{spec: `on: workflow_call
jobs:
  nested:
    uses: ./outside.yml
permissions: {}
`}
	result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: t.TempDir(), RemoteWorkflows: remote}, []workspace.InputFile{{Path: "caller.yml", Content: []byte(`on: push
jobs:
  remote:
    uses: example/workflows/.github/workflows/remote.yml@v1
permissions: {}
`)}})
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, diagnostic := range result.Diagnostics {
		if finding := formatDiagnostic(diagnostic.Diagnostic); strings.Contains(finding, "[workflow-call]") {
			got = append(got, finding)
		}
	}
	want := []string{`caller.yml:4:11: reusable workflow "example/workflows/.github/workflows/remote.yml@v1" leads to a call of "./outside.yml", a file outside ".github/workflows", and GitHub rejects the workflow that calls it [workflow-call]`}
	if !slices.Equal(got, want) {
		t.Fatalf("findings differ\n got: %q\nwant: %q", got, want)
	}
}
