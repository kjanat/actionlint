package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/gitwire"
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

func TestOpenListsReferencesOverGit(t *testing.T) {
	t.Parallel()
	const token = "secret-token"
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		if user, password, ok := r.BasicAuth(); !ok || user != "x-access-token" || password != token || r.Header.Get("User-Agent") != "actionlint" {
			t.Errorf("%s carried credentials %q, %q, %t and user agent %q", r.URL, user, password, ok, r.Header.Get("User-Agent"))
		}
		return respond(r, http.StatusOK, gitwire.ContentType, actionListing()), nil
	}}
	g, err := New(Options{Token: token, Transport: hosts})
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
	for name, want := range map[string]string{"HEAD": branchTip, "refs/heads/main": branchTip, "refs/tags/v1": tagObject, "refs/tags/v9": ""} {
		if id, found, err := session.Reference(t.Context(), name); err != nil || found != (want != "") || id != want {
			t.Fatalf("reference %s = %q, %t, %v, want %q", name, id, found, err, want)
		}
	}
	for id, want := range map[string]references.RepositoryObject{branchTip: references.RepositoryCommit{}, tagObject: references.RepositoryPeeledTag{Commit: sha}} {
		if object, found, err := session.Object(t.Context(), id); err != nil || !found || object != want {
			t.Fatalf("object %s = %v, %t, %v, want %v", id, object, found, err, want)
		}
	}
	if requests := hosts.recorded(); !slices.Equal(requests, []string{gitDiscoveryRequest}) {
		t.Fatalf("requests = %v, want one reference listing", requests)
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

func TestStandaloneSessionRechecksReferencesAndIdentity(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, updatedHead, updatedID, wantError string
	}{
		{"unchanged", branchTip, "42", ""},
		{"changed ref", sha, "42", "reference changed"},
		{"changed repository", branchTip, "43", "repository identity"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gitReads, repoReads := 0, 0
			g, err := New(Options{Transport: transport(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Host + r.URL.RequestURI() {
				case gitDiscoveryRequest:
					gitReads++
					head := branchTip
					if gitReads == 2 {
						head = tc.updatedHead
					}
					return respond(r, http.StatusOK, gitwire.ContentType, listing(head)), nil
				case "api.github.com/repos/example/action":
					repoReads++
					id := "42"
					if repoReads >= 3 {
						id = tc.updatedID
					}
					return respond(r, http.StatusOK, "application/json", `{"id":`+id+`,"full_name":"example/action"}`), nil
				default:
					return nil, errors.New("unexpected request")
				}
			})})
			if err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			session, err := g.Open(ctx, references.Request{Version: 1, Repository: "example/action", Ref: "HEAD", ExpectedRepositoryID: knownRepositoryID(t, 42)})
			if err != nil {
				t.Fatal(err)
			}
			if got, found, err := session.Reference(ctx, "HEAD"); err != nil || !found || got != branchTip {
				t.Fatalf("initial HEAD = %q, %t, %v", got, found, err)
			}
			if _, err := session.Finish(ctx); (tc.wantError == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("Finish error = %v, want %q", err, tc.wantError)
			}
		})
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
			if hosts.count("github.com") != 2 {
				t.Fatalf("requests = %v, want two reference listing attempts", hosts.recorded())
			}
		})
	}
}

func TestScopedListingFailureLeavesOtherRefsAvailable(t *testing.T) {
	t.Parallel()
	packet := func(payload string) string { return fmt.Sprintf("%04x%s", len(payload)+4, payload) }
	discovery := packet("version 2\n") + packet("ls-refs\n") + "0000"
	failed, succeeded := 0, 0
	client, err := New(Options{Transport: transport(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet && r.URL.Host+r.URL.RequestURI() == gitDiscoveryRequest {
			return respond(r, http.StatusOK, gitwire.ContentType, discovery), nil
		}
		if r.Method != http.MethodPost || r.URL.Host+r.URL.Path != "github.com/example/action.git/git-upload-pack" {
			return nil, fmt.Errorf("unexpected Git request %s %s", r.Method, r.URL)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		if strings.Contains(string(body), "ref-prefix refs/tags/v1") {
			failed++
			return respond(r, http.StatusServiceUnavailable, "", ""), nil
		}
		if !strings.Contains(string(body), "ref-prefix refs/heads/main") {
			return nil, fmt.Errorf("unexpected Git ref query %q", body)
		}
		succeeded++
		return respond(r, http.StatusOK, "application/x-git-upload-pack-result", packet(branchTip+" refs/heads/main\n")+"0000"), nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	client.pauseBeforeRetryingTransientFailure = 0
	const repo = "example/action"
	ctx := t.Context()
	if listing, _, err := client.listings.getForRef(ctx, client, repo, requiredRefListing, "v1"); listing != nil || !errors.Is(err, errEnvironment) || failed != 2 {
		t.Fatalf("v1 listing = %v, %v; failed requests = %d", listing, err, failed)
	}
	listing, missing, err := client.listings.getForRef(ctx, client, repo, requiredRefListing, "main")
	if err != nil || missing != nil || listing == nil || listing.refs["refs/heads/main"] != branchTip || succeeded != 1 {
		t.Fatalf("main listing = %v, %v, %v; successful requests = %d", listing, missing, err, succeeded)
	}
}

func TestOpenVerifiesExpectedRepository(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"same", `{"id":42,"full_name":"example/action"}`, true},
		{"replacement", `{"id":43,"full_name":"example/action"}`, false},
		{"unknown", `{"full_name":"example/action"}`, false},
	} {
		for _, attached := range []bool{false, true} {
			hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "github.com" {
					return respond(r, 200, gitwire.ContentType, actionListing()), nil
				}
				return respond(r, 200, "application/json", tc.body), nil
			}}
			g, err := New(Options{Transport: hosts})
			if err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			access := &repositoryAccessOfOneLookup{github: g}
			if attached {
				listing, err := refListingOfAdvertisement(t, listing(sha))
				if err != nil {
					t.Fatal(err)
				}
				listing.repository = "example/action"
				access.listing = listing
			}
			id := knownRepositoryID(t, 42)
			session, err := access.Open(ctx, references.Request{Version: 1, Repository: "example/action", Kind: "action", Ref: "v1", ExpectedRepositoryID: id})
			want := []string{"api.github.com/repos/example/action"}
			if tc.valid {
				want = append(want, gitDiscoveryRequest, want[0])
			}
			if (err == nil) != tc.valid || (session != nil) != tc.valid || session != nil && session.Repository().ID != id || !slices.Equal(hosts.recorded(), want) {
				t.Fatalf("%s attached=%v session=%v err=%v requests=%v, want %v", tc.name, attached, session, err, hosts.recorded(), want)
			}
			if tc.valid {
				if head, found, err := session.Reference(ctx, "HEAD"); !found || head != branchTip || err != nil {
					t.Fatalf("%s attached=%v HEAD = %q, %t, %v", tc.name, attached, head, found, err)
				}
			}
		}
	}
}

