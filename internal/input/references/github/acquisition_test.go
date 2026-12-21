package github

import (
	"bytes"
	"context"
	"encoding/base64"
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

	"actionlint.kjanat.dev/v2/internal/base/sha256hex"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/gitwire"
	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/integrations/network"
	"actionlint.kjanat.dev/v2/internal/model/availability"
)

var (
	tagObject = strings.Repeat("b", 40)
	branchTip = strings.Repeat("c", 40)
)

func actionListing() string {
	return listing(branchTip,
		gitwire.Ref{Name: "refs/heads/main", Object: branchTip},
		gitwire.Ref{Name: "refs/heads/release", Object: branchTip},
		gitwire.Ref{Name: "refs/heads/tag-target", Object: sha},
		gitwire.Ref{Name: "refs/tags/v1", Object: tagObject, Peeled: sha},
		gitwire.Ref{Name: "refs/tags/v2", Object: sha},
	)
}

func gitAndRawHosts(t *testing.T, files map[string]string) *recorder {
	t.Helper()
	return &recorder{handle: func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "github.com":
			if r.URL.Path != "/example/action.git/info/refs" || r.URL.RawQuery != "service=git-upload-pack" || r.Header.Get("Git-Protocol") != "version=2" {
				t.Fatalf("unexpected listing request %s", r.URL)
			}
			return respond(r, http.StatusOK, gitwire.ContentType, actionListing()), nil
		case "raw.githubusercontent.com":
			if content, ok := files[r.URL.Path]; ok {
				return respond(r, http.StatusOK, rawText, content), nil
			}
			return respond(r, http.StatusNotFound, rawText, "404: Not Found"), nil
		}
		t.Fatalf("unexpected authority %s", r.URL)
		return nil, nil
	}}
}

func TestFullSHACacheHitMakesNoRequests(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"raw", "REST"} {
		t.Run(source, func(t *testing.T) {
			t.Parallel()
			cache := t.TempDir()
			hosts := gitAndRawHosts(t, map[string]string{"/example/action/" + sha + "/action.yml": actionSource})
			if source == "REST" {
				hosts = &recorder{handle: func(r *http.Request) (*http.Response, error) { return restFallback(t, r) }}
			}
			cold, err := New(Options{CacheDir: cache, Transport: hosts})
			if err != nil {
				t.Fatal(err)
			}
			original, err := cold.Lookup(t.Context(), ref(t, "example/action@"+sha))
			if err != nil || !original.Available() {
				t.Fatalf("cold=%v,%v", original, err)
			}
			if original.Identity().RepositoryID().IsZero() != (source == "raw") {
				t.Fatalf("%s acquisition returned repository ID %v", source, original.Identity().RepositoryID())
			}
			warm, err := New(Options{CacheDir: cache, Resolver: func() references.Resolver {
				t.Fatal("warm cache called the resolver factory")
				return nil
			}, Transport: transport(func(r *http.Request) (*http.Response, error) {
				t.Fatalf("warm cache used the network: %s", r.URL)
				return nil, nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			ctx, tracker := accounting.TrackRequests(t.Context())
			for range 2 {
				for _, spec := range []string{"example/action@" + sha, "example/action@" + strings.ToUpper(sha)} {
					manifest, err := warm.Lookup(ctx, ref(t, spec))
					if err != nil || !manifest.Available() || manifest.Content() != original.Content() || manifest.Filename() != original.Filename() || manifest.Identity() != original.Identity() || manifest.Selection().ObservedAt() != original.Selection().ObservedAt() || !manifest.Selection().Route().Object() || manifest.Selection().Object() != sha {
						t.Fatalf("%s: cached=%+v error=%v, original=%+v", spec, manifest, err, original)
					}
				}
			}
			canceled, cancel := context.WithCancel(ctx)
			cancel()
			for _, object := range []string{sha, branchTip} {
				if _, err := warm.Lookup(canceled, ref(t, "example/action@"+object)); !errors.Is(err, context.Canceled) {
					t.Errorf("canceled lookup for %s: error=%v, want context.Canceled", object, err)
				}
			}
			// Only cache lookups are recorded, with four hits and no network operation.
			requests := tracker.Statistics().Requests
			if len(requests) != 1 || requests[0].RequestKind != accounting.Cache || requests[0].Attempts != 0 || requests[0].CacheHits != 4 || requests[0].CacheMisses != 0 {
				t.Fatalf("warm-cache request accounting: %+v", requests)
			}
		})
	}
}

func TestOnlineRepairsInvalidMetadataCache(t *testing.T) {
	t.Parallel()
	for name, record := range map[string]string{
		"previous version": cacheRecordJSON(1, `"repository_id":42,`, actionSource, sha256hex.Digest([]byte(actionSource))),
		"tampered content": cacheRecordJSON(2, "", "tampered", sha256hex.Digest([]byte(actionSource))),
		"unparseable":      `{"version":2,"content":`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			hosts := gitAndRawHosts(t, map[string]string{"/example/action/" + sha + "/action.yml": actionSource})
			client, err := New(Options{CacheDir: t.TempDir(), Transport: hosts})
			if err != nil {
				t.Fatal(err)
			}
			request := ref(t, "example/action@"+sha)
			bucket := client.bucket(request, sha)
			if err := os.MkdirAll(bucket, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bucket, cacheFilename), []byte(record), 0o600); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				manifest, err := client.Lookup(t.Context(), request)
				if err != nil || !manifest.Available() || manifest.Content() != actionSource || len(hosts.recorded()) != 1 {
					t.Fatalf("manifest=%+v error=%v requests=%v, want original content and one raw request", manifest, err, hosts.recorded())
				}
			}
		})
	}
}

