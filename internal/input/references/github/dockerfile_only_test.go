package github

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"actionlint.kjanat.dev/v2/internal/base/sha256hex"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/gitwire"
	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/integrations/network"
	"actionlint.kjanat.dev/v2/internal/model/availability"
	"actionlint.kjanat.dev/v2/internal/model/repository"
)

func TestDockerfileOnlyRequiresCompleteTreeAtResolvedCommit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, filename, mode, kind, manifest string
		truncated, found                     bool
	}{
		{"regular", "Dockerfile", "100644", "blob", "", false, true},
		{"executable", "dockerfile", "100755", "blob", "", false, true},
		{"symlink", "Dockerfile", "120000", "blob", "", false, false},
		{"directory", "Dockerfile", "040000", "tree", "", false, false},
		{"incomplete tree", "Dockerfile", "100644", "blob", "", true, false},
		{"mixed case", "DockerFile", "100644", "blob", "", false, false},
		{"missing dockerfile", "other", "100644", "blob", "", false, false},
		{"yml present", "Dockerfile", "100644", "blob", "action.yml", false, false},
		{"yaml present", "Dockerfile", "100644", "blob", "action.yaml", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reference := ref(t, "example/action/parent/sub@"+sha)
			treeSHA := strings.Repeat("d", 40)
			parentTreeSHA := strings.Repeat("f", 40)
			subTreeSHA := strings.Repeat("e", 40)
			client, err := New(Options{Mode: Online, Mirrors: references.NoMirrors, CacheDir: t.TempDir(), Transport: transport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "raw.githubusercontent.com" {
					return respond(r, 503, "", ""), nil
				}
				if r.URL.Host != "api.github.com" {
					t.Fatalf("unexpected host %s", r.URL)
				}
				switch r.URL.Path {
				case "/repos/example/action":
					return respond(r, 200, "", `{"id":42,"full_name":"example/action"}`), nil
				case "/repos/example/action/git/commits/" + sha:
					return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, sha, treeSHA)), nil
				case "/repos/example/action/contents/parent/sub/action.yml", "/repos/example/action/contents/parent/sub/action.yaml":
					if r.URL.Query().Get("ref") != sha {
						t.Fatal(r.URL)
					}
					return respond(r, 404, "", ""), nil
				case "/repos/example/action/git/trees/" + treeSHA:
					if r.URL.RawQuery != "" {
						t.Fatal(r.URL)
					}
					return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"parent","type":"tree","mode":"040000","sha":%q},{"path":"action.yml","mode":"100644","type":"blob"}]}`, treeSHA, parentTreeSHA)), nil
				case "/repos/example/action/git/trees/" + parentTreeSHA:
					if r.URL.RawQuery != "" {
						t.Fatal(r.URL)
					}
					return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"sub","type":"tree","mode":"040000","sha":%q},{"path":"unrelated","type":"tree","mode":"040000","sha":%q}]}`, parentTreeSHA, subTreeSHA, branchTip)), nil
				case "/repos/example/action/git/trees/" + subTreeSHA:
					if r.URL.RawQuery != "" {
						t.Fatal(r.URL)
					}
					extra := ""
					if tc.manifest != "" {
						extra = fmt.Sprintf(`,{"path":"%s","mode":"100644","type":"blob"}`, tc.manifest)
					}
					return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"truncated":%t,"tree":[{"path":"%s","mode":%q,"type":%q}%s]}`, subTreeSHA, tc.truncated, tc.filename, tc.mode, tc.kind, extra)), nil
				}
				t.Fatalf("unexpected request %s", r.URL)
				return nil, nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			result, err := client.Lookup(t.Context(), reference)
			if err != nil || result.IsDockerfileOnly() != tc.found || result.Available() {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			offline, err := New(Options{Mode: Offline, CacheDir: client.cacheDir, Transport: transport(func(r *http.Request) (*http.Response, error) { t.Fatalf("offline request %s", r.URL); return nil, nil })})
			if err != nil {
				t.Fatal(err)
			}
			cached, err := offline.Lookup(t.Context(), reference)
			if err != nil || cached.IsDockerfileOnly() != tc.found || cached.Available() {
				t.Fatalf("offline result=%+v err=%v", cached, err)
			}
		})
	}
}

func TestRawManifestMissesConfirmDockerfileAtSelectedCommit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, revision                                    string
		wrongCommit, changedRepository, missingDockerfile bool
		legacyCache                                       bool
	}{
		{name: "pinned with unavailable listing", revision: sha},
		{name: "pinned without manifest or Dockerfile", revision: sha, missingDockerfile: true},
		{name: "pinned annotated tag", revision: tagObject},
		{name: "named annotated tag", revision: "v1"},
		{name: "unverified commit", revision: sha, wrongCommit: true},
		{name: "repository changed", revision: sha, changedRepository: true},
		{name: "warm legacy commit cache", revision: sha, legacyCache: true},
		{name: "warm legacy tag object cache", revision: tagObject, legacyCache: true},
		{name: "warm legacy named cache", revision: "v1", legacyCache: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reference := ref(t, "example/action/sub@"+tc.revision)
			treeSHA := strings.Repeat("d", 40)
			subTreeSHA := strings.Repeat("e", 40)
			const repoURL = "api.github.com/repos/example/action"
			const gitRefs = "github.com/example/action.git/info/refs?service=git-upload-pack"
			rawDir := "raw.githubusercontent.com/example/action/" + sha + "/sub/"
			tagRawDir := "raw.githubusercontent.com/example/action/" + tagObject + "/sub/"
			commitURL := repoURL + "/git/commits/" + sha
			treeURL := repoURL + "/git/trees/" + treeSHA
			subTreeURL := repoURL + "/git/trees/" + subTreeSHA
			repoReads := 0
			hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
				switch r.URL.Host + r.URL.RequestURI() {
				case gitRefs:
					if tc.revision == sha {
						return respond(r, 404, "", ""), nil
					}
					return respond(r, 200, gitwire.ContentType, actionListing()), nil
				case rawDir + "action.yml", rawDir + "action.yaml", tagRawDir + "action.yml", tagRawDir + "action.yaml", repoURL + "/git/commits/" + tagObject:
					return respond(r, 404, rawText, ""), nil
				case repoURL:
					repoReads++
					id := 42
					if tc.changedRepository && repoReads == 2 {
						id++
					}
					return respond(r, 200, "", fmt.Sprintf(`{"id":%d,"full_name":"example/action"}`, id)), nil
				case commitURL:
					commit := sha
					if tc.wrongCommit {
						commit = branchTip
					}
					return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, commit, treeSHA)), nil
				case treeURL:
					return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"sub","type":"tree","mode":"040000","sha":%q}]}`, treeSHA, subTreeSHA)), nil
				case subTreeURL:
					if tc.missingDockerfile {
						return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[]}`, subTreeSHA)), nil
					}
					return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"Dockerfile","type":"blob","mode":"100644"}]}`, subTreeSHA)), nil
				}
				t.Fatalf("unexpected request %s", r.URL)
				return nil, nil
			}}
			options := Options{Mode: Online, Transport: hosts, CacheDir: t.TempDir()}
			resolver := &listingResolver{}
			client := newListingClient(t, options, resolver)
			commitRaw := []string{rawDir + "action.yml", rawDir + "action.yaml"}
			exactProbe := []string{repoURL, commitURL}
			var directoryRequests []string
			if !tc.wrongCommit {
				directoryRequests = append(directoryRequests, treeURL, subTreeURL)
				if !tc.missingDockerfile {
					directoryRequests = append(directoryRequests, repoURL)
				}
			}
			wantObject := sha
			if tc.revision != sha {
				wantObject = tagObject
			}
			ctx := t.Context()
			if tc.legacyCache {
				seedLegacyDockerfileCache(t, client, reference, wantObject)
				ctx, _ = network.WithSession(ctx, network.Options{WarmCache: true})
			}
			result, err := client.Lookup(ctx, reference)
			requests := hosts.recorded()
			var requestsMatch bool
			switch tc.revision {
			case "v1":
				want := append([]string{gitRefs}, commitRaw...)
				want = append(want, exactProbe...)
				requestsMatch = slices.Equal(requests, append(want, directoryRequests...))
			case tagObject:
				before := []string{tagRawDir + "action.yml", tagRawDir + "action.yaml"}
				after := slices.Concat(commitRaw, exactProbe, directoryRequests)
				// Bind the fresh lookup to the known ID when the commit probe has learned it.
				verifiedAfter := slices.Concat([]string{repoURL, gitRefs, repoURL, repoURL}, after)
				requestsMatch = matchesPinnedProbeRequests(requests, before, nil, after, true, false) ||
					matchesPinnedProbeRequests(requests, before, []string{repoURL, repoURL + "/git/commits/" + tagObject}, verifiedAfter, true, true)
			default:
				requestsMatch = matchesPinnedProbeRequests(requests, commitRaw, exactProbe, directoryRequests, false, false)
			}
			confirmed := !tc.wrongCommit && !tc.changedRepository && !tc.missingDockerfile
			if err != nil || result.IsDockerfileOnly() != confirmed || result.Available() || !requestsMatch {
				t.Fatalf("result=%+v err=%v requests=%v", result, err, requests)
			}
			if tc.missingDockerfile && result.Reason() != availability.InaccessibleReason {
				t.Fatalf("missing action reason = %s", result.Reason())
			}
			if tc.revision == sha && resolver.resolutions() != 0 {
				t.Fatal("exact commit lookup called the resolver")
			}
			if confirmed && (result.Identity().Commit() != sha || result.Selection().Object() != wantObject || result.Identity().RepositoryID() != knownRepositoryID(t, 42)) {
				t.Fatalf("incorrect selection: %+v", result.Selection())
			}
			if confirmed {
				assertDockerfileEvidenceCache(t, client, reference, wantObject, tc.legacyCache)
			}
			options.Mode = Offline
			offline, err := New(options)
			if err != nil {
				t.Fatal(err)
			}
			cached, err := offline.Lookup(t.Context(), reference)
			if err != nil || cached.IsDockerfileOnly() != confirmed || !slices.Equal(hosts.recorded(), requests) {
				t.Fatalf("offline result=%+v err=%v requests=%v", cached, err, hosts.recorded())
			}
			if confirmed {
				if cached.Selection() != result.Selection() {
					t.Fatalf("cached selection = %+v, want %+v", cached.Selection(), result.Selection())
				}
				pinned, err := offline.Lookup(t.Context(), ref(t, "example/action/sub@"+sha))
				if err != nil || !pinned.IsDockerfileOnly() || pinned.Identity() != result.Identity() || pinned.Selection().Object() != sha || !pinned.Selection().Route().Object() || !slices.Equal(hosts.recorded(), requests) {
					t.Fatalf("offline commit lookup = %+v, %v; requests=%v", pinned, err, hosts.recorded())
				}
			}
		})
	}
}

