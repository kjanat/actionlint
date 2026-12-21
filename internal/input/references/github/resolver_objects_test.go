package github

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/model/availability"
	gitremoterefs "github.com/kjanat/git-remote-refs"
)

const gitDiscoveryRequest = "github.com/example/action.git/info/refs?service=git-upload-pack"

func TestResolverRepositoryOfflineDoesNotRequest(t *testing.T) {
	t.Parallel()
	for _, mode := range []Mode{Off, Offline} {
		g, err := New(Options{Mode: mode, Transport: transport(func(*http.Request) (*http.Response, error) { t.Fatal("unexpected request"); return nil, nil })})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = g.Open(t.Context(), references.Request{Version: 1, Repository: "example/action"}); err == nil {
			t.Fatal("expected unavailable error")
		}
	}
}

func TestOpenFailsWithoutReferenceListing(t *testing.T) {
	t.Parallel()
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		return respond(r, http.StatusNotFound, "", ""), nil
	}}
	g, err := New(Options{Transport: hosts})
	if err != nil {
		t.Fatal(err)
	}
	session, err := g.Open(t.Context(), references.Request{Version: 1, Repository: "example/action"})
	if err == nil || session != nil || !strings.Contains(err.Error(), "inaccessible") {
		t.Fatalf("session = %v, error = %v", session, err)
	}
	if requests := hosts.recorded(); !slices.Equal(requests, []string{gitDiscoveryRequest}) {
		t.Fatalf("requests = %v", requests)
	}
}

func TestPeeledChainNamesCommitTreeAndTagObjects(t *testing.T) {
	t.Parallel()
	commit := &gitremoterefs.Commit{OID: sha}
	tree := &gitremoterefs.Tree{OID: branchTip}
	outer, inner := strings.Repeat("d", 40), tagObject
	for _, tc := range []struct {
		name    string
		chain   []gitremoterefs.Object
		want    map[string]references.RepositoryObject
		failure string
	}{
		{"commit", []gitremoterefs.Object{commit}, map[string]references.RepositoryObject{sha: references.RepositoryCommit{}}, ""},
		{"tree", []gitremoterefs.Object{tree}, map[string]references.RepositoryObject{branchTip: references.RepositoryTree{}}, ""},
		{"nested tag of a commit", []gitremoterefs.Object{
			&gitremoterefs.Tag{OID: outer, Target: inner, TargetKind: gitremoterefs.KindTag},
			&gitremoterefs.Tag{OID: inner, Target: sha, TargetKind: gitremoterefs.KindCommit}, commit,
		}, map[string]references.RepositoryObject{outer: references.RepositoryPeeledTag{Commit: sha}, inner: references.RepositoryPeeledTag{Commit: sha}, sha: references.RepositoryCommit{}}, ""},
		{
			"tag of a tree",
			[]gitremoterefs.Object{&gitremoterefs.Tag{OID: inner, Target: branchTip, TargetKind: gitremoterefs.KindTree}, tree},
			map[string]references.RepositoryObject{inner: references.RepositoryPeeledTreeTag{Tree: branchTip}, branchTip: references.RepositoryTree{}},
			"",
		},
		{"blob", []gitremoterefs.Object{&gitremoterefs.Blob{OID: sha}}, nil, "blob"},
		{"tag of a blob", []gitremoterefs.Object{&gitremoterefs.Tag{OID: inner, Target: sha, TargetKind: gitremoterefs.KindBlob}, &gitremoterefs.Blob{OID: sha}}, nil, "blob"},
		{"mislabeled tag target", []gitremoterefs.Object{&gitremoterefs.Tag{OID: inner, Target: branchTip, TargetKind: gitremoterefs.KindCommit}, tree}, nil, "type does not match"},
	} {
		objects, err := repositoryObjectsOfPeeledChain(&gitremoterefs.Peeled{Chain: tc.chain, Target: tc.chain[len(tc.chain)-1]})
		if tc.failure != "" {
			if err == nil || !strings.Contains(err.Error(), tc.failure) {
				t.Errorf("%s: objects = %v, error = %v, want %q", tc.name, objects, err, tc.failure)
			}
			continue
		}
		if err != nil || !maps.Equal(objects, tc.want) {
			t.Errorf("%s: objects = %v, error = %v, want %v", tc.name, objects, err, tc.want)
		}
	}
}

