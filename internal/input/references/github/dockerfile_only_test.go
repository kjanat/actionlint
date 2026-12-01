package github

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/gitwire"
	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/model/availability"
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
		name, revision                 string
		wrongCommit, changedRepository bool
	}{
		{name: "pinned", revision: sha},
		{name: "named annotated tag", revision: "v1"},
		{name: "unverified commit", revision: sha, wrongCommit: true},
		{name: "repository changed", revision: sha, changedRepository: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reference := ref(t, "example/action/sub@"+tc.revision)
			treeSHA := strings.Repeat("d", 40)
			subTreeSHA := strings.Repeat("e", 40)
			const repoURL = "api.github.com/repos/example/action"
			const gitRefs = "github.com/example/action.git/info/refs?service=git-upload-pack"
			rawDir := "raw.githubusercontent.com/example/action/" + sha + "/sub/"
			commitURL := repoURL + "/git/commits/" + sha
			treeURL := repoURL + "/git/trees/" + treeSHA
			subTreeURL := repoURL + "/git/trees/" + subTreeSHA
			repoReads := 0
			hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
				switch r.URL.Host + r.URL.RequestURI() {
				case gitRefs:
					return respond(r, 200, gitwire.ContentType, actionListing()), nil
				case rawDir + "action.yml", rawDir + "action.yaml":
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
					return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"Dockerfile","type":"blob","mode":"100644"}]}`, subTreeSHA)), nil
				}
				t.Fatalf("unexpected request %s", r.URL)
				return nil, nil
			}}
			options := Options{Mode: Online, Transport: hosts, CacheDir: t.TempDir()}
			client, err := New(options)
			if err != nil {
				t.Fatal(err)
			}
			wantRequests := []string{rawDir + "action.yml", rawDir + "action.yaml", repoURL, commitURL}
			wantObject := sha
			if tc.revision == "v1" {
				client = newListingClient(t, options, &listingResolver{})
				wantRequests = append([]string{gitRefs}, wantRequests...)
				wantObject = tagObject
			}
			if !tc.wrongCommit {
				wantRequests = append(wantRequests, treeURL, subTreeURL, repoURL)
			}
			result, err := client.Lookup(t.Context(), reference)
			confirmed := !tc.wrongCommit && !tc.changedRepository
			if err != nil || result.IsDockerfileOnly() != confirmed || result.Available() || !slices.Equal(hosts.recorded(), wantRequests) {
				t.Fatalf("result=%+v err=%v requests=%v", result, err, hosts.recorded())
			}
			if confirmed && (result.Identity().Commit() != sha || result.Selection().Object() != wantObject || result.Identity().RepositoryID() != knownRepositoryID(t, 42)) {
				t.Fatalf("incorrect selection: %+v", result.Selection())
			}
			options.Mode = Offline
			offline, err := New(options)
			if err != nil {
				t.Fatal(err)
			}
			cached, err := offline.Lookup(t.Context(), reference)
			if err != nil || cached.IsDockerfileOnly() != confirmed || !slices.Equal(hosts.recorded(), wantRequests) {
				t.Fatalf("offline result=%+v err=%v requests=%v", cached, err, hosts.recorded())
			}
		})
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
			filename, missing, err := client.confirmDockerfileOnly(t.Context(), ref(t, "example/action/nested@"+sha), directorySHA)
			if err != nil || filename != "" || missing == nil || missing.Reason() != tc.reason {
				t.Fatalf("filename=%q missing=%v err=%v, want %s", filename, missing, err, tc.reason)
			}
		})
	}
}

func TestRawManifestMissesAdmitEntireNestedDirectoryWalk(t *testing.T) {
	t.Parallel()
	ctx, _ := accounting.TrackRequests(t.Context())
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "raw.githubusercontent.com" {
			return respond(r, 404, rawText, ""), nil
		}
		if r.URL.Host == "api.github.com" && r.URL.Path == "/rate_limit" {
			// Two repository reads, the commit, and three trees require six units.
			return respond(r, 200, "", fmt.Sprintf(`{"resources":{"core":{"remaining":5,"reset":%d}}}`, time.Now().Add(time.Hour).Unix())), nil
		}
		t.Fatalf("spent quota on a partial directory walk: %s", r.URL)
		return nil, nil
	}}
	client, err := New(Options{Mode: Online, Transport: hosts})
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.Lookup(ctx, ref(t, "example/action/parent/child@"+sha))
	if err != nil || result.Reason() != availability.LimitReason || hosts.count("raw.githubusercontent.com") != 2 || hosts.count("api.github.com") != 1 {
		t.Fatalf("result=%+v err=%v requests=%v", result, err, hosts.recorded())
	}
}