func TestFullSHAFetchesRawManifest(t *testing.T) {
	t.Parallel()
	for _, filename := range []string{"action.yml", "action.yaml"} {
		t.Run(filename, func(t *testing.T) {
			t.Parallel()
			cache := t.TempDir()
			hosts := gitAndRawHosts(t, map[string]string{"/example/action/" + sha + "/nested/dir/" + filename: actionSource})
			client, err := New(Options{CacheDir: cache, Transport: hosts})
			if err != nil {
				t.Fatal(err)
			}
			request := ref(t, "example/action/nested/dir@"+strings.ToUpper(sha))
			manifest, err := client.Lookup(t.Context(), request)
			want := 1
			if filename == "action.yaml" {
				want = 2
			}
			if err != nil || !manifest.Available() || manifest.Filename() != filename || !manifest.Identity().RepositoryID().IsZero() || manifest.Identity().Commit() != sha || hosts.count("raw.githubusercontent.com") != want || len(hosts.recorded()) != want {
				t.Fatalf("manifest=%v,%v requests=%v", manifest, err, hosts.recorded())
			}
			stored, err := os.ReadFile(filepath.Join(client.bucket(request, sha), cacheFilename))
			if err != nil {
				t.Fatal(err)
			}
			var record map[string]any
			if err := json.Unmarshal(stored, &record); err != nil || record["version"] != float64(2) || record["filename"] != filename {
				t.Fatalf("record=%s,%v", stored, err)
			}
			if _, present := record["repository_id"]; present {
				t.Fatalf("raw acquisition recorded a repository ID: %s", stored)
			}
		})
	}
}

func TestNamedRefListsRefsOncePerAnalysis(t *testing.T) {
	t.Parallel()
	hosts := gitAndRawHosts(t, map[string]string{
		"/example/action/" + sha + "/action.yml":           actionSource,
		"/example/action/" + sha + "/sub/action.yml":       actionSource,
		"/example/action/" + branchTip + "/sub/action.yml": actionSource,
	})
	resolver := &listingResolver{}
	client := newListingClient(t, Options{Transport: hosts}, resolver)
	for _, tc := range []struct {
		spec, route, object, commit string
	}{
		{"example/action@v1", "refs/tags/v1", tagObject, sha},
		{"example/action/sub@v1", "refs/tags/v1", tagObject, sha},
		{"example/action/sub@v2", "refs/tags/v2", sha, sha},
		{"example/action/sub@release", "refs/heads/release", branchTip, branchTip},
	} {
		manifest, err := client.Lookup(t.Context(), ref(t, tc.spec))
		if err != nil || !manifest.Available() || manifest.Selection().Route().Reference() != tc.route || manifest.Selection().Object() != tc.object || manifest.Identity().Commit() != tc.commit || !manifest.Identity().RepositoryID().IsZero() {
			t.Fatalf("%s=%v,%v requests=%v", tc.spec, manifest, err, hosts.recorded())
		}
	}
	if hosts.count("github.com") != 1 || hosts.count("raw.githubusercontent.com") != 4 || len(hosts.recorded()) != 5 {
		t.Fatalf("requests=%v", hosts.recorded())
	}
	absent, err := client.Lookup(t.Context(), ref(t, "example/action@v9"))
	if err != nil || absent.Available() || absent.Reason() != availability.FailedReason || len(hosts.recorded()) != 5 {
		t.Fatalf("absent=%v,%v requests=%v", absent, err, hosts.recorded())
	}
}

func TestNamedRefWarmCacheSkipsRawHost(t *testing.T) {
	t.Parallel()
	cache := t.TempDir()
	rest := &recorder{handle: func(r *http.Request) (*http.Response, error) { return restFallback(t, r) }}
	learned, err := New(Options{CacheDir: cache, Transport: rest})
	if err != nil {
		t.Fatal(err)
	}
	if manifest, err := learned.Lookup(t.Context(), ref(t, "example/action@"+sha)); err != nil || manifest.Identity().RepositoryID() != knownRepositoryID(t, 42) {
		t.Fatalf("REST fallback=%v,%v", manifest, err)
	}
	hosts := gitAndRawHosts(t, nil)
	client := newListingClient(t, Options{CacheDir: cache, Transport: hosts}, &listingResolver{})
	manifest, err := client.Lookup(t.Context(), ref(t, "example/action@v2"))
	if err != nil || !manifest.Available() || manifest.Content() != actionSource || manifest.Identity().RepositoryID() != knownRepositoryID(t, 42) || manifest.Selection().Route().Reference() != "refs/tags/v2" || len(hosts.recorded()) != 1 || hosts.count("github.com") != 1 {
		t.Fatalf("manifest=%v,%v requests=%v", manifest, err, hosts.recorded())
	}
}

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

func TestNewAnalysisSeesMovedBranchWithCachedManifest(t *testing.T) {
	t.Parallel()
	tip := sha
	updated := strings.Replace(actionSource, "name: test", "name: updated", 1)
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host + r.URL.Path {
		case "github.com/example/action.git/info/refs":
			return respond(r, http.StatusOK, gitwire.ContentType, listing(tip, gitwire.Ref{Name: "refs/heads/main", Object: tip})), nil
		case "raw.githubusercontent.com/example/action/" + sha + "/action.yml":
			return respond(r, http.StatusOK, rawText, actionSource), nil
		case "raw.githubusercontent.com/example/action/" + branchTip + "/action.yml":
			return respond(r, http.StatusOK, rawText, updated), nil
		}
		t.Fatalf("unexpected request %s", r.URL)
		return nil, nil
	}}
	base, err := New(Options{CacheDir: t.TempDir(), Transport: hosts})
	if err != nil {
		t.Fatal(err)
	}
	resolver := references.BindRepositoryAccess(&listingResolver{}, base)
	for analysis, expected := range []struct{ commit, content string }{{sha, actionSource}, {branchTip, updated}} {
		tip = expected.commit
		provider := base.WithResolver(resolver)
		for range 2 {
			if manifest, err := provider.Lookup(t.Context(), ref(t, "example/action@main")); err != nil || !manifest.Available() || manifest.Identity().Commit() != expected.commit || manifest.Content() != expected.content || manifest.Selection().Route().Reference() != "refs/heads/main" {
				t.Fatalf("analysis %d: %v,%v", analysis, manifest, err)
			}
		}
		if hosts.count("github.com") != analysis+1 || hosts.count("raw.githubusercontent.com") != analysis+1 || len(hosts.recorded()) != 2*(analysis+1) {
			t.Fatalf("analysis %d: requests=%v, want one listing and one file per analysis", analysis, hosts.recorded())
		}
	}
}

