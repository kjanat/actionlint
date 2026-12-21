package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/model/availability"
)

var (
	tagObject = strings.Repeat("b", 40)
	branchTip = strings.Repeat("c", 40)
)

func TestInvalidRepositoryNamesMakeNoRequests(t *testing.T) {
	t.Parallel()
	client := newListingClient(t, Options{Transport: transport(func(r *http.Request) (*http.Response, error) {
		t.Fatalf("invalid repository reached the network: %s", r.URL)
		return nil, nil
	})}, &listingResolver{})
	for _, spec := range []string{"example/..@" + sha, "example/..@v1", "../action@v1"} {
		manifest, err := client.Lookup(t.Context(), ref(t, spec))
		if err != nil || manifest.Reason() != availability.FailedReason {
			t.Fatalf("%s=%v,%v", spec, manifest, err)
		}
	}
}

func verifyTagIsNotCommit(t *testing.T, r *http.Request) (*http.Response, error) {
	t.Helper()
	if r.URL.Path == "/repos/example/action/git/commits/"+tagObject {
		return respond(r, http.StatusNotFound, "", ""), nil
	}
	return restFallback(t, r)
}

func TestMissingCommitForTagWithUnavailableListingFallsBackToAPI(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                   string
		quota, remaining       int
		observedRepo, triedTag bool
	}{
		{name: "five requests and no repository observation", quota: 5},
		{name: "four requests left after repository observation", quota: 66, observedRepo: true},
		{name: "speculative commit returned 404", quota: 66, remaining: 60, observedRepo: true, triedTag: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				const repo = "api.github.com/repos/example/action"
				const rateLimit = "api.github.com/rate_limit"
				const listingURL = "github.com/example/action.git/info/refs?service=git-upload-pack"
				raw := "raw.githubusercontent.com/example/action/" + tagObject + "/"
				commit := repo + "/git/commits/" + sha
				tagCommit := repo + "/git/commits/" + tagObject
				yml, yaml := repo+"/contents/action.yml?ref="+sha, repo+"/contents/action.yaml?ref="+sha
				start := time.Now()
				reset := start.Add(time.Hour).Unix()
				repoReads := 0
				hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
					switch r.URL.Host + r.URL.RequestURI() {
					case raw + "action.yml", raw + "action.yaml":
						return respond(r, http.StatusNotFound, rawText, ""), nil
					case listingURL:
						time.Sleep(time.Second)
						return respond(r, http.StatusServiceUnavailable, "", ""), nil
					case rateLimit:
						return respond(r, http.StatusOK, "", fmt.Sprintf(`{"resources":{"core":{"remaining":%d,"reset":%d}}}`, tc.quota, reset)), nil
					case repo:
						repoReads++
						response := respond(r, http.StatusOK, "", `{"id":42,"full_name":"example/action"}`)
						if repoReads == 1 {
							if speculative := time.Since(start) < time.Second; speculative != tc.observedRepo {
								t.Errorf("initial repository request was speculative = %t", speculative)
							}
							if tc.observedRepo && !tc.triedTag {
								response.Header.Set("X-RateLimit-Remaining", "4")
								response.Header.Set("X-RateLimit-Reset", strconv.FormatInt(reset, 10))
							}
						}
						return response, nil
					case tagCommit, yml:
						return respond(r, http.StatusNotFound, "", ""), nil
					case commit:
						return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q}`, sha)), nil
					case yaml:
						return respond(r, http.StatusOK, "", actionSource), nil
					default:
						t.Errorf("unexpected request %s", r.URL)
						return nil, errors.New("unexpected request")
					}
				}}
				repoID := knownRepositoryID(t, 42)
				resolutions := 0
				client, err := New(Options{Transport: hosts, Resolver: func() references.Resolver {
					return resolveFunc(func(ctx context.Context, r references.Request) (references.ResolutionRecord, error) {
						resolutions++
						if refListingGivenToResolver(ctx) != nil || r.ExpectedRepositoryID != repoID || r.Ref != tagObject {
							t.Errorf("REST resolver request = %+v", r)
						}
						return references.ResolutionRecord{Version: 1, Repository: "example/action", RepositoryID: repoID, Commit: sha, SelectedObject: tagObject, ObservedAt: "2026-11-12T00:00:00Z", FetchLog: json.RawMessage(`{}`)}, nil
					})
				}})
				if err != nil {
					t.Fatal(err)
				}
				ctx, tracker := accounting.TrackRequests(t.Context())
				manifest, err := client.Lookup(ctx, ref(t, "example/action@"+tagObject))
				if err != nil || !manifest.Available() || manifest.Filename() != "action.yaml" || manifest.Content() != actionSource ||
					manifest.Identity().RepositoryID() != repoID || manifest.Identity().Commit() != sha || manifest.Selection().Object() != tagObject ||
					!manifest.Selection().Route().Object() || resolutions != 1 {
					t.Errorf("manifest=%v,%v, resolver calls=%d", manifest, err, resolutions)
				}
				before := []string{raw + "action.yml", raw + "action.yaml"}
				rest := []string{rateLimit, repo}
				if tc.triedTag {
					rest = append(rest, tagCommit)
				}
				if repoReads != 2 || !matchesPinnedProbeRequests(hosts.recorded(), before, rest, []string{commit, yml, yaml, repo}, true, false) {
					t.Errorf("unexpected requests: %v", hosts.recorded())
				}
				quotas := tracker.Statistics().Quotas
				if len(quotas) != 1 || quotas[0].Remaining == nil || *quotas[0].Remaining != uint64(tc.remaining) {
					t.Errorf("quota = %+v, want %d remaining", quotas, tc.remaining)
				}
			})
		})
	}
}

func TestRESTTagObjectCacheSupportsBothObjectAndCommit(t *testing.T) {
	t.Parallel()
	for _, warmCommit := range []bool{false, true} {
		t.Run(fmt.Sprintf("warm_commit=%t", warmCommit), func(t *testing.T) {
			t.Parallel()
			cache := t.TempDir()
			hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
				switch r.URL.Host {
				case "raw.githubusercontent.com":
					if strings.Contains(r.URL.Path, "/"+sha+"/") {
						return respond(r, http.StatusServiceUnavailable, "", ""), nil
					}
					return respond(r, http.StatusNotFound, rawText, ""), nil
				case "github.com":
					return respond(r, http.StatusServiceUnavailable, "", ""), nil
				}
				if r.URL.Path == "/repos/example/action/git/commits/"+tagObject {
					return verifyTagIsNotCommit(t, r)
				}
				return restFallback(t, r)
			}}
			client, err := New(Options{CacheDir: cache, Transport: hosts, Resolver: func() references.Resolver {
				return resolveFunc(func(_ context.Context, request references.Request) (references.ResolutionRecord, error) {
					return references.ResolutionRecord{Version: 1, Repository: request.Repository, RepositoryID: knownRepositoryID(t, 42), Commit: sha, SelectedObject: request.Ref, ObservedAt: "2026-11-12T00:00:00Z", FetchLog: json.RawMessage(`{}`)}, nil
				})
			}})
			if err != nil {
				t.Fatal(err)
			}
			if warmCommit {
				manifest, err := client.Lookup(t.Context(), ref(t, "example/action@"+sha))
				if err != nil || !manifest.Available() {
					t.Fatalf("warm commit=%v error=%v", manifest, err)
				}
			}
			manifest, err := client.Lookup(t.Context(), ref(t, "example/action@"+tagObject))
			if err != nil || !manifest.Available() || manifest.Identity().Commit() != sha {
				t.Fatalf("tag=%v error=%v", manifest, err)
			}
			for _, mode := range []Mode{Online, Offline} {
				cached, err := New(Options{Mode: mode, CacheDir: cache, Transport: transport(func(r *http.Request) (*http.Response, error) {
					t.Errorf("cached lookup sent %s", r.URL)
					return nil, errors.New("unexpected network request")
				})})
				if err != nil {
					t.Fatal(err)
				}
				for _, object := range []string{tagObject, sha} {
					hit, err := cached.Lookup(t.Context(), ref(t, "example/action@"+object))
					if err != nil || !hit.Available() || hit.Identity().Commit() != sha || hit.Selection().Object() != object {
						t.Errorf("mode=%v object=%s: cached=%v error=%v", mode, object, hit, err)
					}
				}
			}
		})
	}
}

func TestRESTFallbackRechecksReusedIdentityBeforePublishingCachedTag(t *testing.T) {
	t.Parallel()
	cache := t.TempDir()
	const repo = "api.github.com/repos/example/action"
	const git = "github.com/example/action.git/info/refs?service=git-upload-pack"
	raw := "raw.githubusercontent.com/example/action/" + tagObject + "/"
	tagCommit := repo + "/git/commits/" + tagObject
	replaced := false
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host + r.URL.RequestURI() {
		case raw + "action.yml", raw + "action.yaml":
			return respond(r, http.StatusNotFound, rawText, ""), nil
		case git:
			return respond(r, http.StatusServiceUnavailable, "", ""), nil
		case tagCommit:
			replaced = true
			return respond(r, http.StatusNotFound, "", ""), nil
		case repo:
			id := 42
			if replaced {
				id = 43
			}
			return respond(r, http.StatusOK, "", fmt.Sprintf(`{"id":%d,"full_name":"example/action"}`, id)), nil
		}
		return restFallback(t, r)
	}}
	repoID := knownRepositoryID(t, 42)
	client, err := New(Options{CacheDir: cache, Transport: hosts, Resolver: func() references.Resolver {
		return resolveFunc(func(_ context.Context, request references.Request) (references.ResolutionRecord, error) {
			if request.ExpectedRepositoryID != repoID {
				t.Errorf("resolver expected repository ID = %v, want %v", request.ExpectedRepositoryID, repoID)
			}
			return references.ResolutionRecord{Version: 1, Repository: request.Repository, Commit: sha, SelectedObject: request.Ref, ObservedAt: "2026-11-12T00:00:00Z", FetchLog: json.RawMessage(`{}`)}, nil
		})
	}})
	if err != nil {
		t.Fatal(err)
	}
	if warm, err := client.Lookup(t.Context(), ref(t, "example/action@"+sha)); err != nil || !warm.Available() || warm.Identity().RepositoryID() != repoID {
		t.Fatalf("warm commit = %+v, %v", warm, err)
	}

	before := len(hosts.recorded())
	tag := ref(t, "example/action@"+tagObject)
	manifest, err := client.Lookup(t.Context(), tag)
	if err != nil || manifest.Available() || manifest.Reason() != availability.FailedReason {
		t.Errorf("cached fallback after replacement = %+v, %v", manifest, err)
	}
	requests := hosts.recorded()[before:]
	if !matchesPinnedProbeRequests(requests, []string{raw + "action.yml", raw + "action.yaml"}, []string{repo, tagCommit}, []string{repo}, true, false) {
		t.Errorf("unexpected fallback requests: %v", requests)
	}
	if _, err := os.Stat(filepath.Join(client.bucket(tag, tagObject), cacheFilename)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("tag selection cache stat = %v, want absence", err)
	}
}

func TestPreflightOnlyOnFallback(t *testing.T) {
	t.Parallel()
	for _, rawStatus := range []int{http.StatusOK, http.StatusBadGateway} {
		t.Run(http.StatusText(rawStatus), func(t *testing.T) {
			t.Parallel()
			ctx, _ := accounting.TrackRequests(t.Context())
			hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
				switch {
				case r.URL.Host == "raw.githubusercontent.com":
					return respond(r, rawStatus, rawText, actionSource), nil
				case r.URL.Path == "/rate_limit":
					return respond(r, http.StatusOK, "", fmt.Sprintf(`{"resources":{"core":{"remaining":100,"reset":%d}}}`, time.Now().Add(time.Hour).Unix())), nil
				}
				return restFallback(t, r)
			}}
			client, err := New(Options{Transport: hosts})
			if err != nil {
				t.Fatal(err)
			}
			manifest, err := client.Lookup(ctx, ref(t, "example/action@"+sha))
			if err != nil || !manifest.Available() {
				t.Fatalf("manifest=%v,%v", manifest, err)
			}
			probes := slices.Index(hosts.recorded(), "api.github.com/rate_limit")
			if rawStatus == http.StatusOK && (probes != -1 || len(hosts.recorded()) != 1) || rawStatus != http.StatusOK && (probes != 1 || hosts.count("cdn.jsdelivr.net") != 0) {
				t.Fatalf("requests=%v", hosts.recorded())
			}
		})
	}
}

func TestEnvironmentListingFailureIsSharedPerAnalysis(t *testing.T) {
	t.Parallel()
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "github.com" {
			return restFallback(t, r)
		}
		return respond(r, http.StatusServiceUnavailable, "", ""), nil
	}}
	client, err := New(Options{Transport: hosts, Resolver: func() references.Resolver {
		return resolveFunc(func(context.Context, references.Request) (references.ResolutionRecord, error) {
			return references.ResolutionRecord{Version: 1, Repository: "example/action", Commit: sha, SelectedObject: sha, SelectedRef: "refs/tags/v1", ObservedAt: "2026-11-12T00:00:00Z", FetchLog: json.RawMessage(`{}`)}, nil
		})
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range []string{"example/action@v1", "example/action@v2"} {
		if manifest, err := client.Lookup(t.Context(), ref(t, spec)); err != nil || !manifest.Available() {
			t.Fatalf("%s=%v,%v", spec, manifest, err)
		}
	}
	if hosts.count("github.com") != 2 {
		t.Fatalf("want one shared listing with one retry: %v", hosts.recorded())
	}
}

func blackholedRawHost(r *http.Request, repositoryID uint64) (*http.Response, error) {
	switch {
	case r.URL.Host == "raw.githubusercontent.com":
		<-r.Context().Done()
		return nil, r.Context().Err()
	case strings.HasSuffix(r.URL.Path, "/git/commits/"+sha):
		return respond(r, http.StatusOK, "", `{"sha":"`+sha+`"}`), nil
	case strings.HasSuffix(r.URL.Path, "/contents/action.yml"):
		return respond(r, http.StatusOK, "", actionSource), nil
	}
	return respond(r, http.StatusOK, "", fmt.Sprintf(`{"id":%d,"full_name":%q}`, repositoryID, strings.TrimPrefix(r.URL.Path, "/repos/"))), nil
}

func TestQueuedLookupsKeepTheirBudgetForAPIFallback(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		lookups := 5*concurrentTransfers/2 + 1
		repositoryIDs := make(map[string]uint64, lookups)
		for i := range lookups {
			repositoryIDs[fmt.Sprintf("example/action%d", i)] = uint64(i + 1)
		}
		hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
			return blackholedRawHost(r, repositoryIDs[strings.TrimPrefix(r.URL.Path, "/repos/")])
		}}
		client, err := New(Options{Transport: hosts})
		if err != nil {
			t.Fatal(err)
		}
		var group sync.WaitGroup
		for repository, id := range repositoryIDs {
			group.Go(func() {
				spec := repository + "@" + sha
				manifest, err := client.Lookup(t.Context(), ref(t, spec))
				identity := manifest.Identity()
				if err != nil || !manifest.Available() || identity.RepositoryID() != knownRepositoryID(t, id) ||
					identity.Repository() != repository || identity.Commit() != sha {
					t.Errorf("%s=%v,%v, want repository ID %d at %s", spec, manifest, err, id, sha)
				}
			})
		}
		group.Wait()
		if hosts.count("raw.githubusercontent.com") != lookups || hosts.count("api.github.com") != 4*lookups {
			t.Fatalf("requests=%v", hosts.recorded())
		}
	})
}

func TestExhaustedLookupBudgetIsUnavailability(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		client, err := New(Options{Transport: transport(func(r *http.Request) (*http.Response, error) {
			select {
			case <-r.Context().Done():
				return nil, r.Context().Err()
			case <-time.After(14 * time.Second):
			}
			if r.URL.Host == "raw.githubusercontent.com" {
				return respond(r, http.StatusServiceUnavailable, "", ""), nil
			}
			return blackholedRawHost(r, 42)
		})})
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		manifest, err := client.Lookup(t.Context(), ref(t, "example/action@"+sha))
		if err != nil || manifest.Reason() != availability.FailedReason || time.Since(start) != lookupBudget {
			t.Fatalf("manifest=%v,%v after %s", manifest, err, time.Since(start))
		}
		parent, cancel := context.WithCancel(t.Context())
		go func() {
			time.Sleep(time.Second)
			cancel()
		}()
		if _, err := client.Lookup(parent, ref(t, "example/action@"+sha)); !errors.Is(err, context.Canceled) {
			t.Fatalf("caller cancellation=%v", err)
		}
	})
}

func TestLookupsForDifferentRepositoriesRunConcurrently(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	inFlight := 0
	released := make(chan struct{})
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		inFlight++
		if inFlight == 2 {
			close(released)
		}
		mu.Unlock()
		select {
		case <-released:
		case <-time.After(5 * time.Second):
			t.Error("metadata lookups for different repositories ran one after another")
		}
		return respond(r, http.StatusOK, rawText, actionSource), nil
	}}
	client, err := New(Options{Transport: hosts})
	if err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for _, repository := range []string{"example/first", "example/second"} {
		group.Go(func() {
			if manifest, err := client.Lookup(t.Context(), ref(t, repository+"@"+sha)); err != nil || !manifest.Available() {
				t.Errorf("%s=%v,%v", repository, manifest, err)
			}
		})
	}
	group.Wait()
}
