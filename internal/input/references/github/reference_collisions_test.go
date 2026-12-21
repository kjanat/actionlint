package github

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/integrations/network"
	gitremoterefs "github.com/kjanat/git-remote-refs"
)

func TestReferenceCollisionPolicy(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name            string
		policy          ReferenceCollisionPolicy
		same, different int
	}{
		{"default", ReferenceCollisionWarnDifferent, 0, 1},
		{"ignore", ReferenceCollisionIgnore, 0, 0},
		{"all", ReferenceCollisionWarnAll, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			provider, err := New(Options{ReferenceCollisionPolicy: tc.policy})
			if err != nil {
				t.Fatal(err)
			}
			listing := &refListing{
				objectFormat: gitremoterefs.SHA1, repository: "example/action", observedAt: "2026-12-18T00:00:00Z",
				refs: map[string]string{
					"refs/tags/same": tagObject, "refs/heads/same": sha,
					"refs/tags/different": tagObject, "refs/heads/different": branchTip,
				},
				objects: map[string]references.RepositoryObject{
					sha: references.RepositoryCommit{}, branchTip: references.RepositoryCommit{}, tagObject: references.RepositoryPeeledTag{Commit: sha},
				},
			}
			// Use the resolver factory and session path used by assembly.
			resolver := references.BindRepositoryAccess(provider.DefaultResolver(), provider)
			resolver = resolver.(references.SessionFactory).NewSession()
			for _, ref := range []struct {
				name     string
				warnings int
			}{{"same", tc.same}, {"different", tc.different}} {
				ctx, session := network.WithSession(t.Context(), network.Options{})
				result, err := references.BindRepositoryAccess(resolver, &repositoryAccessOfOneLookup{github: provider, listing: listing}).Resolve(ctx, references.Request{Version: 1, Repository: "example/action", Ref: ref.name, Kind: "action"})
				if err != nil || result.Commit != sha || result.SelectedObject != tagObject || result.SelectedRef != "refs/tags/"+ref.name {
					t.Fatalf("selection = %+v, %v", result, err)
				}
				if warnings := session.Warnings(); len(warnings) != ref.warnings {
					t.Fatalf("%s: warnings = %v, want %d", ref.name, warnings, ref.warnings)
				}
			}
		})
	}
	if _, err := New(Options{ReferenceCollisionPolicy: 255}); err == nil {
		t.Fatal("invalid policy accepted")
	}
}
