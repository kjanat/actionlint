package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/integrations/network"
	gitremoterefs "github.com/kjanat/git-remote-refs"
)

const sessionTree = "1fb2e4d4034fb76fd7a2b82fdd9e813d73f144aa"

func sessionFixtureListing() *refListing {
	return &refListing{
		objectFormat: gitremoterefs.SHA1, repository: "example/action", observedAt: "2026-12-18T00:00:00Z",
		refs:    map[string]string{"refs/v1": directoryCommit, "refs/tags/v1": sessionTree},
		objects: map[string]references.RepositoryObject{},
	}
}

func TestResolutionObjectSession(t *testing.T) {
	t.Parallel()
	pack := directoryPack(t)
	for _, tc := range []struct {
		name                                                             string
		selectedCached, alternateCached, failDiscovery, missingAlternate bool
		wantRequests, wantWarnings                                       int
	}{
		{name: "two misses", wantRequests: 3, wantWarnings: 1},
		{name: "one miss", selectedCached: true, wantRequests: 2, wantWarnings: 1},
		{name: "no misses", selectedCached: true, alternateCached: true, wantWarnings: 1},
		{name: "missing alternative", missingAlternate: true, wantRequests: 3},
		{name: "optional discovery fails", selectedCached: true, failDiscovery: true, wantRequests: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			listing := sessionFixtureListing()
			if tc.selectedCached {
				listing.objects[directoryCommit] = references.RepositoryCommit{}
			}
			if tc.alternateCached {
				listing.objects[sessionTree] = references.RepositoryTree{}
			}
			hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
				if r.Method == http.MethodGet {
					if tc.failDiscovery {
						return nil, errors.New("offline")
					}
					return respond(r, 200, advertisementType, discoveryBody), nil
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					return nil, err
				}
				if tc.missingAlternate && strings.Contains(string(body), "want "+sessionTree) {
					message := "ERR upload-pack: not our ref " + sessionTree
					return respond(r, 200, resultType, fmt.Sprintf("%04x%s", len(message)+4, message)), nil
				}
				return respond(r, 200, resultType, pack), nil
			}}
			g, err := New(Options{Transport: hosts})
			if err != nil {
				t.Fatal(err)
			}
			ctx, warnings := network.WithSession(t.Context(), network.Options{})
			ctx, tracker := accounting.TrackRequests(ctx)
			result, err := references.BindRepositoryAccess(g.DefaultResolver(), &repositoryAccessOfOneLookup{github: g, listing: listing}).Resolve(ctx, references.Request{Version: 1, Repository: listing.repository, Ref: "v1", Kind: "action"})
			if err != nil || result.Commit != directoryCommit || result.SelectedRef != "refs/v1" {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if len(warnings.Warnings()) != tc.wantWarnings || hosts.count("github.com") != tc.wantRequests {
				t.Fatalf("requests=%v warnings=%v", hosts.recorded(), warnings.Warnings())
			}
			var attempts uint64
			for _, group := range tracker.Statistics().Requests {
				attempts += group.Attempts
			}
			if attempts != uint64(tc.wantRequests) {
				t.Fatalf("accounting attempts=%d want %d", attempts, tc.wantRequests)
			}
		})
	}
}

