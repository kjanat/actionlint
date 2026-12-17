package correctness

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/input/references/reusableworkflows"
	"actionlint.kjanat.dev/v2/internal/model/calls"
	"actionlint.kjanat.dev/v2/internal/model/repository"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"
)

func TestWorkflowCallCallbacksUseCapturedDefaultsIndependently(t *testing.T) {
	t.Parallel()
	const source = `on: push
permissions: {}
jobs:
  allowed:
    permissions: write-all
    uses: ./.github/workflows/callee.yml
  inherited:
    uses: ./.github/workflows/callee.yml
`
	decoded, errors := parser.ParseWorkflow([]byte(source))
	if len(errors) != 0 {
		t.Fatal(errors)
	}
	workflow := workflows.Bind("caller", source, decoded, false, "").Workflow()
	allowed, _ := workflow.Job("allowed")
	inherited, _ := workflow.Job("inherited")
	root := t.TempDir()
	cache := reusableworkflows.NewMetadataCache(root, nil)
	cache.Store("./.github/workflows/callee.yml", &calls.Metadata{JobPermissions: map[string]calls.PermissionScopeLevels{
		"nested": {"contents": calls.PermissionLevelWrite},
	}})
	var messages []string
	check := WorkflowCallChecks(workflow, cache.Resolved(), repository.Settings{}, func(format string, args ...any) {
		messages = append(messages, fmt.Sprintf(format, args...))
	})
	if check.Workflow != nil || check.Step != nil {
		t.Fatalf("unexpected declaration callbacks: %+v", check)
	}
	first := check.Job(inherited)
	if len(first) != 1 || first[0].Start.Line != 8 || !strings.Contains(first[0].Message, "contents: none") {
		t.Fatalf("captured workflow permissions were not applied: %+v", first)
	}
	if findings := check.Job(allowed); len(findings) != 0 {
		t.Fatalf("job permission override was lost: %+v", findings)
	}
	if repeated := check.Job(inherited); !reflect.DeepEqual(first, repeated) {
		t.Fatal("callback depends on another job's permissions or findings")
	}
	if len(messages) != 3 || !strings.Contains(messages[0], "Validated reusable workflow") {
		t.Fatalf("supplied debug logger was not called: %v", messages)
	}
}

func TestWorkflowCallOutsideWorkflowsDirectory(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		uses    string
		outside bool
	}{
		{"./.github/workflows/callee.yml", false},
		{"$/.github/workflows/callee.yml", false},
		{"owner/repo/.github/workflows/callee.yml@v1", false},
		{"./workflows/callee.yml", true},
		{"$/workflows/callee.yml", true},
		{"./.github/workflows/sub/callee.yml", true},
		{"owner/repo/callee.yml@v1", true},
		{"owner/repo/dir/callee.yml@v1", true},
		{"owner/repo/.github/workflows/sub/callee.yml@v1", true},
	} {
		t.Run(tc.uses, func(t *testing.T) {
			t.Parallel()
			source := `on: push
permissions: {}
jobs:
  call:
    uses: ` + tc.uses + "\n"
			decoded, errors := parser.ParseWorkflow([]byte(source))
			if len(errors) != 0 {
				t.Fatal(errors)
			}
			workflow := workflows.Bind("caller", source, decoded, false, "").Workflow()
			call, _ := workflow.Job("call")
			cache := reusableworkflows.NewMetadataCache(t.TempDir(), nil)
			cache.Store("./.github/workflows/callee.yml", &calls.Metadata{})
			findings := WorkflowCallChecks(workflow, cache.Resolved(), repository.Settings{}, nil).Job(call)
			if !tc.outside {
				if len(findings) != 0 {
					t.Fatalf("call inside the workflows directory was reported: %+v", findings)
				}
				return
			}
			want := fmt.Sprintf("reusable workflow call %q at \"uses\" names a file outside \".github/workflows\"", tc.uses)
			if len(findings) != 1 || findings[0].Start.Line != 5 || findings[0].Start.Column != 11 || !strings.HasPrefix(findings[0].Message, want) {
				t.Fatalf("want only %q at 5:11, got %+v", want, findings)
			}
		})
	}
}

func TestWorkflowCallOutsideWorkflowsDirectoryIsReportedInAJobWithAStepsOnlyKey(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		uses    string
		outside bool
	}{
		{"owner/repo/.github/workflows/callee.yml@v1", false},
		{"./.github/workflows/callee.yml", false},
		{"owner/repo/callee.yml@v1", true},
		{"./workflows/callee.yml", true},
		{"./callee.yml@main", false},
		{"${{ inputs.callee }}", false},
	} {
		t.Run(tc.uses, func(t *testing.T) {
			t.Parallel()
			source := `on: push
permissions: {}
jobs:
  call:
    uses: ` + tc.uses + `
    runs-on: ubuntu-latest
`
			decoded, errors := parser.ParseWorkflow([]byte(source))
			if len(errors) != 1 {
				t.Fatalf("want one syntax finding for the runs-on key, got %v", errors)
			}
			workflow := workflows.Bind("caller", source, decoded, false, "").Workflow()
			call, _ := workflow.Job("call")
			cache := reusableworkflows.NewMetadataCache(t.TempDir(), nil)
			findings := WorkflowCallChecks(workflow, cache.Resolved(), repository.Settings{}, nil).Job(call)
			if !tc.outside {
				if len(findings) != 0 {
					t.Fatalf("want no finding, got %+v", findings)
				}
				return
			}
			want := fmt.Sprintf("reusable workflow call %q at \"uses\" names a file outside \".github/workflows\"", tc.uses)
			if len(findings) != 1 || findings[0].Start.Line != 5 || findings[0].Start.Column != 11 || !strings.HasPrefix(findings[0].Message, want) {
				t.Fatalf("want only %q at 5:11, got %+v", want, findings)
			}
		})
	}
}
