package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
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
			fixture := liveGitHub
			if !tc.available {
				fixture = fixture.WithMissingActionManifest(fixtureRepository, tc.object, tc.directory)
				if tc.dockerfileOnlyAt != "" && tc.dockerfileOnlyAt != tc.object {
					fixture = fixture.WithMissingActionManifest(fixtureRepository, tc.dockerfileOnlyAt, tc.directory)
				}
			}
			var client *GitHub
			client, err := New(Options{Mode: Online, CacheDir: t.TempDir(), Transport: fixture.Transport, Token: fixture.Token, Mirrors: references.NoMirrors, Resolver: func() references.Resolver {
				return references.BindRepositoryAccess(client.DefaultResolver(), client)
			}})
			if err != nil {
				t.Fatal(err)
			}
			ctx, _ := accounting.TrackRequests(t.Context())
			manifest, err := client.Lookup(ctx, ref(t, fixtureRepository+"/"+tc.directory+"@"+tc.object))
			dockerfileOnly := tc.dockerfileOnlyAt != ""
			if err != nil || manifest.IsDockerfileOnly() != dockerfileOnly || manifest.Available() != tc.available || !dockerfileOnly && !tc.available && manifest.Reason() != tc.reason {
				t.Fatalf("manifest = %+v, %v", manifest, err)
			}
			if dockerfileOnly && (manifest.Identity().Commit() != tc.dockerfileOnlyAt || manifest.Selection().Object() != tc.object) {
				t.Fatalf("Dockerfile-only selection = %+v, want commit %s and object %s", manifest.Selection(), tc.dockerfileOnlyAt, tc.object)
			}
		})
	}
}

const fixtureRepositoryID = 1505927433

func fixtureRepositoryResponse(r *http.Request, id uint64) *http.Response {
	return respond(r, http.StatusOK, "", fmt.Sprintf(`{"id":%d,"full_name":%q}`, id, fixtureRepository))
}