func TestNewRefListing(t *testing.T) {
	t.Parallel()
	packet := func(payload string) string { return fmt.Sprintf("%04x%s", len(payload)+4, payload) }
	header := packet("# service=git-upload-pack\n") + "0000"
	first := packet(branchTip + " HEAD\x00symref=HEAD:refs/heads/main object-format=sha1 agent=git/2\n")
	valid := listing(branchTip, gitwire.Ref{Name: "refs/heads/main", Object: branchTip}, gitwire.Ref{Name: "refs/tags/v1", Object: tagObject, Peeled: sha}, gitwire.Ref{Name: "refs/pull/1/head", Object: sha})
	parsed, err := refListingOfAdvertisement(t, valid)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.refs["HEAD"] != branchTip || parsed.refs["refs/tags/v1"] != tagObject || parsed.refs["refs/pull/1/head"] != sha || len(parsed.refs) != 4 {
		t.Fatalf("refs=%v", parsed.refs)
	}
	if parsed.objects[tagObject] != nil || parsed.objects[sha] != nil || parsed.objects[branchTip] != (references.RepositoryCommit{}) || len(parsed.digest) != 64 {
		t.Fatalf("objects=%v digest=%s", parsed.objects, parsed.digest)
	}
	reordered, err := refListingOfAdvertisement(t, listing(branchTip, gitwire.Ref{Name: "refs/pull/1/head", Object: sha}, gitwire.Ref{Name: "refs/tags/v1", Object: tagObject, Peeled: sha}, gitwire.Ref{Name: "refs/heads/main", Object: branchTip}))
	if err != nil || reordered.digest != parsed.digest || reordered.listingBytes != parsed.listingBytes {
		t.Fatalf("reordered digest=%s bytes=%d error=%v, want digest=%s bytes=%d", reordered.digest, reordered.listingBytes, err, parsed.digest, parsed.listingBytes)
	}
	moved, err := refListingOfAdvertisement(t, listing(sha, gitwire.Ref{Name: "refs/heads/main", Object: sha}, gitwire.Ref{Name: "refs/tags/v1", Object: tagObject, Peeled: sha}, gitwire.Ref{Name: "refs/pull/1/head", Object: sha}))
	if err != nil || moved.digest == parsed.digest {
		t.Fatalf("moved branch digest=%s error=%v, original digest=%s", moved.digest, err, parsed.digest)
	}
	empty, err := refListingOfAdvertisement(t, string(gitwire.RefAdvertisement("", "")))
	if err != nil || len(empty.refs) != 0 || len(empty.objects) != 0 {
		t.Fatalf("empty=%v,%v", empty, err)
	}
	for name, body := range map[string]string{
		"conflicting peels": header + first + packet(tagObject+" refs/tags/v1\n") + packet(sha+" refs/tags/v1^{}\n") + packet(tagObject+" refs/tags/v1-copy\n") + packet(branchTip+" refs/tags/v1-copy^{}\n") + "0000",
		"peeled tag target": header + first + packet(tagObject+" refs/tags/v1\n") + packet(sha+" refs/tags/v1^{}\n") + packet(sha+" refs/tags/v2\n") + packet(branchTip+" refs/tags/v2^{}\n") + "0000",
	} {
		if _, err := refListingOfAdvertisement(t, body); !errors.Is(err, errInvalidRefListing) {
			t.Errorf("%s: error=%v", name, err)
		}
	}
	sha256Format := header + packet(strings.Repeat("a", 64)+" HEAD\x00object-format=sha256\n") + "0000"
	if parsed, err := refListingOfAdvertisement(t, sha256Format); err != nil || parsed.refs["HEAD"] != strings.Repeat("a", 64) {
		t.Fatalf("sha256 listing=%v,%v", parsed, err)
	}
}