func TestOnlyTheNotOurRefAnswerForTheWantedObjectMeansAbsent(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{&gitremoterefs.Error{Code: gitremoterefs.CodeRemote, Detail: "upload-pack: not our ref " + sha}, true},
		{&gitremoterefs.Error{Code: gitremoterefs.CodeRemote, Detail: "upload-pack: not our ref " + branchTip}, false},
		{&gitremoterefs.Error{Code: gitremoterefs.CodeProtocol, Detail: "upload-pack: not our ref " + sha}, false},
		{errors.New("upload-pack: not our ref " + sha), false},
	} {
		if got := notOurRef(tc.err, sha); got != tc.want {
			t.Errorf("notOurRef(%v) = %t, want %t", tc.err, got, tc.want)
		}
	}
}

func TestTruncatedReferenceListingCountsAsFailedGitRequest(t *testing.T) {
	t.Parallel()
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		answer := respond(r, http.StatusOK, "application/x-git-upload-pack-advertisement", "")
		answer.Body = truncatedBody{}
		return answer, nil
	}}
	g, err := New(Options{Transport: hosts})
	if err != nil {
		t.Fatal(err)
	}
	ctx, tracker := accounting.TrackRequests(t.Context())
	if listing, missing, err := g.fetchRefListing(ctx, "example/action"); listing != nil || missing != nil || !errors.Is(err, errEnvironment) {
		t.Fatalf("listing = %v, %v, %v, want an environment failure", listing, missing, err)
	}
	groups := tracker.Statistics().Requests
	want := []accounting.FailureCause{{Cause: accounting.ConnectionClosedCause, Count: 1}}
	if len(groups) != 1 || groups[0].RequestKind != accounting.Git || groups[0].Attempts != 1 || groups[0].Failures != 1 || !slices.Equal(groups[0].FailureCauses, want) {
		t.Errorf("request groups = %+v, want one Git attempt with one %q failure", groups, accounting.ConnectionClosedCause)
	}
}

func TestRESTFallbackKeepsPinnedCommitWhenResolverHasNoReferenceListing(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		spec      string
		available bool
	}{{"example/action@" + sha, true}, {"example/action@v1", false}} {
		t.Run(tc.spec, func(t *testing.T) {
			t.Parallel()
			hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) { return restFallback(t, r) }}
			resolver := &listingResolver{}
			client := newListingClient(t, Options{Transport: hosts}, resolver)
			manifest, err := client.Lookup(t.Context(), ref(t, tc.spec))
			if err != nil || manifest.Available() != tc.available || resolver.resolutions() != 1 {
				t.Fatalf("manifest = %+v, %v, resolutions = %d", manifest, err, resolver.resolutions())
			}
			if tc.available && (manifest.Identity().Commit() != sha || manifest.Selection().Object() != sha || manifest.Content() != actionSource) {
				t.Fatalf("manifest = %+v, want the pinned commit read over REST", manifest)
			}
			if !tc.available && manifest.Reason() != availability.FailedReason {
				t.Fatalf("reason = %v, want %v", manifest.Reason(), availability.FailedReason)
			}
			if hosts.count("github.com") != 2 {
				t.Fatalf("requests = %v, want two reference listing attempts", hosts.recorded())
			}
		})
	}
}

func TestTagCachePublishedDuringRESTFallback(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	request := ref(t, "example/action@"+tagObject)
	id := knownRepositoryID(t, 42)
	cache := t.TempDir()
	writer, err := New(Options{CacheDir: cache})
	if err != nil {
		t.Fatal(err)
	}
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "raw.githubusercontent.com" {
			return respond(r, 503, "", ""), nil
		}
		return restFallback(t, r)
	}}
	resolver := resolveFunc(func(ctx context.Context, _ references.Request) (references.ResolutionRecord, error) {
		file, ok := selectedFile(request, request.Repository(), "action", id, sha, tagObject, actions.ObjectRoute(), "2026-11-12T00:00:00Z")
		if !ok {
			t.Fatal("invalid tag selection")
		}
		file.filename, file.content = "action.yml", actionSource
		if err := writer.store(ctx, file); err != nil {
			t.Fatal(err)
		}
		references.RepositoryAccessFromContext(ctx).(*repositoryAccessOfOneLookup).listingUnavailableToResolver.Store(true)
		return references.ResolutionRecord{}, errors.New("listing unavailable")
	})
	g, err := New(Options{CacheDir: cache, Transport: hosts, Resolver: func() references.Resolver { return resolver }})
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := g.Lookup(ctx, request)
	if err != nil || !manifest.Available() || manifest.Identity().Commit() != sha || manifest.Selection().Object() != tagObject || manifest.Content() != actionSource || hosts.count("api.github.com") != 1 {
		t.Fatalf("manifest=%v err=%v requests=%v", manifest, err, hosts.recorded())
	}
}

