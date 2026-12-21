package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/gitwire"
	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/model/availability"
)

func TestRESTNamedSelectionUsesCacheAndRecoveredRawWithNoQuota(t *testing.T) {
	t.Parallel()
	const repo = "example/action"
	reset := time.Now().Add(time.Hour).Unix()
	id := knownRepositoryID(t, 42)
	ctx, tracker := accounting.TrackRequests(t.Context())
	recovered := false
	apiRepositories := 0
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host + r.URL.Path {
		case "github.com/" + repo + ".git/info/refs":
			return respond(r, http.StatusServiceUnavailable, "", ""), nil
		case "api.github.com/rate_limit":
			return respond(r, http.StatusOK, "", fmt.Sprintf(`{"resources":{"core":{"remaining":5,"reset":%d}}}`, reset)), nil
		case "api.github.com/repos/" + repo:
			apiRepositories++
			response := respond(r, http.StatusOK, "", `{"id":42,"full_name":"example/action"}`)
			if apiRepositories == 2 {
				response.Header.Set("X-RateLimit-Remaining", "0")
				response.Header.Set("X-RateLimit-Reset", strconv.FormatInt(reset, 10))
			}
			return response, nil
		case "api.github.com/repos/" + repo + "/git/commits/" + sha:
			return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q}`, sha)), nil
		case "api.github.com/repos/" + repo + "/contents/build/action.yml":
			if r.URL.Query().Get("ref") == sha {
				return respond(r, http.StatusOK, "", actionSource), nil
			}
		case "raw.githubusercontent.com/" + repo + "/" + sha + "/cached/action.yml":
			return respond(r, http.StatusOK, rawText, actionSource), nil
		case "raw.githubusercontent.com/" + repo + "/" + sha + "/test/action.yml":
			if recovered {
				return respond(r, http.StatusOK, rawText, actionSource), nil
			}
		}
		t.Errorf("unexpected request %s", r.URL)
		return nil, errors.New("unexpected request")
	}}
	resolutions := 0
	client, err := New(Options{Transport: hosts, CacheDir: t.TempDir(), Mirrors: references.NoMirrors, Resolver: func() references.Resolver {
		return resolveFunc(func(_ context.Context, req references.Request) (references.ResolutionRecord, error) {
			resolutions++
			if req.ExpectedRepositoryID != id || req.Ref != "v1" || req.Kind != "action" {
				t.Errorf("REST resolver request = %+v", req)
			}
			return references.ResolutionRecord{Version: 1, Repository: req.Repository, Commit: sha, SelectedObject: tagObject, SelectedRef: "refs/tags/v1", ObservedAt: "2026-11-12T00:00:00Z", FetchLog: json.RawMessage(`{}`)}, nil
		})
	}})
	if err != nil {
		t.Fatal(err)
	}
	lookup := func(spec string) actions.Manifest {
		t.Helper()
		file, err := client.Lookup(ctx, ref(t, spec))
		if err != nil || !file.Available() || file.Content() != actionSource || file.Identity().Commit() != sha {
			t.Fatalf("%s = %+v, %v", spec, file, err)
		}
		return file
	}
	lookup(repo + "/cached@" + sha)
	first := lookup(repo + "/build@v1").Selection()
	if first.Identity().RepositoryID() != id || first.Object() != tagObject || first.Route().Reference() != "refs/tags/v1" {
		t.Fatalf("REST selection = %+v", first)
	}
	quotas := tracker.Statistics().Quotas
	if len(quotas) != 1 || quotas[0].Remaining == nil || *quotas[0].Remaining != 0 {
		t.Fatalf("REST quota = %+v, want zero core remaining", quotas)
	}
	recovered = true
	before := len(hosts.recorded())
	for _, directory := range []string{"cached", "test"} {
		selection := lookup(repo + "/" + directory + "@v1").Selection()
		if selection.Identity().RepositoryID() != id || selection.Identity().Directory() != directory ||
			selection.Object() != first.Object() || selection.Route() != first.Route() || selection.ObservedAt() != first.ObservedAt() {
			t.Errorf("%s selection = %+v, first = %+v", directory, selection, first)
		}
		if directory == "cached" && len(hosts.recorded()) != before {
			t.Errorf("cached manifest caused requests: %v", hosts.recorded()[before:])
		}
	}
	if resolutions != 1 || len(hosts.recorded()) != before+1 {
		t.Errorf("resolver calls = %d, requests after recovery = %v", resolutions, hosts.recorded()[before:])
	}
}

func TestGitListedSelectionAfterObservedRepositoryIDVerifiesIdentity(t *testing.T) {
	t.Parallel()
	for _, tc := range []laterRepositoryIdentityRead{
		{name: "same repository", status: http.StatusOK, id: 42},
		{name: "replaced repository", status: http.StatusOK, id: 43},
		{name: "identity check unavailable", status: http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			testGitListedSelectionAfterObservedRepositoryID(t, tc)
		})
	}
}

type laterRepositoryIdentityRead struct {
	name   string
	status int
	id     uint64
}

func testGitListedSelectionAfterObservedRepositoryID(t *testing.T, later laterRepositoryIdentityRead) {
	t.Helper()
	const repo = "example/action"
	const api = "api.github.com/repos/" + repo
	identity := laterRepositoryIdentityRead{status: http.StatusOK, id: 42}
	repositoryReads := 0
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host + r.URL.Path {
		case "github.com/" + repo + ".git/info/refs":
			body := listing(sha, gitwire.Ref{Name: "refs/heads/v2", Object: branchTip}, gitwire.Ref{Name: "refs/tags/v1", Object: tagObject, Peeled: sha})
			return respond(r, http.StatusOK, gitwire.ContentType, body), nil
		case "raw.githubusercontent.com/" + repo + "/" + sha + "/build/action.yml":
			return respond(r, http.StatusServiceUnavailable, "", ""), nil
		case api:
			repositoryReads++
			if identity.status != http.StatusOK {
				return respond(r, identity.status, "", ""), nil
			}
			return respond(r, http.StatusOK, "", fmt.Sprintf(`{"id":%d,"full_name":"example/action"}`, identity.id)), nil
		case api + "/git/commits/" + sha:
			return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q}`, sha)), nil
		case api + "/contents/build/action.yml":
			if r.URL.Query().Get("ref") == sha {
				return respond(r, http.StatusOK, "", actionSource), nil
			}
		case "raw.githubusercontent.com/" + repo + "/" + branchTip + "/other/action.yml":
			return respond(r, http.StatusOK, rawText, actionSource), nil
		}
		t.Errorf("unexpected request %s", r.URL)
		return nil, errors.New("unexpected request")
	}}
	client, err := New(Options{Transport: hosts, CacheDir: t.TempDir(), Mirrors: references.NoMirrors, Resolver: func() references.Resolver {
		return resolveFunc(func(ctx context.Context, req references.Request) (references.ResolutionRecord, error) {
			listed := refListingGivenToResolver(ctx)
			if listed == nil {
				t.Errorf("resolver request without a Git listing: %+v", req)
				return references.ResolutionRecord{}, errors.New("missing listing")
			}
			for _, name := range []string{"refs/tags/" + req.Ref, "refs/heads/" + req.Ref} {
				if object, ok := listed.refs[name]; ok {
					commit := object
					if peeled, tag := listed.peeled[object]; tag {
						commit = peeled
					}
					return references.ResolutionRecord{Version: 1, Repository: req.Repository, Commit: commit, SelectedObject: object, SelectedRef: name, ObservedAt: listed.observedAt, FetchLog: json.RawMessage(`{}`)}, nil
				}
			}
			t.Errorf("unlisted ref %s", req.Ref)
			return references.ResolutionRecord{}, errors.New("unlisted ref")
		})
	}})
	if err != nil {
		t.Fatal(err)
	}
	confirmed, err := client.Lookup(t.Context(), ref(t, repo+"/build@v1"))
	if err != nil || !confirmed.Available() || confirmed.Identity().Commit() != sha || confirmed.Identity().RepositoryID() != knownRepositoryID(t, 42) {
		t.Fatalf("REST lookup = %+v, %v", confirmed, err)
	}
	identity, readsBefore, requestsBefore := later, repositoryReads, len(hosts.recorded())
	listed, err := client.Lookup(t.Context(), ref(t, repo+"/other@v2"))
	identityReads := 1
	if later.status == http.StatusServiceUnavailable {
		identityReads = 2
	}
	if repositoryReads != readsBefore+identityReads {
		t.Errorf("Git-listed selection made %d repository identity reads, want %d", repositoryReads-readsBefore, identityReads)
	}
	switch {
	case later.status == http.StatusOK && later.id != 42:
		if err != nil || listed.Reason() != availability.FailedReason {
			t.Errorf("Git-listed lookup from replaced repository = %+v, %v", listed, err)
		}
		if requests := hosts.recorded()[requestsBefore:]; len(requests) != 1 {
			t.Errorf("requests after the failed identity check = %v", requests)
		}
	case later.status == http.StatusOK:
		if err != nil || !listed.Available() || listed.Identity().Commit() != branchTip || listed.Identity().RepositoryID() != knownRepositoryID(t, later.id) {
			t.Errorf("Git-listed lookup = %+v, %v", listed, err)
		}
	default:
		if err != nil || !listed.Available() || listed.Identity().Commit() != branchTip || !listed.Identity().RepositoryID().IsZero() {
			t.Errorf("Git-listed lookup without an identity check = %+v, %v", listed, err)
		}
	}
}

