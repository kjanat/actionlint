package github

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/gitwire"
	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/model/availability"
)

const (
	gitDiscoveryRequest  = "github.com/example/action.git/info/refs?service=git-upload-pack"
	gitUploadPackRequest = "github.com/example/action.git/git-upload-pack"
)

func gitRepositoryHost(t *testing.T, repository gitwire.Repository) *recorder {
	t.Helper()
	return &recorder{handle: func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "github.com" || !strings.HasPrefix(r.URL.Path, "/example/action.git/") || r.Header.Get("User-Agent") != "actionlint" {
			t.Errorf("unexpected request %s", r.URL)
			return respond(r, http.StatusNotFound, "", ""), nil
		}
		return respondGitRepository(t, r, repository), nil
	}}
}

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

func TestOpenListsReferencesAndFetchesObjectsOverGitProtocolVersion2(t *testing.T) {
	t.Parallel()
	blob := gitwire.Blob("contents")
	tree := gitwire.Tree(gitwire.TreeEntry{Mode: "100644", Name: "file", Object: blob})
	tip := gitwire.Commit(tree, "tip")
	released := gitwire.Commit(tree, "released")
	annotated := gitwire.Tag(released, "v1")
	nested := gitwire.Tag(annotated, "v1-signed")
	hosts := gitRepositoryHost(t, gitwire.Repository{
		Head: tip.ID, Symref: "refs/heads/main",
		Refs: []gitwire.Ref{
			{Name: "refs/heads/main", Object: tip.ID},
			{Name: "refs/pull/1/head", Object: released.ID},
			{Name: "refs/tags/v1", Object: annotated.ID, Peeled: released.ID},
			{Name: "refs/tags/v1-signed", Object: nested.ID, Peeled: released.ID},
		},
		Objects: []gitwire.Object{blob, tree, tip, released, annotated, nested},
	})
	g, err := New(Options{Transport: hosts})
	if err != nil {
		t.Fatal(err)
	}
	session, err := g.Open(t.Context(), references.Request{Version: 1, Repository: "example/action"})
	if err != nil {
		t.Fatal(err)
	}
	if identity := session.Repository(); identity.Host != "github.com" || identity.Name != "example/action" || !identity.ID.IsZero() || identity.ObservedAt == "" {
		t.Fatalf("identity=%+v", identity)
	}
	for name, want := range map[string]string{"HEAD": tip.ID, "refs/heads/main": tip.ID, "refs/pull/1/head": released.ID, "refs/tags/v1": annotated.ID, "refs/tags/v2": ""} {
		if id, found, err := session.Reference(t.Context(), name); err != nil || found != (want != "") || id != want {
			t.Fatalf("reference %s = %q, %t, %v, want %q", name, id, found, err, want)
		}
	}
	if object, found, err := session.Object(t.Context(), tip.ID); err != nil || !found || object != (references.RepositoryCommit{}) {
		t.Fatalf("branch tip = %v, %t, %v", object, found, err)
	}
	listed := []string{gitDiscoveryRequest, gitUploadPackRequest}
	if requests := hosts.recorded(); !slices.Equal(requests, listed) {
		t.Fatalf("requests = %v, want the discovery and one ls-refs request", requests)
	}
	if object, found, err := session.Object(t.Context(), nested.ID); err != nil || !found || object != (references.RepositoryPeeledTag{Commit: released.ID}) {
		t.Fatalf("nested tag = %v, %t, %v", object, found, err)
	}
	fetched := append(slices.Clone(listed), gitDiscoveryRequest, gitUploadPackRequest)
	for id, want := range map[string]references.RepositoryObject{annotated.ID: references.RepositoryPeeledTag{Commit: released.ID}, released.ID: references.RepositoryCommit{}} {
		if object, found, err := session.Object(t.Context(), strings.ToUpper(id)); err != nil || !found || object != want {
			t.Fatalf("object %s of the fetched chain = %v, %t, %v, want %v", id, object, found, err, want)
		}
	}
	if requests := hosts.recorded(); !slices.Equal(requests, fetched) {
		t.Fatalf("requests = %v, want one fetch for the whole tag chain", requests)
	}
	if object, found, err := session.Object(t.Context(), tree.ID); err != nil || !found || object != (references.RepositoryTree{}) {
		t.Fatalf("tree = %v, %t, %v", object, found, err)
	}
	if object, found, err := session.Object(t.Context(), blob.ID); err == nil || found || !strings.Contains(err.Error(), "blob") {
		t.Fatalf("blob = %v, %t, %v", object, found, err)
	}
	if object, found, err := session.Object(t.Context(), gitwire.Blob("absent").ID); err != nil || found || object != nil {
		t.Fatalf("absent object = %v, %t, %v", object, found, err)
	}
	if _, _, err := session.Object(t.Context(), strings.Repeat("a", 64)); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("SHA-256 error = %v", err)
	}
	log, err := session.Finish(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, observation := range []string{"git tag " + nested.ID, "git tag " + annotated.ID, "git commit " + released.ID, "git tree " + tree.ID} {
		if !strings.Contains(string(log), observation) {
			t.Errorf("fetch log lacks %q: %s", observation, log)
		}
	}
	if requests := hosts.recorded(); hosts.count("github.com") != len(requests) || len(requests) != len(fetched)+6 {
		t.Fatalf("requests = %v", requests)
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

func TestListingSessionLimitsAndChecksTagChains(t *testing.T) {
	t.Parallel()
	blob := gitwire.Blob("contents")
	tree := gitwire.Tree(gitwire.TreeEntry{Mode: "100644", Name: "file", Object: blob})
	commit := gitwire.Commit(tree, "tip")
	chain := []gitwire.Object{commit}
	for depth := range 16 {
		chain = append(chain, gitwire.Tag(chain[len(chain)-1], fmt.Sprintf("tag-%d", depth)))
	}
	mislabeled := gitwire.Tag(gitwire.Object{ID: tree.ID, Kind: "commit"}, "mislabeled")
	hosts := gitRepositoryHost(t, gitwire.Repository{
		Head: commit.ID, Symref: "refs/heads/main",
		Refs:    []gitwire.Ref{{Name: "refs/heads/main", Object: commit.ID}},
		Objects: append([]gitwire.Object{blob, tree, mislabeled}, chain...),
	})
	g, err := New(Options{Transport: hosts})
	if err != nil {
		t.Fatal(err)
	}
	session, err := g.Open(t.Context(), references.Request{Version: 1, Repository: "example/action"})
	if err != nil {
		t.Fatal(err)
	}
	if object, found, err := session.Object(t.Context(), chain[15].ID); err != nil || !found || object != (references.RepositoryPeeledTag{Commit: commit.ID}) {
		t.Fatalf("fifteen nested tags = %v, %t, %v", object, found, err)
	}
	if object, found, err := session.Object(t.Context(), chain[16].ID); err == nil || found || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("sixteen nested tags = %v, %t, %v", object, found, err)
	}
	if object, found, err := session.Object(t.Context(), mislabeled.ID); err == nil || found || !strings.Contains(err.Error(), "type does not match") {
		t.Fatalf("mislabeled tag target = %v, %t, %v", object, found, err)
	}
}

func TestGitRequestsCarryTokenAsBasicCredentials(t *testing.T) {
	t.Parallel()
	const token = "secret-token"
	tree := gitwire.Tree(gitwire.TreeEntry{Mode: "100644", Name: "file", Object: gitwire.Blob("contents")})
	tip := gitwire.Commit(tree, "tip")
	unlisted := gitwire.Commit(tree, "unlisted")
	repository := gitwire.Repository{Head: tip.ID, Symref: "refs/heads/main", Refs: []gitwire.Ref{{Name: "refs/heads/main", Object: tip.ID}}, Objects: []gitwire.Object{tree, tip, unlisted}}
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		if user, password, ok := r.BasicAuth(); !ok || user != "x-access-token" || password != token {
			t.Errorf("%s %s carried credentials %q, %q, %t", r.Method, r.URL, user, password, ok)
		}
		return respondGitRepository(t, r, repository), nil
	}}
	g, err := New(Options{Token: token, Transport: hosts})
	if err != nil {
		t.Fatal(err)
	}
	session, err := g.Open(t.Context(), references.Request{Version: 1, Repository: "example/action"})
	if err != nil {
		t.Fatal(err)
	}
	if object, found, err := session.Object(t.Context(), unlisted.ID); err != nil || !found || object != (references.RepositoryCommit{}) {
		t.Fatalf("unlisted commit = %v, %t, %v", object, found, err)
	}
	if requests := hosts.recorded(); !slices.Equal(requests, []string{gitDiscoveryRequest, gitUploadPackRequest, gitDiscoveryRequest, gitUploadPackRequest}) {
		t.Fatalf("requests = %v", requests)
	}
}

func TestTruncatedReferenceListingCountsAsFailedGitRequest(t *testing.T) {
	t.Parallel()
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		answer := respond(r, http.StatusOK, gitwire.ContentType, "")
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
			if hosts.count("github.com") != 1 {
				t.Fatalf("requests = %v, want one reference listing attempt", hosts.recorded())
			}
		})
	}
}
