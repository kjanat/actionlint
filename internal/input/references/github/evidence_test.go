package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sha256hex"
	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/model/availability"
)

type resolveFunc func(context.Context, references.Request) (references.ResolutionRecord, error)

func (f resolveFunc) Resolve(ctx context.Context, r references.Request) (references.ResolutionRecord, error) {
	return f(ctx, r)
}

func TestManifestFallbackLimitAndIdentityGuard(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"yaml", "oversized", "identity"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			repoReads := 0
			hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
				status, body := http.StatusOK, actionSource
				switch r.URL.Host + r.URL.Path {
				case "raw.githubusercontent.com/example/action/" + sha + "/action.yml":
					switch scenario {
					case "yaml":
						status = http.StatusNotFound
					case "oversized":
						body = strings.Repeat("x", maxBody+1)
					case "identity":
						status = http.StatusServiceUnavailable
					}
					return respond(r, status, rawText, body), nil
				case "raw.githubusercontent.com/example/action/" + sha + "/action.yaml":
					if scenario != "yaml" {
						t.Fatal("unexpected fallback")
					}
					return respond(r, status, rawText, body), nil
				case "cdn.jsdelivr.net/gh/example/action@" + sha + "/action.yml":
					if scenario != "identity" {
						t.Fatalf("definite raw answer reached jsDelivr: %s", r.URL)
					}
					return respond(r, http.StatusServiceUnavailable, "", ""), nil
				case "api.github.com/repos/example/action":
					repoReads++
					body = `{"id":42,"full_name":"example/action"}`
					if repoReads > 1 {
						body = `{"id":99,"full_name":"example/action"}`
					}
				case "api.github.com/repos/example/action/git/commits/" + sha:
					body = `{"sha":"` + sha + `"}`
				case "api.github.com/repos/example/action/contents/action.yml":
				default:
					t.Fatalf("unexpected request %s", r.URL)
				}
				if scenario != "identity" {
					t.Fatalf("definite raw answer reached the API: %s", r.URL)
				}
				return respond(r, status, "", body), nil
			}}
			client, err := New(Options{Mode: Online, Transport: hosts})
			if err != nil {
				t.Fatal(err)
			}
			m, err := client.Lookup(t.Context(), ref(t, "example/action@"+sha))
			if err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "yaml":
				if !m.Available() || m.Filename() != "action.yaml" || len(hosts.recorded()) != 2 {
					t.Fatalf("yaml=%v requests=%v", m, hosts.recorded())
				}
			case "oversized":
				if m.Reason() != availability.LimitReason {
					t.Fatalf("oversized=%v", m)
				}
			case "identity":
				if m.Available() || repoReads != 2 {
					t.Fatalf("identity change accepted: %v reads=%d", m, repoReads)
				}
			}
		})
	}
}