func TestListingSessionFinishMakesNoRequests(t *testing.T) {
	t.Parallel()
	hosts := gitAndRawHosts(t, nil)
	client, err := New(Options{Transport: hosts})
	if err != nil {
		t.Fatal(err)
	}
	listed, missing, err := client.listings.get(t.Context(), client, "example/action", requiredRefListing)
	if err != nil || missing != nil {
		t.Fatalf("listing=%v,%v", missing, err)
	}
	ctx := t.Context()
	access := &repositoryAccessOfOneLookup{github: client, listing: listed}
	if _, err := access.Open(ctx, references.Request{Version: 1, Repository: "example/action", Ref: "v1", Kind: "action"}); err != nil {
		t.Fatal(err)
	}
	session, err := access.Open(ctx, references.Request{Version: 1, Repository: "Example/Action", Ref: "v1", Kind: "action"})
	if err != nil {
		t.Fatal(err)
	}
	if identity := session.Repository(); identity.Host != "github.com" || identity.Name != "Example/Action" || !identity.ID.IsZero() || identity.ObservedAt == "" {
		t.Fatalf("identity=%+v", identity)
	}
	if id, found, err := session.Reference(t.Context(), "refs/v1"); err != nil || found || id != "" {
		t.Fatalf("absent reference=%s,%t,%v", id, found, err)
	}
	if id, found, err := session.Reference(t.Context(), "HEAD"); err != nil || !found || id != branchTip {
		t.Fatalf("HEAD=%s,%t,%v", id, found, err)
	}
	if _, _, err := session.Reference(t.Context(), "v1"); err == nil {
		t.Fatal("short reference name accepted")
	}
	if object, found, err := session.Object(t.Context(), strings.ToUpper(tagObject)); err != nil || !found || object != (references.RepositoryPeeledTag{Commit: sha}) {
		t.Fatalf("tag object=%v,%t,%v", object, found, err)
	}
	if object, found, err := session.Object(t.Context(), strings.Repeat("a", 64)); err != nil || found || object != nil {
		t.Fatalf("object from another format = %v, %t, %v", object, found, err)
	}
	if _, _, err := session.Object(t.Context(), "abc"); err == nil {
		t.Fatal("malformed object ID accepted")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := session.Reference(canceled, "HEAD"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled reference=%v", err)
	}
	if _, _, err := session.Object(canceled, sha); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled object=%v", err)
	}
	if _, err := session.Finish(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled finish=%v", err)
	}
	log, err := session.Finish(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var observations struct {
		Host         string   `json:"host"`
		Observations []string `json:"observations"`
	}
	if err := json.Unmarshal(log, &observations); err != nil || observations.Host != "github.com" || observations.Observations[0] != "listing sha256:"+listed.digest || !slices.Contains(observations.Observations, "reference HEAD") || !slices.Contains(observations.Observations, "object "+tagObject) {
		t.Fatalf("log=%s,%v", log, err)
	}
	if len(hosts.recorded()) != 1 {
		t.Fatalf("session made requests: %v", hosts.recorded())
	}
	if _, _, err := session.Reference(t.Context(), "HEAD"); err == nil {
		t.Fatal("finished session answered a reference")
	}
	if _, _, err := session.Object(t.Context(), sha); err == nil {
		t.Fatal("finished session answered an object")
	}
	if _, err := session.Finish(t.Context()); err == nil {
		t.Fatal("session finished twice")
	}
	listingRequests := 0
	other, err := New(Options{Transport: transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "github.com" || r.URL.Path != "/other/action.git/info/refs" {
			t.Fatalf("unexpected request %s", r.URL)
		}
		listingRequests++
		return respond(r, http.StatusNotFound, "", ""), nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Open(ctx, references.Request{Version: 1, Repository: "other/action"}); err == nil || listingRequests != 1 {
		t.Fatalf("listing of another repository answered an open request: %v requests=%d", err, listingRequests)
	}
}

type failure struct {
	name        string
	status      int
	contentType string
	body        string
	connection  bool
}

func environmentFailures() []failure {
	return []failure{
		{name: "connection", connection: true},
		{name: "500", status: http.StatusInternalServerError},
		{name: "503", status: http.StatusServiceUnavailable},
		{name: "401", status: http.StatusUnauthorized},
		{name: "403", status: http.StatusForbidden},
		{name: "429", status: http.StatusTooManyRequests},
		{name: "content type", status: http.StatusOK, contentType: "text/html; charset=utf-8", body: "<html>portal</html>"},
		{name: "malformed content type", status: http.StatusOK, contentType: "/", body: "portal"},
	}
}

func (f failure) respond(r *http.Request) (*http.Response, error) {
	if f.connection {
		return nil, errors.New("dial tcp: connection refused")
	}
	return respond(r, f.status, f.contentType, f.body), nil
}

func TestEnvironmentFailuresFallBackToAPI(t *testing.T) {
	t.Parallel()
	oversized := failure{name: "oversized listing", status: http.StatusOK, contentType: gitwire.ContentType, body: strings.Repeat("0", maxGitSmartHTTPResponseBytes+1)}
	unparseable := failure{name: "unparseable listing", status: http.StatusOK, contentType: gitwire.ContentType, body: "0000"}
	for _, target := range []string{"git", "raw"} {
		failures := environmentFailures()
		if target == "git" {
			failures = append(failures, oversized, unparseable)
		}
		for _, f := range failures {
			t.Run(target+"/"+f.name, func(t *testing.T) {
				t.Parallel()
				hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
					switch {
					case target == "git" && r.URL.Host == "github.com", target == "raw" && r.URL.Host == "raw.githubusercontent.com":
						return f.respond(r)
					case r.URL.Host == "github.com":
						return respond(r, http.StatusOK, gitwire.ContentType, listing(sha, gitwire.Ref{Name: "refs/tags/v1", Object: sha})), nil
					}
					return restFallback(t, r)
				}}
				resolutions := 0
				client, err := New(Options{Transport: hosts, Resolver: func() references.Resolver {
					return resolveFunc(func(ctx context.Context, r references.Request) (references.ResolutionRecord, error) {
						resolutions++
						return references.ResolutionRecord{Version: 1, Repository: "example/action", Commit: sha, SelectedObject: sha, SelectedRef: "refs/tags/v1", ObservedAt: "2026-11-12T00:00:00Z", FetchLog: json.RawMessage(`{}`)}, nil
					})
				}})
				if err != nil {
					t.Fatal(err)
				}
				spec := "example/action@" + sha
				if target == "git" {
					spec = "example/action@v1"
				}
				manifest, err := client.Lookup(t.Context(), ref(t, spec))
				if err != nil || !manifest.Available() || manifest.Content() != actionSource || manifest.Identity().RepositoryID() != knownRepositoryID(t, 42) || hosts.count("api.github.com") == 0 {
					t.Fatalf("manifest=%v,%v requests=%v", manifest, err, hosts.recorded())
				}
				if target == "git" && resolutions != 1 {
					t.Fatalf("resolutions=%d", resolutions)
				}
			})
		}
	}
}

func TestDockerfileConfirmationRequiresBothRawManifestMisses(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, spec  string
		git, raw    int
		want        availability.Reason
		requests    int
		withListing bool
	}{
		{"git 404", "example/action@v1", http.StatusNotFound, 0, availability.InaccessibleReason, 1, false},
		{"git 302", "example/action@v1", http.StatusFound, 0, availability.FailedReason, 1, false},
		{"git 410", "example/action@v1", http.StatusGone, 0, availability.FailedReason, 1, false},
		{"absent ref", "example/action@v9", http.StatusOK, 0, availability.FailedReason, 1, true},
		{"raw 404", "example/action@" + sha, http.StatusOK, http.StatusNotFound, availability.InaccessibleReason, 4, true},
		{"raw 302", "example/action@" + sha, 0, http.StatusFound, availability.FailedReason, 1, false},
		{"named raw 404", "example/action@v1", http.StatusOK, http.StatusNotFound, availability.InaccessibleReason, 4, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
				if tc.raw == http.StatusNotFound && r.URL.String() == "https://api.github.com/repos/example/action" {
					return respond(r, 404, "", ""), nil
				}
				switch r.URL.Host {
				case "github.com":
					if tc.withListing {
						return respond(r, tc.git, gitwire.ContentType, listing(sha, gitwire.Ref{Name: "refs/tags/v1", Object: sha})), nil
					}
					return respond(r, tc.git, "text/html", ""), nil
				case "raw.githubusercontent.com":
					return respond(r, tc.raw, rawText, ""), nil
				}
				t.Fatalf("definite answer reached %s", r.URL)
				return nil, nil
			}}
			client := newListingClient(t, Options{Transport: hosts}, &listingResolver{})
			manifest, err := client.Lookup(t.Context(), ref(t, tc.spec))
			if err != nil || manifest.Available() || manifest.Reason() != tc.want || len(hosts.recorded()) != tc.requests {
				t.Fatalf("manifest=%v,%v requests=%v", manifest, err, hosts.recorded())
			}
		})
	}
}

func verifyTagIsNotCommit(t *testing.T, r *http.Request) (*http.Response, error) {
	t.Helper()
	if r.URL.Path == "/repos/example/action/git/commits/"+tagObject {
		return respond(r, http.StatusNotFound, "", ""), nil
	}
	return restFallback(t, r)
}