func TestDockerfileEvidenceRequiresTheRepositoryIdentityObservedBeforeItsGitReads(t *testing.T) {
	t.Parallel()
	liveGitHub := testutil.RequireLiveGitHubAccessOrSkip(t).WithMissingActionManifest(fixtureRepository, fixtureMasterCommit, "dockerfile-only")
	for _, tc := range []struct {
		name                      string
		restQuota                 int
		identityAfterGitReads     uint64
		gitAfterIdentityRead      string
		cancelOnFirstIdentityRead bool
		reason                    availability.Reason
		err                       error
		identityReads             int64
	}{
		{name: "identity changes", restQuota: 60, identityAfterGitReads: fixtureRepositoryID + 1, reason: availability.FailedReason, identityReads: 2},
		{name: "repository replaced over Git", restQuota: 60, identityAfterGitReads: fixtureRepositoryID, gitAfterIdentityRead: "kjanat/actionlint", reason: availability.FailedReason, identityReads: 1},
		{name: "Git fails after the identity read", restQuota: 60, identityAfterGitReads: fixtureRepositoryID, gitAfterIdentityRead: "unavailable", reason: availability.InaccessibleReason, identityReads: 2},
		{name: "no REST quota for the identity read", restQuota: 0, reason: availability.LimitReason},
		{name: "no REST quota for the identity recheck", restQuota: 1, reason: availability.LimitReason, identityReads: 1},
		{name: "lookup cancelled during the identity read", restQuota: 60, cancelOnFirstIdentityRead: true, err: context.Canceled, identityReads: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			lookupCtx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var identityReads atomic.Int64
			hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
				switch {
				case r.URL.Host == "api.github.com" && r.URL.Path == "/rate_limit":
					return respond(r, http.StatusOK, "", fmt.Sprintf(`{"resources":{"core":{"remaining":%d,"reset":4102444800}}}`, tc.restQuota)), nil
				case r.URL.Host == "api.github.com" && r.URL.Path == "/repos/"+fixtureRepository:
					if identityReads.Add(1) == 1 {
						if tc.cancelOnFirstIdentityRead {
							cancel()
						}
						return fixtureRepositoryResponse(r, fixtureRepositoryID), nil
					}
					return fixtureRepositoryResponse(r, tc.identityAfterGitReads), nil
				case r.URL.Host == "github.com" && tc.gitAfterIdentityRead == "unavailable" && identityReads.Load() != 0:
					return respond(r, http.StatusServiceUnavailable, "", ""), nil
				case r.URL.Host == "api.github.com" && r.URL.Path == "/repos/"+fixtureRepository+"/git/commits/"+fixtureMasterCommit:
					return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q}`, fixtureMasterCommit)), nil
				case r.URL.Host == "api.github.com" && strings.HasPrefix(r.URL.Path, "/repos/"+fixtureRepository+"/contents/dockerfile-only/"):
					return respond(r, http.StatusNotFound, "", ""), nil
				case r.URL.Host == "github.com" && tc.gitAfterIdentityRead != "" && identityReads.Load() != 0:
					replaced := r.Clone(r.Context())
					replaced.URL.Path = strings.Replace(replaced.URL.Path, "/"+fixtureRepository+".git/", "/"+tc.gitAfterIdentityRead+".git/", 1)
					return liveGitHub.Transport.RoundTrip(replaced)
				case r.URL.Host == "github.com" || r.URL.Host == "raw.githubusercontent.com":
					return liveGitHub.Transport.RoundTrip(r)
				}
				t.Errorf("unexpected request %s", r.URL)
				return nil, errors.New("unexpected request")
			}}
			client, err := New(Options{Mode: Online, CacheDir: t.TempDir(), Transport: hosts, Mirrors: references.NoMirrors})
			if err != nil {
				t.Fatal(err)
			}
			ctx, _ := accounting.TrackRequests(lookupCtx)
			manifest, err := client.Lookup(ctx, ref(t, fixtureRepository+"/dockerfile-only@"+fixtureMasterCommit))
			failedAsExpected := tc.err != nil && errors.Is(err, tc.err) || tc.err == nil && err == nil && !manifest.IsDockerfileOnly() && !manifest.Available() && manifest.Reason() == tc.reason
			if !failedAsExpected || identityReads.Load() != tc.identityReads {
				t.Fatalf("manifest = %+v, %v; identity reads = %d; requests = %v", manifest, err, identityReads.Load(), hosts.recorded())
			}
		})
	}
}

func actionMetadataHosts(t *testing.T, directory string, anonymous503 bool) *recorder {
	t.Helper()
	pack := directoryPack(t)
	const repo = "api.github.com/repos/example/action"
	raw := "raw.githubusercontent.com/example/action/" + directoryCommit + "/" + directory + "/"
	var rawAttempts atomic.Int32
	return &recorder{handle: func(r *http.Request) (*http.Response, error) {
		target := r.URL.Host + r.URL.RequestURI()
		switch target {
		case raw + "action.yml", raw + "action.yaml":
			attempt := rawAttempts.Add(1)
			want := raw + "action.yml"
			if attempt > 2 {
				want = raw + "action.yaml"
			}
			authenticated := r.Header.Get("Authorization") != ""
			if r.Method != http.MethodGet || target != want || authenticated != (attempt%2 == 1) {
				t.Errorf("raw attempt %d: %s %s, authenticated=%t, want GET %s, authenticated=%t", attempt, r.Method, target, authenticated, want, attempt%2 == 1)
			}
			if anonymous503 && !authenticated {
				return respond(r, http.StatusServiceUnavailable, "", ""), nil
			}
			return respond(r, http.StatusNotFound, "", ""), nil
		case gitDiscoveryRequest:
			if r.Method != http.MethodGet {
				break
			}
			return respond(r, http.StatusOK, advertisementType, "000eversion 2\n000cls-refs\n0012fetch=shallow\n0000"), nil
		case "github.com/example/action.git/git-upload-pack":
			if r.Method != http.MethodPost {
				break
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				return nil, err
			}
			if strings.Contains(string(body), "command=ls-refs") {
				return respond(r, http.StatusOK, resultType, "003a"+directoryCommit+" refs/tags/v1\n0000"), nil
			}
			return respond(r, http.StatusOK, resultType, pack), nil
		case "api.github.com/rate_limit":
			return respond(r, http.StatusOK, "", `{"resources":{"core":{"remaining":60,"reset":4102444800}}}`), nil
		case repo:
			return respond(r, http.StatusOK, "", `{"id":42,"full_name":"example/action"}`), nil
		case repo + "/git/commits/" + directoryCommit:
			return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q}`, directoryCommit)), nil
		case repo + "/contents/absent/action.yml?ref=" + directoryCommit, repo + "/contents/absent/action.yaml?ref=" + directoryCommit:
			return respond(r, http.StatusNotFound, "", ""), nil
		}
		t.Errorf("unexpected request %s", r.URL)
		return nil, errors.New("unexpected request")
	}}
}