func TestOfflineRejectsCorruptionAndIgnoresPreviousLayout(t *testing.T) {
	t.Parallel()
	client, err := New(Options{Mode: Offline, CacheDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	request := ref(t, "example/action@"+sha)
	bucket := client.bucket(request, sha)
	if err := os.MkdirAll(bucket, 0o700); err != nil {
		t.Fatal(err)
	}
	previous := cacheRecordJSON(1, `"repository_id":42,`, actionSource, sha256hex.Digest([]byte(actionSource)))
	if err := os.WriteFile(filepath.Join(bucket, "42.json"), []byte(previous), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := client.Lookup(t.Context(), request)
	if err != nil || result.Reason() != availability.CacheMissReason {
		t.Fatalf("previous layout=%v,%v", result, err)
	}
	for name, record := range map[string]string{
		"previous version": previous,
		"tampered content": cacheRecordJSON(2, "", "tampered", sha256hex.Digest([]byte(actionSource))),
		"zero ID":          cacheRecordJSON(2, `"repository_id":0,`, actionSource, sha256hex.Digest([]byte(actionSource))),
		"unparseable":      `{"version":2,"content":`,
	} {
		if err := os.WriteFile(filepath.Join(bucket, cacheFilename), []byte(record), 0o600); err != nil {
			t.Fatal(err)
		}
		result, err := client.Lookup(t.Context(), request)
		if err != nil || result.Reason() != availability.FailedReason {
			t.Fatalf("%s=%v,%v", name, result, err)
		}
	}
}

func cacheRecordJSON(version int, repositoryID, content, sha256 string) string {
	encoded, err := json.Marshal(content)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf(`{"version":%d,"host":"github.com","repository":"example/action",%s"commit":%q,"directory":"","observed_at":"2026-11-12T00:00:00Z","filename":"action.yml","content":%s,"sha256":%q}`, version, repositoryID, sha, encoded, sha256)
}

func restFallback(t *testing.T, r *http.Request) (*http.Response, error) {
	t.Helper()
	switch r.URL.Host + r.URL.Path {
	case "github.com/example/action.git/info/refs":
		return respond(r, http.StatusServiceUnavailable, "", ""), nil
	case "raw.githubusercontent.com/example/action/" + sha + "/action.yml", "cdn.jsdelivr.net/gh/example/action@" + sha + "/action.yml":
		return respond(r, http.StatusServiceUnavailable, "", ""), nil
	case "api.github.com/repos/example/action":
		return respond(r, http.StatusOK, "", `{"id":42,"full_name":"example/action"}`), nil
	case "api.github.com/repos/example/action/git/commits/" + sha:
		return respond(r, http.StatusOK, "", `{"sha":"`+sha+`"}`), nil
	case "api.github.com/repos/example/action/contents/action.yml":
		if r.URL.Query().Get("ref") != sha {
			t.Fatalf("manifest not pinned: %s", r.URL)
		}
		return respond(r, http.StatusOK, "", actionSource), nil
	}
	t.Fatalf("unexpected request %s", r.URL)
	return nil, nil
}

func TestCacheRecordRepositoryIDIsOptional(t *testing.T) {
	t.Parallel()
	cache := t.TempDir()
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) { return restFallback(t, r) }}
	online, err := New(Options{CacheDir: cache, Transport: hosts})
	if err != nil {
		t.Fatal(err)
	}
	offline, err := New(Options{Mode: Offline, CacheDir: cache})
	if err != nil {
		t.Fatal(err)
	}
	request := ref(t, "example/action@"+sha)
	path := filepath.Join(online.bucket(request, sha), cacheFilename)
	if manifest, err := online.Lookup(t.Context(), request); err != nil || !manifest.Available() || manifest.Identity().RepositoryID() != knownRepositoryID(t, 42) || hosts.count("api.github.com") != 4 || hosts.count("cdn.jsdelivr.net") != 0 || len(hosts.recorded()) != 5 {
		t.Fatalf("online=%v,%v requests=%v", manifest, err, hosts.recorded())
	}
	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var record cacheRecord
	if err := json.Unmarshal(stored, &record); err != nil || record.Version != 2 || record.RepositoryID != knownRepositoryID(t, 42) {
		t.Fatalf("stored record=%+v,%v", record, err)
	}
	if warm, err := offline.Lookup(t.Context(), request); err != nil || !warm.Available() || warm.Identity().RepositoryID() != knownRepositoryID(t, 42) {
		t.Fatalf("offline record with ID=%v,%v", warm, err)
	}
	if err := os.WriteFile(path, []byte(cacheRecordJSON(2, "", actionSource, sha256hex.Digest([]byte(actionSource)))), 0o600); err != nil {
		t.Fatal(err)
	}
	warm, err := offline.Lookup(t.Context(), request)
	if err != nil || !warm.Available() || !warm.Identity().RepositoryID().IsZero() || warm.Content() != actionSource {
		t.Fatalf("offline record without ID=%v,%v", warm, err)
	}
	before := len(hosts.recorded())
	hit, err := online.Lookup(t.Context(), request)
	if err != nil || !hit.Available() || !hit.Identity().RepositoryID().IsZero() || len(hosts.recorded()) != before {
		t.Fatalf("online record without ID=%v,%v requests=%v", hit, err, hosts.recorded()[before:])
	}
	if err := os.WriteFile(path, []byte(cacheRecordJSON(2, `"repository_id":99,`, actionSource, sha256hex.Digest([]byte(actionSource)))), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, exists, err := online.cached(t.Context(), request, knownRepositoryID(t, 42), sha, []string{"action.yml"}); exists || err == nil {
		t.Fatalf("REST fallback accepted a record with a conflicting ID: exists=%t error=%v", exists, err)
	}
	if record, exists, err := online.cached(t.Context(), request, knownRepositoryID(t, 99), sha, []string{"action.yml"}); !exists || err != nil || record.RepositoryID != knownRepositoryID(t, 99) {
		t.Fatalf("REST fallback rejected a record with the same ID: exists=%t error=%v", exists, err)
	}
}

func TestResolverWithoutRepositoryIDUsesLearnedID(t *testing.T) {
	t.Parallel()
	client, err := New(Options{Mode: Online, Resolver: func() references.Resolver {
		return resolveFunc(func(ctx context.Context, r references.Request) (references.ResolutionRecord, error) {
			if r.ExpectedRepositoryID != knownRepositoryID(t, 42) || refListingGivenToResolver(ctx) != nil {
				t.Fatalf("fallback resolution without the learned ID: %+v", r)
			}
			return references.ResolutionRecord{Version: 1, Repository: "example/action", Commit: sha, SelectedObject: sha, SelectedRef: "refs/tags/v1", ObservedAt: "2026-10-31T00:00:00Z", FetchLog: json.RawMessage(`{"profile":"GithubAction"}`)}, nil
		})
	}, Transport: transport(func(r *http.Request) (*http.Response, error) { return restFallback(t, r) })})
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.Lookup(t.Context(), ref(t, "example/action@v1"))
	if err != nil || !result.Available() || result.Identity().RepositoryID() != knownRepositoryID(t, 42) {
		t.Fatalf("result=%v error=%v", result, err)
	}
}

func TestRESTCacheHitStoresNamedReferenceForOffline(t *testing.T) {
	t.Parallel()
	cache := t.TempDir()
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) { return restFallback(t, r) }}
	client, err := New(Options{CacheDir: cache, Transport: hosts, Resolver: func() references.Resolver {
		return resolveFunc(func(context.Context, references.Request) (references.ResolutionRecord, error) {
			return references.ResolutionRecord{Version: 1, Repository: "example/action", Commit: sha, SelectedObject: sha, SelectedRef: "refs/tags/v1", ObservedAt: "2026-10-31T00:00:00Z", FetchLog: json.RawMessage(`{"profile":"GithubAction"}`)}, nil
		})
	}})
	if err != nil {
		t.Fatal(err)
	}
	if manifest, err := client.Lookup(t.Context(), ref(t, "example/action@"+sha)); err != nil || !manifest.Available() {
		t.Fatalf("populate commit cache: manifest=%v error=%v", manifest, err)
	}
	before := len(hosts.recorded())
	request := ref(t, "example/action@v1")
	if manifest, err := client.Lookup(t.Context(), request); err != nil || !manifest.Available() {
		t.Fatalf("resolve name with cached commit: manifest=%v error=%v", manifest, err)
	}
	if requests := hosts.recorded()[before:]; len(requests) != 3 {
		t.Fatalf("want two listing attempts and repository lookup only, got %v", requests)
	}
	offline, err := New(Options{Mode: Offline, CacheDir: cache})
	if err != nil {
		t.Fatal(err)
	}
	if manifest, err := offline.Lookup(t.Context(), request); err != nil || !manifest.Available() || manifest.Content() != actionSource || manifest.Identity().Commit() != sha {
		t.Fatalf("offline named lookup: manifest=%v error=%v", manifest, err)
	}
}

