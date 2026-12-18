package edits

import (
	"os"
	"path/filepath"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/files"
	"actionlint.kjanat.dev/v2/internal/base/sha256hex"
	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/model/applicability"
	"actionlint.kjanat.dev/v2/internal/results"
	"github.com/google/go-cmp/cmp"
)

func TestRefuseInvalidTransactions(t *testing.T) {
	t.Parallel()
	content := []byte("hello\n")
	base := func(path string) results.Edit {
		return results.Edit{Path: path, Start: sourcetext.Position{Line: 1, Column: 1}, End: sourcetext.Position{Line: 1, Column: 4}, Replacement: "ok"}
	}
	for _, tc := range []struct {
		name, revision string
		edits          func(path string) []results.Edit
	}{
		{"empty alternative", sha256hex.Digest(content), func(string) []results.Edit { return nil }},
		{"missing revision", "", func(path string) []results.Edit { return []results.Edit{base(path)} }},
		{"stale revision", "bad", func(path string) []results.Edit { return []results.Edit{base(path)} }},
		{"overlap", sha256hex.Digest(content), func(path string) []results.Edit {
			return []results.Edit{base(path), {Path: path, Start: sourcetext.Position{Line: 1, Column: 2}, End: sourcetext.Position{Line: 1, Column: 5}}}
		}},
		{"outside", sha256hex.Digest(content), func(path string) []results.Edit {
			return []results.Edit{{Path: path, Start: sourcetext.Position{Line: 9, Column: 1}, End: sourcetext.Position{Line: 9, Column: 2}}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "source.yml")
			if err := os.WriteFile(path, content, 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := Build(t.Context(), []results.Diagnostic{{Fixes: []results.Fix{{Applicability: applicability.Safe, Revisions: map[string]string{path: tc.revision}, Edits: tc.edits(path)}}}}, files.New(t.Context(), nil, nil), false)
			if err == nil {
				t.Fatal("accepted invalid edits")
			}
			got, _ := os.ReadFile(path)
			if string(got) != string(content) {
				t.Fatal("modified source")
			}
		})
	}
}

func TestRemoteFixesDoNotPreventLocalEdits(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "workflow.yml")
	content := []byte("hello\n")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	const remote = "https://github.com/example/action/blob/abc/action.yml"
	localEdit := results.Edit{Path: path, Start: sourcetext.Position{Line: 1, Column: 1}, End: sourcetext.Position{Line: 1, Column: 6}, Replacement: "local"}
	remoteEdit := localEdit
	remoteEdit.Path, remoteEdit.Replacement = remote, "remote"
	fix := func(edits ...results.Edit) results.Fix {
		return results.Fix{Applicability: applicability.Safe, Revisions: map[string]string{path: sha256hex.Digest(content), remote: sha256hex.Digest(content)}, Edits: edits}
	}
	findings := []results.Diagnostic{
		{Fixes: []results.Fix{fix(remoteEdit)}},
		{Fixes: []results.Fix{fix(remoteEdit, localEdit), fix(localEdit)}},
	}
	plan, err := Build(t.Context(), findings, files.New(t.Context(), nil, nil), true)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Skipped) != 1 || plan.Skipped[0].Reason != SkipRemoteSource || plan.Skipped[0].Edits[0].Path != remote || len(plan.Changes) != 1 || plan.Changes[0].Path != path || plan.Changes[0].After != "local\n" {
		t.Fatalf("want one local change and one skipped remote finding, got %+v", plan)
	}
	if len(findings[0].Fixes) != 1 || findings[0].Fixes[0].Edits[0].Path != remote {
		t.Fatal("remote suggestion was removed from the report")
	}
}

func TestSkippedFixesDescribeFindingsWithoutEdits(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "workflow.yml")
	content := []byte("hello\n")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	edit := results.Edit{Path: path, Start: sourcetext.Position{Line: 1, Column: 1}, End: sourcetext.Position{Line: 1, Column: 6}, Replacement: "bye"}
	fix := func(kind applicability.Applicability, description string) results.Fix {
		return results.Fix{Applicability: kind, Revisions: map[string]string{path: sha256hex.Digest(content)}, Description: description, Edits: []results.Edit{edit}}
	}
	findings := []results.Diagnostic{
		{Rule: "reviewed", Code: "code", Path: path, Start: sourcetext.Position{Line: 1, Column: 2}, Fixes: []results.Fix{fix(applicability.Suggested, "needs review"), fix(applicability.Unsafe, "changes behavior")}},
		{Rule: "fixed", Path: path, Fixes: []results.Fix{fix(applicability.Suggested, "alternative"), fix(applicability.Safe, "safe")}},
		{Rule: "without-fix", Path: path},
	}
	plan, err := Build(t.Context(), findings, files.New(t.Context(), nil, nil), false)
	if err != nil {
		t.Fatal(err)
	}
	want := []Skipped{
		{Rule: "reviewed", Code: "code", Path: path, Start: sourcetext.Position{Line: 1, Column: 2}, Reason: SkipReviewRequired, Applicability: applicability.Suggested, Description: "needs review", Edits: []results.Edit{edit}},
		{Rule: "reviewed", Code: "code", Path: path, Start: sourcetext.Position{Line: 1, Column: 2}, Reason: SkipReviewRequired, Applicability: applicability.Unsafe, Description: "changes behavior", Edits: []results.Edit{edit}},
	}
	if diff := cmp.Diff(want, plan.Skipped); diff != "" {
		t.Fatalf("skipped (-want +got):\n%s", diff)
	}
	if len(plan.Changes) != 1 || plan.Changes[0].After != "bye\n" {
		t.Fatalf("safe alternative was not planned: %+v", plan.Changes)
	}
	empty, err := Build(t.Context(), nil, files.New(t.Context(), nil, nil), false)
	if err != nil || empty.Changes == nil || empty.Skipped == nil {
		t.Fatalf("empty plan must encode empty lists: %+v %v", empty, err)
	}
}

func TestSharedWorkflowSkipsEntireCandidate(t *testing.T) {
	t.Parallel()
	shared := filepath.Join(t.TempDir(), "shared.yml")
	candidate := results.Fix{Applicability: applicability.Safe, Edits: []results.Edit{{Path: "local.yml"}, {Path: shared}}}
	plan, err := BuildWithTargets(t.Context(), []results.Diagnostic{{Fixes: []results.Fix{candidate}}}, files.New(t.Context(), nil, nil), true, func(path string) Target { return Target{Path: path, ReadOnly: path == shared} })
	if err != nil || len(plan.Changes) != 0 || len(plan.Skipped) != 1 || plan.Skipped[0].Reason != SkipSharedWorkflow || len(plan.Skipped[0].Edits) != 2 {
		t.Fatalf("plan %+v, %v", plan, err)
	}
}
