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
		{"missing dockerfile", "other", "100644", "blob", "", false, false},
		{"yml present", "Dockerfile", "100644", "blob", "action.yml", false, false},
		{"yaml present", "Dockerfile", "100644", "blob", "action.yaml", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reference := ref(t, "example/action/sub@"+sha)
			treeSHA := strings.Repeat("d", 40)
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
				case "/repos/example/action/contents/sub/action.yml", "/repos/example/action/contents/sub/action.yaml":
					if r.URL.Query().Get("ref") != sha {
						t.Fatal(r.URL)
					}
					return respond(r, 404, "", ""), nil
				case "/repos/example/action/git/trees/" + treeSHA:
					if r.URL.Query().Get("recursive") != "1" {
						t.Fatal(r.URL)
					}
					extra := ""
					if tc.manifest != "" {
						extra = fmt.Sprintf(`,{"path":"sub/%s","mode":"100644","type":"blob"}`, tc.manifest)
					}
					return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"truncated":%t,"tree":[{"path":"sub/%s","mode":%q,"type":%q}%s]}`, treeSHA, tc.truncated, tc.filename, tc.mode, tc.kind, extra)), nil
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
			const repoURL = "api.github.com/repos/example/action"
			const gitRefs = "github.com/example/action.git/info/refs?service=git-upload-pack"
			rawDir := "raw.githubusercontent.com/example/action/" + sha + "/sub/"
			commitURL := repoURL + "/git/commits/" + sha
			treeURL := repoURL + "/git/trees/" + treeSHA + "?recursive=1"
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
					return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"sub/Dockerfile","type":"blob","mode":"100644"}]}`, treeSHA)), nil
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
				wantRequests = append(wantRequests, treeURL, repoURL)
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
		name                  string
		rawStatus, treeStatus int
		reason                availability.Reason
	}{
		{"raw misses and denied tree", 404, 403, availability.DeniedReason},
		{"raw misses and rate-limited tree", 404, 429, availability.LimitReason},
		{"REST fallback and denied tree", 503, 403, availability.DeniedReason},
		{"REST fallback and rate-limited tree", 503, 429, availability.LimitReason},
		{"REST fallback with one unit remaining", 503, 0, availability.LimitReason},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			treeSHA := strings.Repeat("d", 40)
			const repo = "api.github.com/repos/example/action"
			raw := "raw.githubusercontent.com/example/action/" + sha + "/"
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
					body := fmt.Sprintf(`{"resources":{"core":{"remaining":5,"reset":%d}}}`, time.Now().Add(time.Hour).Unix())
					return respond(r, 200, "", body), nil
				case repo:
					return respond(r, 200, "", `{"id":42,"full_name":"example/action"}`), nil
				case repo + "/git/commits/" + sha:
					return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, sha, treeSHA)), nil
				case repo + "/contents/action.yml?ref=" + sha, repo + "/contents/action.yaml?ref=" + sha:
					return respond(r, 404, "", ""), nil
				case tree:
					if preflight {
						t.Fatal("spent the last unit on the tree before verifying repository identity")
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
			result, err := client.Lookup(ctx, ref(t, "example/action@"+sha))
			want := []string{raw + "action.yml"}
			if tc.rawStatus == 404 {
				want = append(want, raw+"action.yaml")
			}
			if preflight {
				want = append(want, "api.github.com/rate_limit")
			}
			want = append(want, repo, repo+"/git/commits/"+sha)
			if tc.rawStatus == 503 {
				want = append(want, repo+"/contents/action.yml?ref="+sha, repo+"/contents/action.yaml?ref="+sha)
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