func seedLegacyDockerfileCache(t *testing.T, client *GitHub, ref actions.Reference, object string) {
	t.Helper()
	// Earlier builds wrote an empty Dockerfile record in the shared v2 YAML slot.
	record := cacheRecord{
		Version: cacheVersion, Host: ref.Host(), Repository: ref.Repository(), RepositoryID: knownRepositoryID(t, 42),
		Commit: sha, Directory: ref.Directory(), ObservedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Filename: "Dockerfile", SHA256: sha256hex.Digest(nil),
	}
	write := func(key string) {
		t.Helper()
		bucket := client.bucket(ref, key)
		if err := os.MkdirAll(bucket, 0o700); err != nil {
			t.Fatal(err)
		}
		writeCacheFixture(t, filepath.Join(bucket, cacheFilename), record)
	}
	write(sha)
	if ref.Ref() == tagObject {
		record.TagObject = tagObject
		write(tagObject)
	}
	if ref.Ref() == "v1" {
		path := client.namedCachePath(ref)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		writeCacheFixture(t, path, cachedRef{Name: ref.Ref(), Commit: sha, Object: object, Ref: "refs/tags/v1", RepositoryID: record.RepositoryID})
	}
}

func writeCacheFixture(t *testing.T, path string, record any) {
	t.Helper()
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertDockerfileEvidenceCache(t *testing.T, client *GitHub, request actions.Reference, object string, legacyCache bool) {
	t.Helper()
	ctx := t.Context()
	objects := []string{sha}
	if fullObjectID(request.Ref()) && object != sha {
		objects = append(objects, object)
	}
	for _, key := range objects {
		legacy, found, err := client.readCacheRecord(ctx, request, knownRepositoryID(t, 42), key, []string{"action.yml", "action.yaml"}, cacheFilename)
		if err != nil || found != legacyCache || (found && !isDockerfileName(legacy.Filename)) {
			t.Fatalf("shared YAML slot for %s: %+v, found=%t error=%v, want legacy=%t", key, legacy, found, err, legacyCache)
		}
		record, found, err := client.readCacheRecord(ctx, request, knownRepositoryID(t, 42), key, []string{"Dockerfile"}, dockerfileEvidenceFilename)
		if err != nil || !found || record.Commit != sha || !record.selectedBy(key) {
			t.Fatalf("cached proof for %s: %+v, %t, %v", key, record, found, err)
		}
	}
	if !fullObjectID(request.Ref()) {
		data, err := os.ReadFile(client.namedCachePath(request))
		if err != nil {
			t.Fatal(err)
		}
		var selection cachedRef
		if err := json.Unmarshal(data, &selection); err != nil || selection.Commit != sha || selection.Object != object || selection.Ref != "refs/tags/v1" || selection.Name != "v1" {
			t.Fatalf("shared name record must point to the pinned commit: %s (%v)", data, err)
		}
	}
}

func TestRawManifestMissesRespectReservedQuota(t *testing.T) {
	t.Parallel()
	ctx, session := accounting.TrackRequests(t.Context())
	prototype, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/example/action", nil)
	if err != nil {
		t.Fatal(err)
	}
	reservation, err := session.ReserveQuota(prototype, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer reservation.Close()
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "raw.githubusercontent.com" {
			t.Fatalf("quota denial reached %s", r.URL)
		}
		return respond(r, 404, rawText, ""), nil
	}}
	client, err := New(Options{Mode: Online, Transport: hosts})
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.Lookup(ctx, ref(t, "example/action@"+sha))
	if err != nil || result.IsDockerfileOnly() || result.Reason() != availability.LimitReason || hosts.count("raw.githubusercontent.com") != 2 {
		t.Fatalf("result=%+v err=%v requests=%v", result, err, hosts.recorded())
	}
}

