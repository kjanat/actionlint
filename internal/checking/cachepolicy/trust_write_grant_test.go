package cachepolicy

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/model/calls"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"
)

func TestTrustReadsPublishedDeclarations(t *testing.T) {
	t.Parallel()
	mode := &definition.CacheMode{Kind: definition.CacheModeWrite, Pos: &sourcetext.Position{Line: 2, Column: 13}}
	hook := &definition.String{Value: "pull_request_target"}
	job := &definition.Job{}
	model := &definition.Workflow{
		On:        []definition.Event{&definition.WebhookEvent{Hook: hook}},
		CacheMode: mode,
		Jobs:      map[string]*definition.Job{"build": job},
	}
	view := policyWorkflowView(model)
	trust := NewTrust(view)
	mode.Kind = definition.CacheModeNone
	hook.Value = "push"
	job.If = &definition.String{Value: "false"}
	buildJob, exists := view.Job("build")
	if !exists {
		t.Fatal("published job missing")
	}
	findings := trust.CheckWrites(buildJob)
	if len(findings) != 1 || findings[0].Start.Line != 2 || !strings.Contains(findings[0].Message, `"pull_request_target"`) {
		t.Fatalf("published write grant changed with decoder model: %v", findings)
	}
	if repeated := trust.CheckWrites(buildJob); !reflect.DeepEqual(findings, repeated) {
		t.Fatalf("repeated inspection changed the prepared result: first=%v repeated=%v", findings, repeated)
	}
}

func TestSharedWriteGrantReportedOnFirstJobInSourceOrder(t *testing.T) {
	t.Parallel()
	const source = `on: [pull_request_target, issue_comment]
cache-mode: write
jobs:
  z_first:
    if: github.event_name == 'issue_comment'
    runs-on: ubuntu-latest
    steps: [{run: echo first}]
  a_second:
    if: github.event_name == 'pull_request_target'
    runs-on: ubuntu-latest
    steps: [{run: echo second}]
`
	decoded, errors := parser.ParseWorkflow([]byte(source))
	if len(errors) != 0 {
		t.Fatal(errors)
	}
	workflow := policyWorkflowView(decoded)
	first, _ := workflow.Job("z_first")
	second, _ := workflow.Job("a_second")
	access := NewTrust(workflow)
	for range 2 {
		if findings := access.CheckWrites(second); len(findings) != 0 {
			t.Fatalf("later job claimed the shared declaration: %v", findings)
		}
		findings := access.CheckWrites(first)
		if len(findings) != 1 || findings[0].Start.Line != 2 || !strings.Contains(findings[0].Message, `"issue_comment", "pull_request_target"`) {
			t.Fatalf("shared declaration lost its source or event union: %v", findings)
		}
	}
}

type fixedMetadata struct{ metadata *calls.Metadata }

func (m fixedMetadata) LookupForCall(string) (*calls.Metadata, error) {
	return m.metadata, nil
}

func (fixedMetadata) SourceForCall(string) (calls.WorkflowSource, bool) {
	return calls.WorkflowSource{}, false
}

func TestReusableMetadataGrantBoundary(t *testing.T) {
	t.Parallel()
	const source = "on: push\ncache-mode: read\njobs:\n  caller:\n    uses: ./.github/workflows/child.yml\n"
	parsed, findings := parser.ParseWorkflow([]byte(source))
	if len(findings) != 0 {
		t.Fatal(findings)
	}
	view := policyWorkflowView(parsed)
	job, exists := view.Job("caller")
	if !exists {
		t.Fatal("caller missing")
	}
	for _, tc := range []struct {
		name               string
		mode               calls.CacheModeDeclaration
		ceiling, operation int
	}{
		{"inherited", calls.CacheModeDeclaration{}, 0, 1},
		{"invalid", calls.DeclaredCacheMode(definition.CacheModeInvalid), 0, 0},
		{"explicit read", calls.DeclaredCacheMode(definition.CacheModeRead), 0, 0},
		{"explicit write exceeds caller", calls.DeclaredCacheMode(definition.CacheModeWrite), 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			metadata := &calls.Metadata{JobCacheAccess: map[string]calls.CacheAccess{
				"nested": {Mode: tc.mode, Operations: []calls.CacheOperation{{Action: "actions/cache/save"}}},
			}}
			ceiling := CheckCeiling(job.WorkflowCall, view.CacheMode, metadata, fixedMetadata{metadata}, nil)
			operations := CheckCallOperations(job.WorkflowCall, view.CacheMode, fixedMetadata{metadata})
			if len(ceiling) != tc.ceiling || len(operations) != tc.operation {
				t.Fatalf("ceiling=%v operations=%v; want counts %d/%d", ceiling, operations, tc.ceiling, tc.operation)
			}
			atTheCall := slices.Clone(ceiling)
			for _, operation := range operations {
				atTheCall = append(atTheCall, operation.Diagnostic)
			}
			{
				for _, finding := range atTheCall {
					if finding.Start.Line != 5 || finding.Start.Column != 11 || !strings.Contains(finding.Message, `job "nested"`) {
						t.Errorf("finding lost caller position or metadata job: %v", finding)
					}
				}
			}
		})
	}
}
