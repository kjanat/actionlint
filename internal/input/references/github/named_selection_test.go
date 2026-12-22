package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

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