func TestListingRecoversAndVerifiesLegacyTag(t *testing.T) {
	t.Parallel()
	attempts := 0
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host + r.URL.RequestURI() {
		case gitDiscoveryRequest:
			attempts++
			if attempts == 1 {
				return respond(r, 503, "", ""), nil
			}
			return respond(r, 200, gitwire.ContentType, listing(branchTip, gitwire.Ref{Name: "refs/tags/v1", Object: tagObject, Peeled: sha})), nil
		case "api.github.com/repos/example/action/git/commits/" + sha:
			return respond(r, 200, "application/json", `{"sha":"`+sha+`"}`), nil
		default:
			return nil, errors.New("unexpected request")
		}
	}}
	g, err := New(Options{Transport: hosts})
	if err != nil {
		t.Fatal(err)
	}
	g.pauseBeforeRetryingTransientFailure = 0
	ctx := t.Context()
	session, err := g.Open(ctx, references.Request{Version: 1, Repository: "example/action", Ref: "v1", Kind: "action"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{tagObject, sha} {
		object, found, err := session.Object(ctx, id)
		if !found || err != nil || id == tagObject && object != (references.RepositoryPeeledTag{Commit: sha}) || id == sha && object != (references.RepositoryCommit{}) {
			t.Fatalf("%s: %v %v", id, object, err)
		}
	}
	if hosts.count("github.com") != 2 || hosts.count("api.github.com") != 1 {
		t.Fatal(hosts.recorded())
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
		return respond(r, http.StatusOK, gitwire.ContentType, strings.Repeat("x", maxGitSmartHTTPResponseBytes+1)), nil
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

func TestLegacyObjectResolvesUnadvertisedNestedTag(t *testing.T) {
	t.Parallel()
	const repo = "api.github.com/repos/example/action"
	const inner = "dddddddddddddddddddddddddddddddddddddddd"
	g, err := New(Options{Transport: transport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host + r.URL.RequestURI() {
		case gitDiscoveryRequest:
			return respond(r, http.StatusOK, gitwire.ContentType, listing(branchTip)), nil
		case repo + "/git/commits/" + sha:
			return respond(r, http.StatusOK, "application/json", `{"sha":"`+sha+`"}`), nil
		case repo + "/git/tags/" + tagObject:
			return respond(r, http.StatusOK, "application/json", `{"sha":"`+tagObject+`","object":{"sha":"`+inner+`","type":"tag"}}`), nil
		case repo + "/git/tags/" + inner:
			return respond(r, http.StatusOK, "application/json", `{"sha":"`+inner+`","object":{"sha":"`+sha+`","type":"commit"}}`), nil
		case repo + "/git/commits/" + tagObject, repo + "/git/trees/" + tagObject, repo + "/git/commits/" + inner, repo + "/git/trees/" + inner:
			return respond(r, http.StatusNotFound, "", ""), nil
		default:
			return nil, errors.New("unexpected request")
		}
	})})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	session, err := g.Open(ctx, references.Request{Version: 1, Repository: "example/action", Ref: tagObject})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{tagObject, inner} {
		object, found, err := session.Object(ctx, id)
		if want := (references.RepositoryPeeledTag{Commit: sha}); err != nil || !found || object != want {
			t.Fatalf("object %s = %v, %t, %v, want %v", id, object, found, err, want)
		}
	}
}