func TestNamedRESTRepositoryReplacementBlocksConcurrentAndLaterPublication(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		replacement bool
	}{{"repository replacement", true}, {"transient check failure", false}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cache := t.TempDir()
			synctest.Test(t, func(t *testing.T) {
				const repo = "example/action"
				const api = "api.github.com/repos/" + repo
				raw := "raw.githubusercontent.com/" + repo + "/" + sha + "/"
				closing, releaseClose := make(chan struct{}), make(chan struct{})
				pending, releasePending := make(chan struct{}), make(chan struct{})
				repoReads := 0
				hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
					switch r.URL.Host + r.URL.RequestURI() {
					case "github.com/" + repo + ".git/info/refs?service=git-upload-pack":
						return respond(r, http.StatusServiceUnavailable, "", ""), nil
					case api:
						repoReads++
						if repoReads == 1 {
							return respond(r, http.StatusOK, "", `{"id":42,"full_name":"example/action"}`), nil
						}
						if repoReads == 2 {
							close(closing)
							<-releaseClose
						}
						if tc.replacement {
							return respond(r, http.StatusOK, "", `{"id":43,"full_name":"example/action"}`), nil
						}
						return respond(r, http.StatusServiceUnavailable, "", ""), nil
					case api + "/git/commits/" + sha:
						return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q}`, sha)), nil
					case api + "/contents/build/action.yml?ref=" + sha:
						return respond(r, http.StatusOK, "", actionSource), nil
					case raw + "pending/action.yml":
						close(pending)
						<-releasePending
						return respond(r, http.StatusOK, rawText, actionSource), nil
					case raw + "cached/action.yml", raw + "raw/action.yml":
						return respond(r, http.StatusOK, rawText, actionSource), nil
					default:
						return nil, fmt.Errorf("unexpected request %s", r.URL)
					}
				}}
				id := knownRepositoryID(t, 42)
				client, err := New(Options{Transport: hosts, CacheDir: cache, Resolver: func() references.Resolver {
					return resolveFunc(func(_ context.Context, req references.Request) (references.ResolutionRecord, error) {
						if req.ExpectedRepositoryID != id {
							t.Errorf("resolver repository ID = %v, want %v", req.ExpectedRepositoryID, id)
						}
						return references.ResolutionRecord{Version: 1, Repository: req.Repository, Commit: sha, SelectedObject: tagObject, SelectedRef: "refs/tags/v1", ObservedAt: "2026-11-12T00:00:00Z", FetchLog: json.RawMessage(`{}`)}, nil
					})
				}})
				if err != nil {
					t.Fatal(err)
				}
				cached := ref(t, repo+"/cached@"+sha)
				if manifest, err := client.Lookup(t.Context(), cached); err != nil || !manifest.Available() {
					t.Fatalf("warm cache = %+v, %v", manifest, err)
				}
				type result struct {
					manifest actions.Manifest
					err      error
				}
				lookup := func(reference actions.Reference) <-chan result {
					done := make(chan result, 1)
					go func() {
						manifest, err := client.Lookup(t.Context(), reference)
						done <- result{manifest, err}
					}()
					return done
				}
				build := lookup(ref(t, repo+"/build@v1"))
				<-closing
				pendingRef := ref(t, repo+"/pending@v1")
				sibling := lookup(pendingRef)
				<-pending
				close(releaseClose)
				first := <-build
				if first.err != nil || first.manifest.Reason() != availability.FailedReason {
					t.Errorf("first REST lookup = %+v", first)
				}
				close(releasePending)
				inFlight := <-sibling
				if !tc.replacement {
					if inFlight.err != nil || !inFlight.manifest.Available() || !inFlight.manifest.Identity().RepositoryID().IsZero() {
						t.Errorf("transient failure promoted the opening ID or prevented raw recovery: %+v", inFlight)
					}
					return
				}
				if inFlight.err != nil || inFlight.manifest.Reason() != availability.FailedReason {
					t.Errorf("concurrent raw lookup = %+v", inFlight)
				}
				before := len(hosts.recorded())
				for _, spec := range []string{repo + "/cached@v1", "Example/Action/raw@v2", repo + "/cached@" + sha} {
					manifest, err := client.Lookup(t.Context(), ref(t, spec))
					if err != nil || manifest.Reason() != availability.FailedReason {
						t.Errorf("%s after replacement = %+v, %v", spec, manifest, err)
					}
				}
				if requests := hosts.recorded()[before:]; len(requests) != 0 {
					t.Errorf("requests after replacement = %v", requests)
				}
				if _, err := os.Stat(client.namedCachePath(pendingRef)); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("concurrent lookup published a named selection: %v", err)
				}
			})
		})
	}
}

func TestNamedSelectionSurvivesListingEvictionAndMovedTag(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		firstREST bool
		laterREST bool
	}{
		{name: "Git to Git"},
		{name: "Git to REST", laterREST: true},
		{name: "REST to REST", firstREST: true, laterREST: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			const repository = "example/action"
			const repo = "/repos/" + repository
			commit, object := sha, tagObject
			id := uint64(42)
			moved := false
			hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
				path := strings.ToLower(r.URL.Path)
				switch r.URL.Host {
				case "github.com":
					if path == "/"+repository+".git/info/refs" && tc.firstREST && !moved {
						return respond(r, http.StatusServiceUnavailable, "", ""), nil
					}
					body := listing(commit, gitwire.Ref{Name: "refs/heads/main", Object: commit}, gitwire.Ref{Name: "refs/tags/v1", Object: object, Peeled: commit})
					return respond(r, http.StatusOK, gitwire.ContentType, body), nil
				case "raw.githubusercontent.com":
					if moved && tc.laterREST {
						return respond(r, http.StatusServiceUnavailable, "", ""), nil
					}
					switch path {
					case "/" + repository + "/" + sha + "/build/action.yml", "/" + repository + "/" + sha + "/test/action.yml":
						return respond(r, http.StatusOK, rawText, actionSource), nil
					}
				case "api.github.com":
					switch path {
					case repo:
						return respond(r, http.StatusOK, "", fmt.Sprintf(`{"id":%d,"full_name":%q}`, id, repository)), nil
					case repo + "/git/commits/" + sha:
						return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q}`, sha)), nil
					case repo + "/contents/build/action.yml", repo + "/contents/test/action.yml":
						if r.URL.Query().Get("ref") == sha {
							return respond(r, http.StatusOK, "", actionSource), nil
						}
					}
				}
				t.Errorf("unexpected request %s", r.URL)
				return nil, errors.New("unexpected request")
			}}
			resolutions := 0
			client, err := New(Options{Transport: hosts, Mirrors: references.NoMirrors, Resolver: func() references.Resolver {
				return resolveFunc(func(ctx context.Context, req references.Request) (references.ResolutionRecord, error) {
					resolutions++
					if req.Kind != "action" || req.Ref != "v1" {
						t.Errorf("unexpected resolver request %+v", req)
					}
					observedAt := "2026-11-12T00:00:00Z"
					selectedObject, selectedCommit := object, commit
					if listed := refListingGivenToResolver(ctx); listed != nil {
						selectedObject = listed.refs["refs/tags/v1"]
						selectedCommit, observedAt = listed.peeled[selectedObject], listed.observedAt
					} else if req.ExpectedRepositoryID != knownRepositoryID(t, id) {
						t.Errorf("REST request lost repository identity: %+v", req)
					}
					return references.ResolutionRecord{Version: 1, Repository: req.Repository, Commit: selectedCommit, SelectedObject: selectedObject, SelectedRef: "refs/tags/v1", ObservedAt: observedAt, FetchLog: json.RawMessage(`{}`)}, nil
				})
			}})
			if err != nil {
				t.Fatal(err)
			}
			first, err := client.Lookup(t.Context(), ref(t, repository+"/build@v1"))
			if err != nil || !first.Available() || first.Identity().Commit() != sha || first.Selection().Object() != tagObject {
				t.Fatalf("first action = %+v, %v", first, err)
			}
			for i := range maxCachedRefListings {
				_, missing, err := client.listings.get(t.Context(), client, fmt.Sprintf("example/fill-%d", i), optionalRefListing)
				if err != nil || missing != nil {
					t.Fatalf("listing used for eviction = %v, %v", missing, err)
				}
			}
			moved, commit, object = true, branchTip, strings.Repeat("e", 40)
			listed, missing, err := client.listings.get(t.Context(), client, repository, requiredRefListing)
			if err != nil || missing != nil || listed == nil || listed.refs["refs/tags/v1"] != object {
				t.Fatalf("reloaded listing = %v, %v, %v, want moved tag", listed, missing, err)
			}
			second, err := client.Lookup(t.Context(), ref(t, "Example/Action/test@v1"))
			if err != nil || !second.Available() || second.Content() != actionSource || second.Identity().Directory() != "test" ||
				second.Identity().Commit() != sha || second.Selection().Object() != first.Selection().Object() ||
				second.Selection().Route() != first.Selection().Route() || second.Selection().ObservedAt() != first.Selection().ObservedAt() || resolutions != 1 {
				t.Errorf("second action = %+v, %v, resolver calls = %d", second, err, resolutions)
			}
			if tc.laterREST {
				if second.Identity().RepositoryID() != knownRepositoryID(t, 42) {
					t.Errorf("REST action lost its verified repository ID: %v", second.Identity())
				}
				id = 43
				third, err := client.Lookup(t.Context(), ref(t, repository+"/lint@v1"))
				if err != nil || third.Available() || third.Reason() != availability.FailedReason || resolutions != 1 {
					t.Errorf("replaced repository = %+v, %v, resolver calls = %d", third, err, resolutions)
				}
			}
		})
	}
}