func TestOversizedGitResponseCountsOneFailure(t *testing.T) {
	t.Parallel()
	ctx, tracker := accounting.TrackRequests(t.Context())
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		return respond(r, http.StatusOK, "application/x-git-upload-pack-advertisement", strings.Repeat("x", maxGitSmartHTTPResponseBytes+1)), nil
	}}
	g, err := New(Options{Transport: hosts})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = g.peelRepositoryObject(ctx, "example/action", sha)
	failure, ok := errors.AsType[*gitremoterefs.Error](err)
	if !ok || failure.Code != gitremoterefs.CodeLimitExceeded {
		t.Fatalf("expected size limit, got %v", err)
	}
	groups := tracker.Statistics().Requests
	if len(groups) != 1 || groups[0].Attempts != 1 || groups[0].Failures != 1 || !slices.Equal(groups[0].FailureCauses, []accounting.FailureCause{{Cause: accounting.ResponseTooLargeCause, Count: 1}}) {
		t.Fatalf("groups=%v", groups)
	}
}

func TestLegacyObjectLookupDistinguishesAbsenceFromFailure(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		commitStatus int
		treeStatus   int
		blobStatus   int
		advertised   bool
		want         string
	}{
		{"not found", http.StatusNotFound, http.StatusNotFound, http.StatusNotFound, false, ""},
		{"unsupported blob", http.StatusNotFound, http.StatusNotFound, http.StatusOK, false, "blob objects are unsupported"},
		{"advertised tag target missing", http.StatusNotFound, http.StatusNotFound, 0, true, "annotated Git tag target is inaccessible"},
		{"tree denied", http.StatusNotFound, http.StatusForbidden, 0, false, string(availability.DeniedReason)},
		{"commit denied", http.StatusForbidden, 0, 0, false, string(availability.DeniedReason)},
		{"tree rate limited", http.StatusNotFound, http.StatusTooManyRequests, 0, false, string(availability.LimitReason)},
		{"commit rate limited", http.StatusTooManyRequests, 0, 0, false, string(availability.LimitReason)},
		{"tree unavailable", http.StatusNotFound, http.StatusServiceUnavailable, 0, false, string(availability.FailedReason)},
		{"commit unavailable", http.StatusServiceUnavailable, 0, 0, false, string(availability.FailedReason)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			const repo = "api.github.com/repos/example/action"
			g, err := New(Options{Transport: transport(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Host + r.URL.RequestURI() {
				case repo + "/git/commits/" + sha:
					return respond(r, tc.commitStatus, "", ""), nil
				case repo + "/git/trees/" + sha:
					if tc.treeStatus == 0 {
						t.Fatal("tree probe after failed commit lookup")
					}
					return respond(r, tc.treeStatus, "", ""), nil
				case repo + "/git/tags/" + sha:
					if tc.blobStatus == 0 {
						t.Fatal("unexpected tag probe")
					}
					return respond(r, http.StatusNotFound, "", ""), nil
				case repo + "/git/blobs/" + sha:
					if tc.blobStatus == 0 {
						t.Fatal("unexpected blob probe")
					}
					return respond(r, tc.blobStatus, "application/json", `{"sha":"`+sha+`"}`), nil
				default:
					t.Fatalf("unexpected request %s", r.URL)
					return nil, nil
				}
			})})
			if err != nil {
				t.Fatal(err)
			}
			session := &listingSession{github: g, listing: &refListing{}, name: "example/action", kind: "action"}
			id := sha
			if tc.advertised {
				id = tagObject
				session.listing.peeled = map[string]string{id: sha}
			}
			object, found, err := session.legacyObject(t.Context(), id)
			if object != nil || found || (tc.want == "") != (err == nil) ||
				err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("object = %v, found = %t, err = %v, want %q", object, found, err, tc.want)
			}
		})
	}
}