func TestActionMetadataRESTRequests(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, directory, revision string
		anonymous503              bool
		wantDockerfile            bool
		wantREST                  uint64
	}{
		{name: "absent", directory: "absent", revision: directoryCommit},
		{name: "Dockerfile only", directory: "one", revision: directoryCommit, wantDockerfile: true, wantREST: 2},
		{name: "known repository", directory: "one", revision: "v1", wantDockerfile: true, wantREST: 1},
		// The fallback reads the repository four times, verifies the commit and tries both manifest names.
		{name: "anonymous raw request fails", directory: "absent", revision: directoryCommit, anonymous503: true, wantREST: 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			hosts := actionMetadataHosts(t, tc.directory, tc.anonymous503)
			repositoryID := knownRepositoryID(t, 42)
			var client *GitHub
			opts := Options{Transport: hosts, Token: "token", Mirrors: references.NoMirrors, Resolver: func() references.Resolver {
				return references.BindRepositoryAccess(client.DefaultResolver(), client)
			}}
			if tc.revision == "v1" {
				opts.Resolver = func() references.Resolver {
					return resolveFunc(func(context.Context, references.Request) (references.ResolutionRecord, error) {
						return references.ResolutionRecord{Version: 1, Repository: "example/action", RepositoryID: repositoryID, Commit: directoryCommit, SelectedObject: directoryCommit, SelectedRef: "refs/tags/v1", ObservedAt: "2026-12-21T00:00:00Z", FetchLog: json.RawMessage(`{}`)}, nil
					})
				}
			}
			client, err := New(opts)
			if err != nil {
				t.Fatal(err)
			}
			ctx, tracker := accounting.TrackRequests(t.Context())
			manifest, err := client.Lookup(ctx, ref(t, "example/action/"+tc.directory+"@"+tc.revision))
			if err != nil || manifest.IsDockerfileOnly() != tc.wantDockerfile || manifest.Available() {
				t.Fatalf("manifest = %+v, %v, requests = %v", manifest, err, hosts.recorded())
			}
			if tc.wantDockerfile {
				if manifest.Identity().Commit() != directoryCommit || manifest.Identity().RepositoryID() != repositoryID || manifest.Selection().Object() != directoryCommit {
					t.Fatalf("unexpected Dockerfile identity or selection: %+v", manifest)
				}
			} else if manifest.Reason() != availability.InaccessibleReason {
				t.Fatalf("manifest = %+v, requests = %v", manifest, hosts.recorded())
			}
			if tc.anonymous503 && hosts.count("raw.githubusercontent.com") != 2 {
				t.Fatalf("expected authenticated miss and anonymous retry, requests = %v", hosts.recorded())
			}
			var rest uint64
			for _, group := range tracker.Statistics().Requests {
				if group.Host == "api.github.com" && group.Purpose != "quota-preflight" {
					rest += group.Attempts
				}
			}
			if rest != tc.wantREST {
				t.Fatalf("REST requests = %d, want %d, requests = %v", rest, tc.wantREST, hosts.recorded())
			}
		})
	}
}