func TestConcurrentNamedLookupsConvergeOnFirstSelection(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		started, finishFirst := make(chan struct{}), make(chan struct{})
		var resolutions atomic.Int32
		const observed = "2026-11-12T00:00:00Z"
		hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
			switch r.URL.Host + r.URL.Path {
			case "github.com/example/action.git/info/refs":
				return respond(r, http.StatusOK, gitwire.ContentType, actionListing()), nil
			case "raw.githubusercontent.com/example/action/" + sha + "/build/action.yml", "raw.githubusercontent.com/example/action/" + sha + "/test/action.yml":
				return respond(r, http.StatusOK, rawText, actionSource), nil
			default:
				t.Errorf("unexpected request %s", r.URL)
				return nil, errors.New("unexpected request")
			}
		}}
		client, err := New(Options{Transport: hosts, Resolver: func() references.Resolver {
			return resolveFunc(func(_ context.Context, req references.Request) (references.ResolutionRecord, error) {
				result := references.ResolutionRecord{Version: 1, Repository: req.Repository, Commit: sha, SelectedObject: tagObject, SelectedRef: "refs/tags/v1", ObservedAt: observed, FetchLog: json.RawMessage(`{}`)}
				if resolutions.Add(1) == 1 {
					close(started)
					<-finishFirst
					result.Commit, result.SelectedObject, result.ObservedAt = branchTip, branchTip, "2026-11-12T00:00:01Z"
				}
				return result, nil
			})
		}})
		if err != nil {
			t.Fatal(err)
		}
		build, test := ref(t, "example/action/build@v1"), ref(t, "example/action/test@v1")
		lookup := func(reference actions.Reference) {
			manifest, err := client.Lookup(t.Context(), reference)
			if err != nil || !manifest.Available() || manifest.Identity().Commit() != sha || manifest.Selection().Object() != tagObject || manifest.Selection().ObservedAt() != observed {
				t.Errorf("%s = %+v, %v", reference.Directory(), manifest, err)
			}
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			lookup(build)
		}()
		<-started
		lookup(test)
		close(finishFirst)
		<-done
		if resolutions.Load() != 2 || hosts.count("github.com") != 1 {
			t.Errorf("resolver calls = %d, requests = %v", resolutions.Load(), hosts.recorded())
		}
	})
}