func TestAnnotatedTagObjectSHAUsesListingAndPeeledCommit(t *testing.T) {
	t.Parallel()
	cache := t.TempDir()
	hosts := gitAndRawHosts(t, map[string]string{"/example/action/" + sha + "/action.yml": actionSource})
	serveRawOrListing := hosts.handle
	hosts.handle = func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "api.github.com" {
			return verifyTagIsNotCommit(t, r)
		}
		return serveRawOrListing(r)
	}
	resolver := &listingResolver{}
	client := newListingClient(t, Options{CacheDir: cache, Transport: hosts}, resolver)
	for _, spec := range []string{"example/action@" + tagObject, "example/action@" + strings.ToUpper(tagObject)} {
		manifest, err := client.Lookup(t.Context(), ref(t, spec))
		if err != nil || !manifest.Available() || manifest.Content() != actionSource || manifest.Identity().Commit() != sha || manifest.Selection().Object() != tagObject || !manifest.Selection().Route().Object() || manifest.Identity().RepositoryID().Conflicts(knownRepositoryID(t, 42)) {
			t.Fatalf("%s=%v,%v requests=%v", spec, manifest, err, hosts.recorded())
		}
	}
	tagManifest := "raw.githubusercontent.com/example/action/" + tagObject
	before := []string{tagManifest + "/action.yml", tagManifest + "/action.yaml"}
	repo := "api.github.com/repos/example/action"
	after := []string{"raw.githubusercontent.com/example/action/" + sha + "/action.yml"}
	verifiedAfter := append([]string{repo, gitDiscoveryRequest, repo, repo}, after...)
	requests := hosts.recorded()
	// The initial listing can cancel the commit probe before it learns an ID.
	requestsMatch := matchesPinnedProbeRequests(requests, before, nil, after, true, false) ||
		matchesPinnedProbeRequests(requests, before, []string{repo, repo + "/git/commits/" + tagObject}, verifiedAfter, true, true)
	if !requestsMatch || resolver.resolutions() != 1 {
		t.Fatalf("requests=%v resolutions=%d", requests, resolver.resolutions())
	}
	offline, err := New(Options{Mode: Offline, CacheDir: cache, Transport: hosts})
	if err != nil {
		t.Fatal(err)
	}
	for _, client := range []actions.Provider{newListingClient(t, Options{CacheDir: cache, Transport: hosts}, resolver), offline} {
		manifest, err := client.Lookup(t.Context(), ref(t, "example/action@"+tagObject))
		if err != nil || !manifest.Available() || manifest.Content() != actionSource || manifest.Identity().Commit() != sha || manifest.Selection().Object() != tagObject || !manifest.Selection().Route().Object() {
			t.Fatalf("cached tag object=%v,%v", manifest, err)
		}
	}
	if !slices.Equal(hosts.recorded(), requests) || resolver.resolutions() != 1 {
		t.Fatalf("cached tag object made requests=%v resolutions=%d", hosts.recorded(), resolver.resolutions())
	}
	commit, err := offline.Lookup(t.Context(), ref(t, "example/action@"+sha))
	if err != nil || !commit.Available() || commit.Selection().Object() != sha {
		t.Fatalf("commit record=%v,%v", commit, err)
	}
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

func TestRepositoryListingWithUnknownObjectFormatIsUnsupported(t *testing.T) {
	t.Parallel()
	for format, id := range map[string]string{"md5": strings.Repeat("a", 40)} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()
			hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "github.com" {
					t.Fatalf("unexpected request %s", r.URL)
				}
				line := id + " HEAD\x00object-format=" + format + "\n"
				body := fmt.Sprintf("001e# service=git-upload-pack\n0000%04x%s0000", 4+len(line), line)
				return respond(r, http.StatusOK, gitwire.ContentType, body), nil
			}}
			client := newListingClient(t, Options{Transport: hosts}, &listingResolver{})
			manifest, err := client.Lookup(t.Context(), ref(t, "example/action@v1"))
			if err != nil || manifest.Reason() != availability.UnsupportedObjectFormatReason || len(hosts.recorded()) != 1 {
				t.Fatalf("manifest=%v,%v requests=%v", manifest, err, hosts.recorded())
			}
		})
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

func TestRequestAccountingLabelsGitAndRaw(t *testing.T) {
	t.Parallel()
	ctx, tracker := accounting.TrackRequests(t.Context())
	hosts := gitAndRawHosts(t, map[string]string{"/example/action/" + sha + "/action.yml": actionSource})
	client := newListingClient(t, Options{Transport: hosts}, &listingResolver{})
	if manifest, err := client.Lookup(ctx, ref(t, "example/action@v1")); err != nil || !manifest.Available() {
		t.Fatalf("manifest=%v,%v", manifest, err)
	}
	if workflow, err := client.LookupWorkflow(ctx, "example/action/.github/workflows/missing.yml@v2"); err != nil || workflow.Available() {
		t.Fatalf("workflow=%+v,%v", workflow, err)
	}
	type group struct {
		host     string
		kind     accounting.RequestKind
		purpose  string
		attempts uint64
		failures uint64
	}
	var groups []group
	for _, counts := range tracker.Statistics().Requests {
		if counts.Priority != accounting.Enrichment || counts.Credentials != accounting.NoCredentials {
			t.Fatalf("group=%+v", counts)
		}
		groups = append(groups, group{counts.Host, counts.RequestKind, counts.Purpose, counts.Attempts, counts.Failures})
	}
	want := []group{
		{"github.com", accounting.Git, "resolver", 1, 0},
		{"raw.githubusercontent.com", accounting.HTTP, "action-metadata", 1, 0},
		{"raw.githubusercontent.com", accounting.HTTP, "workflow-metadata", 1, 1},
	}
	if !slices.Equal(groups, want) {
		t.Fatalf("groups=%+v, want %+v", groups, want)
	}
}

