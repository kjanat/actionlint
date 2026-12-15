package rules_test

import (
	"path/filepath"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/model/repository"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/capturefixture/declarations"
	"actionlint.kjanat.dev/v2/internal/input/references/reusableworkflows"
	"actionlint.kjanat.dev/v2/internal/model/calls"
	"actionlint.kjanat.dev/v2/internal/model/parsing"

	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"github.com/google/go-cmp/cmp"
)

func TestRuleWorkflowCallCheckWorkflowCallUsesFormat(t *testing.T) {
	t.Parallel()
	tests := []struct {
		uses string
		ok   bool
	}{
		{"owner/repo/.github/workflows/x.yml@ref", true},
		{"owner/repo/.github/workflows/x.yml@@", true},
		{"owner/repo/.github/workflows/x.yml@release/v1", true},
		{"./.github/workflows/x.yml", true},
		{"$/.github/workflows/x.yml", true},
		{"$//.github/workflows/x.yml", true},
		{"${{ env.FOO }}", true},
		{"./path/to/x.yml@ref", false},
		{"$/path/to/x.yml@ref", false},
		{"/path/to/x.yml@ref", false},
		{"./", false},
		{"$/", false},
		{"$//", false},
		{"$///", false},
		{".", false},
		{"owner/x.yml@ref", false},
		{"owner/repo@ref", false},
		{"owner/repo/x.yml", false},
		{"/repo/x.yml@ref", false},
		{"owner//x.yml@ref", false},
		{"owner/repo/@ref", false},
		{"owner/repo/x.yml@", false},
	}

	for _, tc := range tests {
		t.Run(tc.uses, func(t *testing.T) {
			t.Parallel()
			c := newCapturedWorkflowCache(t, "", nil)
			r := workflowCallVisitor(t, declarations.Workflow(&definition.Workflow{}), c, repository.Settings{})
			j := &definition.Job{
				WorkflowCall: &definition.WorkflowCall{
					Uses: &definition.String{
						Value: tc.uses,
						Pos:   &sourcetext.Position{},
					},
				},
			}
			err := r.VisitJobPre(declarations.Job(j))
			if err != nil {
				t.Fatal(err)
			}
			errs := r.Errs()
			if tc.ok && len(errs) > 0 {
				t.Fatalf("Error occurred: %v", errs)
			}
			if !tc.ok {
				if len(errs) > 2 || len(errs) == 0 {
					t.Fatalf("Wanted one error but have: %v", errs)
				}
			}
		})
	}
}

func TestRuleWorkflowCallNestedWorkflowCalls(t *testing.T) {
	t.Parallel()
	w := &definition.Workflow{
		On: []definition.Event{
			&definition.WorkflowCallEvent{
				Pos: &sourcetext.Position{},
			},
		},
	}

	j := &definition.Job{
		WorkflowCall: &definition.WorkflowCall{
			Uses: &definition.String{
				Value: "o/r/.github/workflows/w.yaml@r",
				Pos:   &sourcetext.Position{},
			},
		},
	}

	c := newCapturedWorkflowCache(t, "", nil)
	r := workflowCallVisitor(t, declarations.Workflow(w), c, repository.Settings{})

	if err := r.VisitWorkflowPre(declarations.Workflow(w)); err != nil {
		t.Fatal(err)
	}

	if err := r.VisitJobPre(declarations.Job(j)); err != nil {
		t.Fatal(err)
	}
	errs := r.Errs()

	if len(errs) > 0 {
		t.Fatal("unexpected errors:", errs)
	}
}

func TestPreparedWorkflowMetadataAvailableToCallChecks(t *testing.T) {
	t.Parallel()
	cwd := filepath.Join(sourceFixtureBase(t), "path", "to", "project")
	path := filepath.Join(cwd, "test-workflow.yaml")
	content := []byte("on:\n  workflow_call:\n    inputs:\n      input1: {type: string}\n    outputs:\n      output1: {value: '${{ jobs.test.outputs.value }}'}\n    secrets:\n      secret1: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps: [{run: echo ok}]\n")
	store, snapshots := newCapturedSnapshots(t, cwd)
	parsed := parsing.Workflow(content)
	snapshot, err := snapshots.Document(path, content, parsed)
	if err != nil {
		t.Fatal(err)
	}
	w, available := snapshot.WorkflowView()
	if !available {
		t.Fatal("captured workflow unavailable")
	}
	c := reusableworkflows.NewMetadataCache(cwd, nil)
	c.SetSources(t.Context(), store, cwd)
	if err := c.Seed(snapshot); err != nil {
		t.Fatal(err)
	}
	r := workflowCallVisitor(t, w, c, repository.Settings{})

	if err := r.VisitWorkflowPre(w); err != nil {
		t.Fatal(err)
	}

	errs := r.Errs()
	if len(errs) > 0 {
		t.Fatal(errs)
	}

	m, _, ok := c.Lookup("./test-workflow.yaml")
	if !ok {
		t.Fatal("no metadata was created")
	}

	want := &calls.Metadata{
		Inputs: calls.Inputs{
			"input1": {Name: "input1", Required: false, Type: definition.WorkflowCallEventInputTypeString},
		},
		Outputs: calls.Outputs{
			"output1": {Name: "output1"},
		},
		Secrets: calls.Secrets{
			"secret1": {Name: "secret1", Required: false},
		},
	}

	if diff := cmp.Diff(want, m); diff != "" {
		t.Fatal(diff)
	}
}