func TestFailedCandidateBatchReusesDiscovery(t *testing.T) {
	t.Parallel()
	pack := directoryPack(t)
	missing := strings.Repeat("f", 40)
	first := strings.Repeat("1", 40)
	for _, tc := range []struct {
		name                                     string
		shared, batchForbidden, forbidden, found bool
		requests                                 int
	}{
		{name: "missing sibling", found: true, requests: 4},
		{name: "batch forbidden", batchForbidden: true, requests: 2},
		{name: "retry forbidden", forbidden: true, requests: 3},
		{name: "shared listing", shared: true, requests: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			listing := sessionFixtureListing()
			listing.exact = map[string]bool{"refs/v1": true, "refs/tags/v1": true}
			listing.refs["refs/tags/v1"] = missing
			listing.covered = map[string]bool{"v1": true}
			if tc.shared {
				listing.covered["v2"] = true
			}
			listing.exact["refs/heads/v1"] = true
			listing.refs["refs/heads/v1"] = first
			listing.peeled = map[string]string{}
			discoveries := 0
			hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
				if r.Method == http.MethodGet {
					discoveries++
					return respond(r, 200, advertisementType, discoveryBody), nil
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					return nil, err
				}
				if tc.batchForbidden {
					if r.Method != http.MethodPost || strings.Count(string(body), "want ") != 3 {
						t.Errorf("expected a batch POST, got %s %q", r.Method, body)
					}
					return respond(r, 403, "text/plain", "forbidden"), nil
				}
				if strings.Contains(string(body), "want "+missing) {
					message := "ERR upload-pack: not our ref " + missing
					return respond(r, 200, resultType, fmt.Sprintf("%04x%s", len(message)+4, message)), nil
				}
				if strings.Contains(string(body), "want "+first) && tc.forbidden {
					return respond(r, 403, "text/plain", "forbidden"), nil
				}
				// The pack contains directoryCommit and omits first.
				return respond(r, 200, resultType, pack), nil
			}}
			g, err := New(Options{Transport: hosts})
			if err != nil {
				t.Fatal(err)
			}
			if err := g.withGitObjectSession(t.Context(), listing.repository, func(s *gitremoterefs.Session) error { listing.fetchCandidates(s, false); return nil }); err != nil {
				t.Fatal(err)
			}
			if _, ok := listing.objects[directoryCommit].(references.RepositoryCommit); ok != tc.found || listing.objects[first] != nil || listing.objects[missing] != nil || discoveries != 1 || hosts.count("github.com") != tc.requests {
				t.Fatalf("objects=%v requests=%v", listing.objects, hosts.recorded())
			}
		})
	}
}

func TestResolutionSessionCancellationDoesNotRetainTransfer(t *testing.T) {
	t.Parallel()
	pack := directoryPack(t)
	listing := sessionFixtureListing()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cancelSecond := true
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet {
			return respond(r, 200, advertisementType, discoveryBody), nil
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		if cancelSecond && strings.Contains(string(body), "want "+sessionTree) {
			cancel()
			return nil, r.Context().Err()
		}
		return respond(r, 200, resultType, pack), nil
	}}
	g, err := New(Options{Transport: hosts})
	if err != nil {
		t.Fatal(err)
	}
	resolver := references.BindRepositoryAccess(g.DefaultResolver(), &repositoryAccessOfOneLookup{github: g, listing: listing})
	request := references.Request{Version: 1, Repository: listing.repository, Ref: "v1", Kind: "action"}
	if _, err := resolver.Resolve(ctx, request); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled resolution: %v", err)
	}
	if !g.requests.TryAcquire(concurrentTransfers) {
		t.Fatal("resolution retained transfer slot")
	}
	g.requests.Release(concurrentTransfers)
	cancelSecond = false
	result, err := resolver.Resolve(t.Context(), request)
	if err != nil || result.Commit != directoryCommit || hosts.count("github.com") != 6 {
		t.Fatalf("result=%+v err=%v requests=%v", result, err, hosts.recorded())
	}
}

func TestWorkflowVerifiesRepositoryBeforeFetchingAmbiguousTag(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	pack := directoryPack(t)
	literal := strings.Repeat("1", 40)
	refs := "0035" + literal + " refs/v1\n003a" + directoryCommit + " refs/tags/v1\n0000"
	var listed, verified, fetched bool
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "api.github.com" {
			verified = listed
			return respond(r, 200, "application/json", `{"id":42,"full_name":"example/action","private":false}`), nil
		}
		if r.Method == http.MethodGet {
			return respond(r, 200, advertisementType, "000eversion 2\n000cls-refs\n0012fetch=shallow\n0000"), nil
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		switch {
		case strings.Contains(string(body), "command=ls-refs"):
			listed = true
			return respond(r, 200, resultType, refs), nil
		case strings.Contains(string(body), "want "+literal):
			cancel()
			return nil, ctx.Err()
		default:
			fetched = verified && strings.Contains(string(body), "want "+directoryCommit)
			return respond(r, 200, resultType, pack), nil
		}
	}}
	g, err := New(Options{Transport: hosts})
	if err != nil {
		t.Fatal(err)
	}
	result, err := references.BindRepositoryAccess(g.DefaultResolver(), g).Resolve(ctx, references.Request{
		Version: 1, Repository: "example/action", Ref: "v1", Kind: "workflow", ExpectedRepositoryID: knownRepositoryID(t, 42),
	})
	if err != nil || !fetched || result.Commit != directoryCommit || result.SelectedRef != "refs/tags/v1" {
		t.Fatalf("result=%+v err=%v listed=%v verified=%v fetched=%v requests=%v", result, err, listed, verified, fetched, hosts.recorded())
	}
}