func TestCredentialsForGitRawAndJSDelivr(t *testing.T) {
	t.Parallel()
	const token = "secret-token"
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))
	cache := t.TempDir()
	anonymousRetries := 0
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.String(), token) {
			t.Fatalf("token in URL %s", r.URL)
		}
		if strings.HasPrefix(r.URL.Path, "/mirrored/") {
			return respond(r, http.StatusServiceUnavailable, "", ""), nil
		}
		switch r.URL.Host {
		case "cdn.jsdelivr.net":
			if r.Header.Get("Authorization") != "" || r.URL.User != nil {
				t.Fatalf("credentials sent to jsDelivr: %q %s", r.Header.Get("Authorization"), r.URL)
			}
			return respond(r, http.StatusOK, jsDelivrYAML, actionSource), nil
		case "github.com":
			if r.Header.Get("Authorization") != basic {
				t.Fatalf("git authorization=%q", r.Header.Get("Authorization"))
			}
			if strings.HasPrefix(r.URL.Path, "/private/") {
				return respond(r, http.StatusUnauthorized, "text/plain", token), nil
			}
			return respond(r, http.StatusOK, gitwire.ContentType, actionListing()), nil
		case "raw.githubusercontent.com":
			switch r.Header.Get("Authorization") {
			case "Bearer " + token:
				return respond(r, http.StatusNotFound, rawText, token), nil
			case "":
				anonymousRetries++
				return respond(r, http.StatusOK, rawText, actionSource), nil
			}
			t.Fatalf("raw authorization=%q", r.Header.Get("Authorization"))
		case "api.github.com":
			if r.Header.Get("Authorization") != "Bearer "+token {
				t.Fatalf("API authorization=%q", r.Header.Get("Authorization"))
			}
			return respond(r, http.StatusUnauthorized, "", token), nil
		}
		t.Fatalf("unexpected authority %s", r.URL)
		return nil, nil
	}}
	client := newListingClient(t, Options{Token: token, CacheDir: cache, Transport: hosts, Mirrors: references.AllowUnknownMirrors}, &listingResolver{})
	manifest, err := client.Lookup(t.Context(), ref(t, "example/action@v1"))
	if err != nil || !manifest.Available() || anonymousRetries != 1 {
		t.Fatalf("manifest=%v,%v retries=%d requests=%v", manifest, err, anonymousRetries, hosts.recorded())
	}
	denied, err := client.Lookup(t.Context(), ref(t, "private/action@v1"))
	if err != nil || denied.Reason() != availability.DeniedReason || strings.Contains(string(denied.Reason()), token) {
		t.Fatalf("denied=%v,%v", denied, err)
	}
	stored, err := os.ReadFile(filepath.Join(client.bucket(ref(t, "example/action@v1"), sha), cacheFilename))
	if err != nil || bytes.Contains(stored, []byte(token)) {
		t.Fatalf("cache=%s,%v", stored, err)
	}
	if _, _, err := client.fetchRefListing(t.Context(), "private/action"); !errors.Is(err, errEnvironment) || strings.Contains(err.Error(), token) {
		t.Fatalf("listing error=%v", err)
	}
	mirrored, err := client.Lookup(t.Context(), ref(t, "mirrored/action@"+sha))
	if err != nil || !mirrored.Available() || hosts.count("cdn.jsdelivr.net") != 1 {
		t.Fatalf("mirrored=%v,%v requests=%v", mirrored, err, hosts.recorded())
	}
}

func TestRefListingWaitExcludesQueuedTransferFromLookupBudget(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
			time.Sleep(time.Second)
			return respond(r, http.StatusOK, gitwire.ContentType, actionListing()), nil
		}}
		client, err := New(Options{Transport: hosts})
		if err != nil {
			t.Fatal(err)
		}
		if err := client.requests.Acquire(t.Context(), concurrentTransfers); err != nil {
			t.Fatal(err)
		}
		initiated := make(chan *refListing, 1)
		go func() {
			listed, _, _ := client.listings.get(t.Context(), client, "example/action", requiredRefListing)
			initiated <- listed
		}()
		synctest.Wait()
		const budget = 2 * time.Second
		budgeted, stop := network.StartLookupBudget(t.Context(), budget)
		defer stop()
		joined := make(chan *refListing, 1)
		go func() {
			listed, missing, err := client.listings.get(budgeted, client, "example/action", requiredRefListing)
			if err != nil || missing != nil {
				t.Errorf("joining listing = %v, %v, %v", listed, missing, err)
			}
			joined <- listed
		}()
		synctest.Wait()
		time.Sleep(time.Minute)
		if budgeted.Err() != nil || hosts.count("github.com") != 0 {
			t.Errorf("queued listing consumed budget or started a request: %v, %v", context.Cause(budgeted), hosts.recorded())
		}
		start := time.Now()
		client.requests.Release(concurrentTransfers)
		if listed, shared := <-joined, <-initiated; listed == nil || listed != shared || hosts.count("github.com") != 1 {
			t.Errorf("joining listing = %v, initial listing = %v, requests = %v", listed, shared, hosts.recorded())
		}
		<-budgeted.Done()
		if elapsed := time.Since(start); elapsed != budget || !errors.Is(context.Cause(budgeted), network.ErrLookupBudgetExhausted) {
			t.Errorf("budget expired %v after transfer started with %v, want %v", elapsed, context.Cause(budgeted), budget)
		}
	})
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