func TestDockerfileTreeAcquisitionFailures(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, directory       string
		remaining             int
		rawStatus, treeStatus int
		reason                availability.Reason
	}{
		{"raw misses and denied tree", "", 0, 404, 403, availability.DeniedReason},
		{"raw misses and rate-limited tree", "", 0, 404, 429, availability.LimitReason},
		{"REST fallback and denied tree", "", 0, 503, 403, availability.DeniedReason},
		{"REST fallback and rate-limited tree", "", 0, 503, 429, availability.LimitReason},
		{"REST fallback with one unit remaining", "", 5, 503, 0, availability.LimitReason},
		{"REST fallback cannot finish nested walk", "parent/child/", 7, 503, 0, availability.LimitReason},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			treeSHA := strings.Repeat("d", 40)
			const repo = "api.github.com/repos/example/action"
			raw := "raw.githubusercontent.com/example/action/" + sha + "/" + tc.directory
			contents := repo + "/contents/" + tc.directory
			tree := repo + "/git/trees/" + treeSHA
			ctx := t.Context()
			preflight := tc.treeStatus == 0
			if preflight {
				ctx, _ = accounting.TrackRequests(ctx)
			}
			hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
				switch r.URL.Host + r.URL.RequestURI() {
				case raw + "action.yml", raw + "action.yaml":
					return respond(r, tc.rawStatus, rawText, ""), nil
				case "api.github.com/rate_limit":
					// Four calls read the repository, commit and both manifest names.
					body := fmt.Sprintf(`{"resources":{"core":{"remaining":%d,"reset":%d}}}`, tc.remaining, time.Now().Add(time.Hour).Unix())
					return respond(r, 200, "", body), nil
				case repo:
					return respond(r, 200, "", `{"id":42,"full_name":"example/action"}`), nil
				case repo + "/git/commits/" + sha:
					return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, sha, treeSHA)), nil
				case contents + "action.yml?ref=" + sha, contents + "action.yaml?ref=" + sha:
					return respond(r, 404, "", ""), nil
				case tree:
					if preflight {
						t.Fatal("started tree lookup without enough quota for the walk and identity check")
					}
					return respond(r, tc.treeStatus, "", ""), nil
				}
				t.Fatalf("unexpected request %s", r.URL)
				return nil, nil
			}}
			client, err := New(Options{Mode: Online, Mirrors: references.NoMirrors, Transport: hosts})
			if err != nil {
				t.Fatal(err)
			}
			result, err := client.Lookup(ctx, ref(t, strings.TrimSuffix("example/action/"+tc.directory, "/")+"@"+sha))
			want := []string{raw + "action.yml"}
			if tc.rawStatus == 404 {
				want = append(want, raw+"action.yaml")
			}
			if preflight {
				want = append(want, "api.github.com/rate_limit")
			}
			want = append(want, repo, repo+"/git/commits/"+sha)
			if tc.rawStatus == 503 {
				want = append(want, contents+"action.yml?ref="+sha, contents+"action.yaml?ref="+sha)
			}
			if !preflight {
				want = append(want, tree)
			}
			if err != nil || result.Available() || result.IsDockerfileOnly() || result.Reason() != tc.reason || !slices.Equal(hosts.recorded(), want) {
				t.Fatalf("reason=%v err=%v requests=%v, want reason=%v requests=%v", result.Reason(), err, hosts.recorded(), tc.reason, want)
			}
		})
	}
}

