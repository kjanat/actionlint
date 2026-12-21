package github

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/model/availability"
)

// The archived repository beepboop-by-kjanat/git-ref-fixtures keeps its refs and objects; its README lists them.
const (
	fixtureRepository         = "beepboop-by-kjanat/git-ref-fixtures"
	fixtureMasterCommit       = "2395d0efbd7ba19d2915ec68e938242ce9cab7ee"
	fixtureAnnotatedTag       = "e13557601f594c57f72e535337be264c3b057fbd"
	fixtureOffBranchTag       = "9bc60df0ce33b02cebc1534c182776846ca36b82"
	fixtureOffBranchCommit    = "ab1fe59f35a58a2dc6d2182fcfb7609a01e8cb79"
	fixtureMasterRootTree     = "939e7cae49d34a050bda7609240289efd88670be"
	fixtureMasterReadmeBlob   = "8317915be64e63e7b986cfe75979d8061b63cd81"
	fixtureNestedAnnotatedTag = "4bb73b6b2bca87cb53be6686bbd05e258ee94d40"
)

func TestDockerfileOnlyDetectionReadsGitTreesOfReferenceFixture(t *testing.T) {
	t.Parallel()
	liveGitHub := testutil.RequireLiveGitHubAccessOrSkip(t)
	for _, tc := range []struct {
		directory, object string
		dockerfileOnlyAt  string
		available         bool
		reason            availability.Reason
	}{
		{directory: "dockerfile-only", object: fixtureMasterCommit, dockerfileOnlyAt: fixtureMasterCommit},
		{directory: "dockerfile-only-lowercase", object: fixtureMasterCommit, dockerfileOnlyAt: fixtureMasterCommit},
		{directory: "dockerfile-only-executable", object: fixtureMasterCommit, dockerfileOnlyAt: fixtureMasterCommit},
		{directory: "nested/dockerfile-only", object: fixtureMasterCommit, dockerfileOnlyAt: fixtureMasterCommit},
		{directory: "dockerfile-only", object: fixtureAnnotatedTag, dockerfileOnlyAt: fixtureMasterCommit},
		{directory: "dockerfile-only", object: fixtureNestedAnnotatedTag, dockerfileOnlyAt: fixtureMasterCommit},
		{directory: "dockerfile-only", object: fixtureOffBranchTag, dockerfileOnlyAt: fixtureOffBranchCommit},
		{directory: "dockerfile-only", object: fixtureOffBranchCommit, dockerfileOnlyAt: fixtureOffBranchCommit},
		{directory: "dockerfile-and-manifest", object: fixtureMasterCommit, available: true},
		{directory: "dockerfile-symlink", object: fixtureMasterCommit, reason: availability.InaccessibleReason},
		{directory: "dockerfile-directory", object: fixtureMasterCommit, reason: availability.InaccessibleReason},
		{directory: "no-action", object: fixtureMasterCommit, reason: availability.InaccessibleReason},
		{directory: "absent", object: fixtureMasterCommit, reason: availability.InaccessibleReason},
		{directory: "dockerfile-only", object: fixtureMasterRootTree, reason: availability.InaccessibleReason},
		{directory: "dockerfile-only", object: fixtureMasterReadmeBlob, reason: availability.InaccessibleReason},
	} {
		t.Run(tc.directory+"@"+tc.object, func(t *testing.T) {
			t.Parallel()
			var client *GitHub
			client, err := New(Options{Mode: Online, CacheDir: t.TempDir(), Transport: liveGitHub.Transport, Token: liveGitHub.Token, Mirrors: references.NoMirrors, Resolver: func() references.Resolver {
				return references.BindRepositoryAccess(client.DefaultResolver(), client)
			}})
			if err != nil {
				t.Fatal(err)
			}
			ctx, tracker := accounting.TrackRequests(t.Context())
			manifest, err := client.Lookup(ctx, ref(t, fixtureRepository+"/"+tc.directory+"@"+tc.object))
			dockerfileOnly := tc.dockerfileOnlyAt != ""
			if err != nil || manifest.IsDockerfileOnly() != dockerfileOnly || manifest.Available() != tc.available || !dockerfileOnly && !tc.available && manifest.Reason() != tc.reason {
				t.Fatalf("manifest = %+v, %v", manifest, err)
			}
			if dockerfileOnly && (manifest.Identity().Commit() != tc.dockerfileOnlyAt || manifest.Selection().Object() != tc.object) {
				t.Fatalf("Dockerfile-only selection = %+v, want commit %s and object %s", manifest.Selection(), tc.dockerfileOnlyAt, tc.object)
			}
			rest := uint64(0)
			for _, group := range tracker.Statistics().Requests {
				if group.Host == "api.github.com" && group.Purpose != "quota-preflight" {
					rest += group.Attempts
				}
			}
			if dockerfileOnly && rest != 1 || !dockerfileOnly && rest != 0 {
				t.Fatalf("REST requests = %d, groups = %+v", rest, tracker.Statistics().Requests)
			}
		})
	}
}