func TestRESTFallbackValidatesRepositoryCommitAndManifest(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, spec, repository, commit string
		yaml, cached                   bool
		want                           availability.Reason
		requests                       []string
	}{
		{name: "yaml", spec: "example/action@" + sha, repository: `{"id":42,"full_name":"example/action"}`, commit: `{"sha":"` + sha + `"}`, yaml: true, requests: []string{"raw.githubusercontent.com/example/action/" + sha + "/action.yml", "api.github.com/repos/example/action", "api.github.com/repos/example/action/git/commits/" + sha, "api.github.com/repos/example/action/contents/action.yml?ref=" + sha, "api.github.com/repos/example/action/contents/action.yaml?ref=" + sha, "api.github.com/repos/example/action"}},
		{name: "zero ID", spec: "example/action@" + sha, repository: `{"id":0,"full_name":"example/action"}`, want: availability.FailedReason, requests: []string{"raw.githubusercontent.com/example/action/" + sha + "/action.yml", "api.github.com/repos/example/action"}},
		{name: "renamed", spec: "example/action@" + sha, repository: `{"id":42,"full_name":"other/action"}`, want: availability.FailedReason, requests: []string{"raw.githubusercontent.com/example/action/" + sha + "/action.yml", "api.github.com/repos/example/action"}},
		{name: "commit response", spec: "example/action@" + sha, repository: `{"id":42,"full_name":"example/action"}`, commit: `not json`, want: availability.FailedReason, requests: []string{"raw.githubusercontent.com/example/action/" + sha + "/action.yml", "api.github.com/repos/example/action", "api.github.com/repos/example/action/git/commits/" + sha}},
		{name: "cached", spec: "example/action@v1", repository: `{"id":42,"full_name":"example/action"}`, cached: true, requests: []string{gitDiscoveryRequest, gitDiscoveryRequest, "api.github.com/repos/example/action"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cache := t.TempDir()
			if tc.cached {
				seeded, err := New(Options{CacheDir: cache})
				if err != nil {
					t.Fatal(err)
				}
				bucket := seeded.bucket(ref(t, "example/action@"+sha), sha)
				if err := os.MkdirAll(bucket, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(bucket, cacheFilename), []byte(cacheRecordJSON(2, `"repository_id":42,`, actionSource, sha256hex.Digest([]byte(actionSource)))), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
				switch r.URL.Host + r.URL.Path {
				case "github.com/example/action.git/info/refs", "raw.githubusercontent.com/example/action/" + sha + "/action.yml", "cdn.jsdelivr.net/gh/example/action@" + sha + "/action.yml":
					return respond(r, http.StatusServiceUnavailable, "", ""), nil
				case "api.github.com/repos/example/action":
					return respond(r, http.StatusOK, "", tc.repository), nil
				case "api.github.com/repos/example/action/git/commits/" + sha:
					return respond(r, http.StatusOK, "", tc.commit), nil
				case "api.github.com/repos/example/action/contents/action.yml":
					if tc.yaml {
						return respond(r, http.StatusNotFound, "", ""), nil
					}
				case "api.github.com/repos/example/action/contents/action.yaml":
					return respond(r, http.StatusOK, "", actionSource), nil
				}
				t.Fatalf("unexpected request %s", r.URL)
				return nil, nil
			}}
			client, err := New(Options{CacheDir: cache, Transport: hosts, Resolver: func() references.Resolver {
				return resolveFunc(func(context.Context, references.Request) (references.ResolutionRecord, error) {
					return references.ResolutionRecord{Version: 1, Repository: "example/action", Commit: sha, SelectedObject: sha, SelectedRef: "refs/tags/v1", ObservedAt: "2026-11-12T00:00:00Z", FetchLog: json.RawMessage(`{}`)}, nil
				})
			}})
			if err != nil {
				t.Fatal(err)
			}
			manifest, err := client.Lookup(t.Context(), ref(t, tc.spec))
			if err != nil || manifest.Reason() != tc.want || !slices.Equal(hosts.recorded(), tc.requests) {
				t.Fatalf("manifest=%v,%v requests=%v", manifest, err, hosts.recorded())
			}
			if tc.want == "" && (manifest.Content() != actionSource || manifest.Identity().RepositoryID() != knownRepositoryID(t, 42)) {
				t.Fatalf("manifest=%v", manifest)
			}
		})
	}
}