func TestDockerfileDiscoveryRejectsIncompleteDirectoryEvidence(t *testing.T) {
	t.Parallel()
	directorySHA := strings.Repeat("b", 40)
	nextSHA := strings.Repeat("c", 40)
	for _, tc := range []struct {
		name, body string
		reason     availability.Reason
	}{
		{"wrong directory SHA", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[]}`, nextSHA), availability.InaccessibleReason},
		{"malformed JSON", "{", availability.InaccessibleReason},
		{"missing completeness", fmt.Sprintf(`{"sha":%q,"tree":[]}`, directorySHA), availability.InaccessibleReason},
		{"truncated parent", fmt.Sprintf(`{"sha":%q,"truncated":true,"tree":[{"path":"nested","type":"tree","mode":"040000","sha":%q}]}`, directorySHA, nextSHA), availability.InaccessibleReason},
		{"missing directory", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[]}`, directorySHA), availability.InaccessibleReason},
		{"missing child SHA", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"nested","type":"tree","mode":"040000"}]}`, directorySHA), availability.InaccessibleReason},
		{"symlinked directory", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"nested","type":"blob","mode":"120000","sha":%q}]}`, directorySHA, nextSHA), availability.InaccessibleReason},
		{"recursive response", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"nested","type":"tree","mode":"040000","sha":%q},{"path":"nested/Dockerfile"}]}`, directorySHA, nextSHA), availability.InaccessibleReason},
		{"over response limit", strings.Repeat(" ", maxBody+1), availability.LimitReason},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client, err := New(Options{Mode: Online, Transport: transport(func(r *http.Request) (*http.Response, error) {
				if r.URL.RequestURI() != "/repos/example/action/git/trees/"+directorySHA {
					t.Fatalf("unexpected tree read: %s", r.URL)
				}
				return respond(r, 200, "", tc.body), nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			var objects verifiedGitObjects
			defer objects.release()
			filename, missing, err := client.confirmDockerfileOnly(t.Context(), ref(t, "example/action/nested@"+sha), knownRepositoryID(t, 42), directorySHA, &objects)
			if err != nil || filename != "" || missing == nil || missing.Reason() != tc.reason {
				t.Fatalf("filename=%q missing=%v err=%v, want %s", filename, missing, err, tc.reason)
			}
		})
	}
}

func TestRawManifestMissesAdmitEntireNestedDirectoryWalk(t *testing.T) {
	t.Parallel()
	ctx, _ := accounting.TrackRequests(t.Context())
	const repo = "api.github.com/repos/example/action"
	const rateLimit = "api.github.com/rate_limit"
	raw := "raw.githubusercontent.com/example/action/" + sha + "/parent/child/"
	commit := repo + "/git/commits/" + sha
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host + r.URL.RequestURI() {
		case raw + "action.yml", raw + "action.yaml":
			return respond(r, 404, rawText, ""), nil
		case rateLimit:
			// Two units confirm the commit. The tree walk and final identity need four more.
			return respond(r, 200, "", fmt.Sprintf(`{"resources":{"core":{"remaining":5,"reset":%d}}}`, time.Now().Add(time.Hour).Unix())), nil
		case repo:
			return respond(r, 200, "", `{"id":42,"full_name":"example/action"}`), nil
		case "github.com/example/action.git/info/refs?service=git-upload-pack":
			return respond(r, http.StatusNotFound, "", ""), nil
		case commit:
			return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, sha, strings.Repeat("d", 40))), nil
		default:
			t.Fatalf("unexpected request after confirming the commit: %s", r.URL)
			return nil, nil
		}
	}}
	client := newListingClient(t, Options{Mode: Online, Transport: hosts}, &listingResolver{})
	result, err := client.Lookup(ctx, ref(t, "example/action/parent/child@"+sha))
	before := []string{raw + "action.yml", raw + "action.yaml"}
	rest := []string{rateLimit, repo, commit}
	if err != nil || result.Reason() != availability.LimitReason || !matchesPinnedProbeRequests(hosts.recorded(), before, rest, nil, false, false) {
		t.Fatalf("result=%+v err=%v requests=%v", result, err, hosts.recorded())
	}
}

func TestAnnotatedTagFallbackWhenRESTCannotVerifyCommit(t *testing.T) {
	t.Parallel()
	const repo = "api.github.com/repos/example/action"
	const rateLimit = "api.github.com/rate_limit"
	const git = "github.com/example/action.git/info/refs?service=git-upload-pack"
	commit := repo + "/git/commits/" + tagObject
	tagRaw := "raw.githubusercontent.com/example/action/" + tagObject + "/sub/"
	manifest := "raw.githubusercontent.com/example/action/" + sha + "/sub/action.yml"
	for _, tc := range []struct {
		name                string
		rest, git           int
		repositoryStatus    int
		quota, waitForRetry bool
		want                availability.Reason
	}{
		{name: "repository 404", repositoryStatus: http.StatusNotFound, git: http.StatusOK},
		{name: "denied", rest: http.StatusForbidden, git: http.StatusOK},
		{name: "REST unavailable", rest: http.StatusServiceUnavailable, git: http.StatusOK},
		{name: "REST retry before Git listing", rest: http.StatusServiceUnavailable, git: http.StatusOK, waitForRetry: true},
		{name: "insufficient initial quota", quota: true, git: http.StatusOK},
		{name: "denial survives missing listing", rest: http.StatusForbidden, git: http.StatusNotFound, want: availability.DeniedReason},
		{name: "quota failure survives listing outage", quota: true, git: http.StatusServiceUnavailable, want: availability.LimitReason},
		{name: "REST failure survives listing without tag evidence", rest: http.StatusServiceUnavailable, git: http.StatusOK, want: availability.FailedReason},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			if tc.quota {
				ctx, _ = accounting.TrackRequests(ctx)
			}
			restProbeStarted := make(chan struct{})
			commitReads := 0
			hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
				switch r.URL.Host + r.URL.RequestURI() {
				case tagRaw + "action.yml", tagRaw + "action.yaml":
					return respond(r, 404, rawText, ""), nil
				case rateLimit:
					close(restProbeStarted)
					return respond(r, 200, "", fmt.Sprintf(`{"resources":{"core":{"remaining":1,"reset":%d}}}`, time.Now().Add(time.Hour).Unix())), nil
				case repo:
					if tc.repositoryStatus != 0 {
						close(restProbeStarted)
						return respond(r, tc.repositoryStatus, "", ""), nil
					}
					return respond(r, 200, "", `{"id":42,"full_name":"example/action"}`), nil
				case commit:
					commitReads++
					if commitReads == 1 && !tc.waitForRetry || commitReads == 2 && tc.waitForRetry {
						close(restProbeStarted)
					}
					return respond(r, tc.rest, "", ""), nil
				case git:
					// Observe the REST endpoint under test before letting Git win.
					select {
					case <-restProbeStarted:
					case <-r.Context().Done():
						return nil, r.Context().Err()
					}
					body := actionListing()
					if tc.want == availability.FailedReason {
						body = listing(sha)
					}
					return respond(r, tc.git, gitwire.ContentType, body), nil
				case manifest:
					return respond(r, 200, rawText, actionSource), nil
				default:
					t.Fatalf("unexpected request %s", r.URL)
					return nil, nil
				}
			}}
			client := newListingClient(t, Options{Mode: Online, Transport: hosts}, &listingResolver{})
			result, err := client.Lookup(ctx, ref(t, "example/action/sub@"+tagObject))
			before := []string{tagRaw + "action.yml", tagRaw + "action.yaml"}
			var rest, after []string
			if tc.quota {
				rest = append(rest, rateLimit)
			} else {
				rest = append(rest, repo)
				if tc.repositoryStatus == 0 {
					rest = append(rest, commit)
				}
				// When the Git listing wins, cancellation may land before or after the REST retry.
				if tc.rest == http.StatusServiceUnavailable && (tc.want == availability.FailedReason || commitReads == 2) {
					rest = append(rest, commit)
				}
			}
			if tc.want == "" {
				after = []string{manifest}
				if !result.Identity().RepositoryID().IsZero() {
					after = append([]string{repo, gitDiscoveryRequest, repo, repo}, after...)
				}
				if !result.Available() || result.Identity().Commit() != sha || result.Selection().Object() != tagObject || result.Content() != actionSource {
					t.Fatalf("tag selection = %+v, requests = %v", result, hosts.recorded())
				}
			}
			if err != nil || result.Reason() != tc.want || !matchesPinnedProbeRequests(hosts.recorded(), before, rest, after, true, false) {
				t.Fatalf("reason=%v err=%v requests=%v, want reason=%v", result.Reason(), err, hosts.recorded(), tc.want)
			}
		})
	}
}

func TestOfflineRejectsInvalidDockerfileEvidence(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		change func(*cacheRecord)
	}{
		{"wrong version", func(r *cacheRecord) { r.Version = cacheVersion }},
		{"wrong host", func(r *cacheRecord) { r.Host = "example.com" }},
		{"wrong repository", func(r *cacheRecord) { r.Repository = "example/other" }},
		{"missing repository ID", func(r *cacheRecord) { r.RepositoryID = repository.ID{} }},
		{"wrong directory", func(r *cacheRecord) { r.Directory = "other" }},
		{"wrong commit", func(r *cacheRecord) { r.Commit = branchTip }},
		{"wrong observation", func(r *cacheRecord) { r.ObservedAt = "" }},
		{"YAML filename", func(r *cacheRecord) { r.Filename = "action.yml" }},
		{"unexpected contents", func(r *cacheRecord) {
			r.Content = "FROM scratch"
			r.SHA256 = sha256hex.Digest([]byte(r.Content))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client, err := New(Options{Mode: Offline, CacheDir: t.TempDir(), Transport: transport(func(r *http.Request) (*http.Response, error) {
				t.Fatalf("unexpected network request %s", r.URL)
				return nil, nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			reference := ref(t, "example/action/sub@"+sha)
			file, valid := selectedFile(reference, reference.Repository(), "action", knownRepositoryID(t, 42), sha, sha, actions.ObjectRoute(), time.Now().UTC().Format(time.RFC3339Nano))
			if !valid {
				t.Fatal("invalid fixture selection")
			}
			file.filename = "Dockerfile"
			if err := client.store(t.Context(), file); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(client.bucket(reference, sha), dockerfileEvidenceFilename)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var record cacheRecord
			if err := json.Unmarshal(data, &record); err != nil {
				t.Fatal(err)
			}
			tc.change(&record)
			data, err = json.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			result, err := client.Lookup(t.Context(), reference)
			if err != nil || result.IsDockerfileOnly() || result.Reason() != availability.FailedReason {
				t.Fatalf("invalid proof became available: %+v, %v", result, err)
			}
		})
	}
}

func TestDockerfileEvidencePreservesYAMLCachePriority(t *testing.T) {
	t.Parallel()
	for _, corrupt := range []bool{false, true} {
		t.Run(fmt.Sprintf("corrupt=%t", corrupt), func(t *testing.T) {
			t.Parallel()
			client, err := New(Options{Mode: Offline, CacheDir: t.TempDir(), Transport: transport(func(r *http.Request) (*http.Response, error) {
				t.Fatalf("unexpected network request %s", r.URL)
				return nil, nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			request := ref(t, "example/action@"+sha)
			file, valid := selectedFile(request, request.Repository(), "action", knownRepositoryID(t, 42), sha, sha, actions.ObjectRoute(), time.Now().UTC().Format(time.RFC3339Nano))
			if !valid {
				t.Fatal("invalid fixture selection")
			}
			file.filename = "Dockerfile"
			if err := client.store(t.Context(), file); err != nil {
				t.Fatal(err)
			}
			record := cacheRecord{
				Version: cacheVersion, Host: request.Host(), Repository: request.Repository(), RepositoryID: file.identity.RepositoryID(),
				Commit: sha, ObservedAt: file.observedAt, Filename: "action.yml", Content: actionSource,
				SHA256: sha256hex.Digest([]byte(actionSource)),
			}
			if corrupt {
				record.SHA256 = sha256hex.Digest(nil)
			}
			writeCacheFixture(t, filepath.Join(client.bucket(request, sha), cacheFilename), record)
			result, err := client.Lookup(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			if corrupt {
				if result.Reason() != availability.FailedReason || result.IsDockerfileOnly() {
					t.Fatalf("Dockerfile evidence masked corrupt YAML: %+v", result)
				}
			} else if !result.Available() || result.Content() != actionSource {
				t.Fatalf("Dockerfile evidence displaced cached YAML: %+v", result)
			}
		})
	}
}

func TestDockerfilePublicationPreservesSharedCacheRecords(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		change func(*cacheRecord)
		block  bool
	}{
		{name: "YAML", change: func(record *cacheRecord) {
			record.Filename, record.Content = "action.yml", actionSource
			record.SHA256 = sha256hex.Digest([]byte(actionSource))
		}},
		{name: "matching legacy record"},
		{name: "wrong commit", change: func(record *cacheRecord) { record.Commit = branchTip }},
		{name: "wrong repository ID", change: func(record *cacheRecord) { record.RepositoryID = knownRepositoryID(t, 99) }},
		{name: "wrong tag object", change: func(record *cacheRecord) { record.TagObject = tagObject }},
		{name: "corrupt checksum", change: func(record *cacheRecord) { record.SHA256 = "wrong" }},
		{name: "publication failure", block: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client, err := New(Options{CacheDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			request := ref(t, "example/action@"+sha)
			id := knownRepositoryID(t, 42)
			file, valid := selectedFile(request, request.Repository(), "action", id, sha, sha, actions.ObjectRoute(), time.Now().UTC().Format(time.RFC3339Nano))
			if !valid {
				t.Fatal("invalid fixture selection")
			}
			file.filename = "Dockerfile"
			bucket := client.bucket(request, sha)
			path := filepath.Join(bucket, cacheFilename)
			if err := os.MkdirAll(bucket, 0o700); err != nil {
				t.Fatal(err)
			}
			record := cacheRecord{
				Version: cacheVersion, Host: request.Host(), Repository: request.Repository(), RepositoryID: id,
				Commit: sha, ObservedAt: file.observedAt, Filename: file.filename, SHA256: sha256hex.Digest(nil),
			}
			if tc.change != nil {
				tc.change(&record)
			}
			writeCacheFixture(t, path, record)
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if tc.block {
				if err := os.Mkdir(filepath.Join(bucket, dockerfileEvidenceFilename), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if err := client.store(t.Context(), file); (err != nil) != tc.block {
				t.Fatalf("publication error = %v", err)
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("legacy path changed: %q, %v", after, err)
			}
		})
	}
}

func TestWarmCachedDockerfileEvidenceKeepsLegacyRecord(t *testing.T) {
	t.Parallel()
	client, err := New(Options{CacheDir: t.TempDir(), Transport: transport(func(r *http.Request) (*http.Response, error) {
		t.Errorf("unexpected request %s", r.URL)
		return nil, errors.New("unexpected request")
	})})
	if err != nil {
		t.Fatal(err)
	}
	request := ref(t, "example/action@"+sha)
	file, valid := selectedFile(request, request.Repository(), "action", knownRepositoryID(t, 42), sha, sha, actions.ObjectRoute(), time.Now().UTC().Format(time.RFC3339Nano))
	if !valid {
		t.Fatal("invalid fixture selection")
	}
	file.filename = "Dockerfile"
	if err := client.store(t.Context(), file); err != nil {
		t.Fatal(err)
	}
	// The preceding branch build could leave both records on disk.
	seedLegacyDockerfileCache(t, client, request, sha)
	ctx, _ := network.WithSession(t.Context(), network.Options{WarmCache: true})
	result, err := client.Lookup(ctx, request)
	if err != nil || !result.IsDockerfileOnly() || result.Selection() != file.selection {
		t.Fatalf("warm cache result = %+v, %v", result, err)
	}
	assertDockerfileEvidenceCache(t, client, request, sha, true)
}