func TestNamedLookupRetriesAfterSpeculativeListingOutage(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusNotFound, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				const repo = "api.github.com/repos/example/action"
				const git = "github.com/example/action.git/info/refs?service=git-upload-pack"
				const rateLimit = "api.github.com/rate_limit"
				raw := "raw.githubusercontent.com/example/action/"
				commit := repo + "/git/commits/" + branchTip
				treeSHA := strings.Repeat("d", 40)
				tree := repo + "/git/trees/" + treeSHA
				reset := time.Now().Add(time.Hour).Unix()
				listings, identities := 0, 0
				hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
					switch r.URL.Host + r.URL.RequestURI() {
					case raw + branchTip + "/action.yml", raw + branchTip + "/action.yaml":
						return respond(r, http.StatusNotFound, rawText, ""), nil
					case raw + sha + "/action.yml":
						return respond(r, http.StatusOK, rawText, actionSource), nil
					case git:
						listings++
						if listings == 1 {
							return respond(r, status, "", ""), nil
						}
						return respond(r, http.StatusOK, gitwire.ContentType, actionListing()), nil
					case rateLimit:
						return respond(r, http.StatusOK, "", fmt.Sprintf(`{"resources":{"core":{"remaining":66,"reset":%d}}}`, reset)), nil
					case repo:
						identities++
						response := respond(r, http.StatusOK, "", `{"id":42,"full_name":"example/action"}`)
						if identities == 2 {
							response.Header.Set("X-RateLimit-Remaining", "0")
							response.Header.Set("X-RateLimit-Reset", strconv.FormatInt(reset, 10))
						}
						return response, nil
					case commit:
						// Let the speculative listing return its failure before REST verifies the commit.
						time.Sleep(time.Second)
						return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, branchTip, treeSHA)), nil
					case tree:
						return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"Dockerfile","type":"blob","mode":"100644"}]}`, treeSHA)), nil
					default:
						t.Errorf("unexpected request %s", r.URL)
						return nil, errors.New("unexpected request")
					}
				}}
				client := newListingClient(t, Options{Transport: hosts}, &listingResolver{})
				ctx, tracker := accounting.TrackRequests(t.Context())
				pinned, err := client.Lookup(ctx, ref(t, "example/action@"+branchTip))
				before := []string{raw + branchTip + "/action.yml", raw + branchTip + "/action.yaml"}
				requests := hosts.recorded()
				if err != nil || !pinned.IsDockerfileOnly() || pinned.Identity().Commit() != branchTip ||
					pinned.Identity().RepositoryID() != knownRepositoryID(t, 42) ||
					!matchesPinnedProbeRequests(requests, before, []string{rateLimit, repo, commit}, []string{tree, repo}, true, false) {
					t.Fatalf("pinned lookup = %+v, %v, requests = %v", pinned, err, requests)
				}
				if quotas := tracker.Statistics().Quotas; len(quotas) != 1 || quotas[0].Remaining == nil || *quotas[0].Remaining != 0 {
					t.Fatalf("expected exhausted REST quota before named lookup: %+v", quotas)
				}
				named, err := client.Lookup(ctx, ref(t, "example/action@v1"))
				if err != nil || !named.Available() || named.Content() != actionSource || named.Identity().Commit() != sha ||
					named.Selection().Object() != tagObject || named.Selection().Route().Reference() != "refs/tags/v1" {
					t.Errorf("named lookup = %+v, %v", named, err)
				}
				if got, want := hosts.recorded()[len(requests):], []string{git, raw + sha + "/action.yml"}; !slices.Equal(got, want) {
					t.Errorf("named requests = %v, want %v", got, want)
				}
			})
		})
	}
}

func TestNamedLookupRetriesJoinedOptionalListingFailure(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		status    int
		recovered bool
	}{
		{name: "404 recovers", status: http.StatusNotFound, recovered: true},
		{name: "503 recovers", status: http.StatusServiceUnavailable, recovered: true},
		{name: "404 on the required retry", status: http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				optional, optionalTracker := accounting.TrackRequests(t.Context())
				required, requiredTracker := accounting.TrackRequests(t.Context())
				started, release := make(chan struct{}), make(chan struct{})
				listings := 0
				hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
					if r.URL.Host == "github.com" {
						listings++
						tracker := accounting.RequestTrackerFromContext(r.Context())
						if listings == 1 {
							if tracker != optionalTracker {
								t.Error("initial listing lost its accounting")
							}
							close(started)
							<-release
							return respond(r, tc.status, "", ""), nil
						}
						if tracker != requiredTracker {
							t.Error("retry did not use the required lookup's accounting")
						}
						if !tc.recovered {
							return respond(r, http.StatusNotFound, "", ""), nil
						}
						return respond(r, http.StatusOK, gitwire.ContentType, actionListing()), nil
					}
					if r.URL.Host != "raw.githubusercontent.com" || r.URL.Path != "/example/action/"+sha+"/action.yml" {
						t.Errorf("unexpected request %s", r.URL)
					}
					return respond(r, http.StatusOK, rawText, actionSource), nil
				}}
				client := newListingClient(t, Options{Transport: hosts}, &listingResolver{})
				optionalDone := make(chan struct{}, 2)
				probe := func() {
					listing, missing, err := client.listings.get(optional, client, "example/action", optionalRefListing)
					if listing != nil || tc.status == http.StatusNotFound && (err != nil || missing == nil || missing.Reason() != availability.InaccessibleReason) ||
						tc.status == http.StatusServiceUnavailable && !errors.Is(err, errEnvironment) {
						t.Errorf("optional listing = %v, %v, %v", listing, missing, err)
					}
					optionalDone <- struct{}{}
				}
				go probe()
				<-started
				go probe()
				namedDone := make(chan struct{})
				namedRef := ref(t, "example/action@v1")
				go func() {
					defer close(namedDone)
					manifest, err := client.Lookup(required, namedRef)
					if !tc.recovered {
						if err != nil || manifest.Reason() != availability.InaccessibleReason {
							t.Errorf("named lookup after failed retry = %+v, %v", manifest, err)
						}
					} else if err != nil || !manifest.Available() || manifest.Content() != actionSource || manifest.Identity().Commit() != sha {
						t.Errorf("named lookup = %+v, %v", manifest, err)
					}
				}()
				synctest.Wait()
				if got := hosts.count("github.com"); got != 1 {
					t.Errorf("before releasing the first transfer: %d listings, want 1", got)
				}
				close(release)
				<-optionalDone
				<-optionalDone
				<-namedDone
				if got := hosts.count("github.com"); got != 2 {
					t.Errorf("after the required retry: %d listings, want 2", got)
				}
			})
		})
	}
}

func TestRequiredListingRetryBypassesCompetingOptionalFlight(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusNotFound, http.StatusOK} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			testRequiredListingRetry(t, status)
		})
	}
}

func testRequiredListingRetry(t *testing.T, competingStatus int) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		const repo = "example/action"
		optional, optionalTracker := accounting.TrackRequests(t.Context())
		required, requiredTracker := accounting.TrackRequests(t.Context())
		firstStarted, releaseFirst := make(chan struct{}), make(chan struct{})
		secondStarted, releaseSecond := make(chan struct{}), make(chan struct{})
		requiredStarted, releaseRequired := make(chan struct{}), make(chan struct{})
		optionalRequests := 0
		hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
			switch accounting.RequestTrackerFromContext(r.Context()) {
			case optionalTracker:
				optionalRequests++
				if optionalRequests == 1 {
					close(firstStarted)
					<-releaseFirst
					return respond(r, http.StatusNotFound, "", ""), nil
				}
				close(secondStarted)
				<-releaseSecond
				if competingStatus == http.StatusNotFound {
					return respond(r, http.StatusNotFound, "", ""), nil
				}
				return respond(r, http.StatusOK, gitwire.ContentType, listing(branchTip, gitwire.Ref{Name: "refs/tags/v1", Object: branchTip})), nil
			case requiredTracker:
				close(requiredStarted)
				<-releaseRequired
				return respond(r, http.StatusOK, gitwire.ContentType, actionListing()), nil
			default:
				return nil, errors.New("unexpected request tracker")
			}
		}}
		client := newListingClient(t, Options{Transport: hosts}, &listingResolver{})
		l := client.listings
		firstDone := make(chan struct{})
		go func() {
			defer close(firstDone)
			got, missing, err := l.get(optional, client, repo, optionalRefListing)
			if got != nil || missing == nil || missing.Reason() != availability.InaccessibleReason || err != nil {
				t.Errorf("first optional response = %v, %v, %v", got, missing, err)
			}
		}()
		<-firstStarted
		joined := make(chan *refListingEntry, 1)
		go func() {
			entry, err := l.wait(required, client, repo, requiredRefListing, true, "")
			if err != nil {
				t.Errorf("joining first optional transfer: %v", err)
			}
			joined <- entry
		}()
		synctest.Wait()
		close(releaseFirst)
		<-firstDone
		failed := <-joined
		if failed == nil || failed.purpose != optionalRefListing || failed.listing != nil {
			t.Fatalf("required caller received %v, want the first optional failure", failed)
		}

		secondDone := make(chan struct{})
		go func() {
			defer close(secondDone)
			got, missing, err := l.get(optional, client, repo, optionalRefListing)
			if competingStatus == http.StatusNotFound {
				if got != nil || missing == nil || missing.Reason() != availability.InaccessibleReason || err != nil {
					t.Errorf("competing optional response = %v, %v, %v", got, missing, err)
				}
			} else if got == nil || got.refs["refs/tags/v1"] != branchTip || missing != nil || err != nil {
				t.Errorf("competing optional response = %v, %v, %v", got, missing, err)
			}
		}()
		<-secondStarted
		requiredDone := make(chan struct{}, 2)
		for range 2 {
			go func() {
				defer func() { requiredDone <- struct{}{} }()
				entry, err := l.requiredResult(required, client, repo, requiredRefListing, failed, "")
				if err != nil {
					t.Errorf("required retry: %v", err)
				} else if entry.listing == nil || entry.listing.refs["refs/tags/v1"] != tagObject || entry.missing != nil || entry.err != nil {
					t.Errorf("required retry = %v, %v, %v", entry.listing, entry.missing, entry.err)
				}
			}()
		}
		synctest.Wait()
		select {
		case <-requiredStarted:
		default:
			close(releaseSecond)
			t.Fatal("recovery joined the competing optional flight")
		}
		close(releaseRequired)
		<-requiredDone
		<-requiredDone
		close(releaseSecond)
		<-secondDone
		got, missing, err := l.get(required, client, repo, requiredRefListing)
		if got == nil || got.refs["refs/tags/v1"] != tagObject || missing != nil || err != nil || len(hosts.recorded()) != 3 {
			t.Errorf("cached required result = %v, %v, %v, requests = %v", got, missing, err, hosts.recorded())
		}
	})
}

func TestRefListingCacheBoundsCompletedListings(t *testing.T) {
	t.Parallel()
	body := actionListing()
	listing, err := refListingOfAdvertisement(t, body)
	if err != nil {
		t.Fatal(err)
	}
	twoDecodedListings := 2 * (&refListingEntry{listing: listing}).decodedSize()
	if twoDecodedListings < 3*len(body) {
		t.Fatal("fixture must fit three advertisements by wire size and only two decoded listings")
	}
	for _, tc := range []struct {
		name     string
		prefill  int
		bytes    int
		negative bool
	}{
		{name: "entry limit includes required misses", prefill: maxCachedRefListings - 2, bytes: maxCachedDecodedListingBytes, negative: true},
		{name: "decoded byte limit", bytes: twoDecodedListings},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				started, release := make(chan struct{}), make(chan struct{})
				startActive := sync.OnceFunc(func() { close(started) })
				releaseActive := sync.OnceFunc(func() { close(release) })
				defer releaseActive()
				hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
					switch r.URL.Path {
					case "/example/active.git/info/refs":
						startActive()
						<-release
					case "/example/second.git/info/refs":
						if tc.negative {
							return respond(r, http.StatusNotFound, "", ""), nil
						}
					}
					return respond(r, http.StatusOK, gitwire.ContentType, body), nil
				}}
				client, err := New(Options{Transport: hosts})
				if err != nil {
					t.Fatal(err)
				}
				client.listings.maxCompletedBytes = tc.bytes
				lookup := func(name string, purpose refListingPurpose) *refListing {
					listing, missing, err := client.listings.get(t.Context(), client, "example/"+name, purpose)
					if name == "second" && tc.negative {
						if err != nil || listing != nil || missing == nil || missing.Reason() != availability.InaccessibleReason {
							t.Errorf("%s = %v, %v, %v, want required miss", name, listing, missing, err)
						}
					} else if err != nil || missing != nil || listing == nil || listing.refs["refs/tags/v1"] != tagObject {
						t.Errorf("%s = %v, %v, %v, want advertised tag", name, listing, missing, err)
					}
					return listing
				}
				active := make(chan *refListing, 2)
				go func() { active <- lookup("active", optionalRefListing) }()
				<-started
				lookup("old", optionalRefListing)
				for i := range tc.prefill {
					lookup(fmt.Sprintf("fill-%d", i), optionalRefListing)
				}
				lookup("second", requiredRefListing)
				recent := lookup("recent", requiredRefListing)
				lookup("second", requiredRefListing)
				if hit := lookup("recent", optionalRefListing); hit == nil || hit != recent {
					t.Errorf("recent listing was not reused by the optional probe")
				}
				wantRequests := tc.prefill + 4
				if got := hosts.count("github.com"); got != wantRequests {
					t.Errorf("requests after cached lookups = %d, want %d", got, wantRequests)
				}
				lookup("old", requiredRefListing)
				wantRequests++
				if got := hosts.count("github.com"); got != wantRequests {
					t.Errorf("requests after revisiting the oldest listing = %d, want %d", got, wantRequests)
				}
				go func() { active <- lookup("active", requiredRefListing) }()
				synctest.Wait()
				releaseActive()
				first, second := <-active, <-active
				if first == nil || second != first || lookup("active", requiredRefListing) != first {
					t.Error("active transfer was not shared and retained")
				}
				if got := hosts.count("github.com"); got != wantRequests {
					t.Errorf("requests after active waiters joined = %d, want %d", got, wantRequests)
				}
			})
		})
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
