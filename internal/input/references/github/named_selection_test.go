package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/gitwire"
	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/model/availability"
)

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
					if listed := refListingFromContext(ctx); listed != nil {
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
