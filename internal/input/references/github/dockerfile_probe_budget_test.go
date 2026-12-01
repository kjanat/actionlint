package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/gitwire"
	"actionlint.kjanat.dev/v2/internal/integrations/network"
)

func TestDockerfileCommitProbeLeavesTimeForAnnotatedTag(t *testing.T) {
	t.Parallel()
	for _, cancelAfter := range []time.Duration{0, time.Second} {
		t.Run(fmt.Sprintf("cancel-after=%v", cancelAfter), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				ctx, cancelLookup := context.WithCancel(t.Context())
				defer cancelLookup()
				const repo = "api.github.com/repos/example/action"
				const git = "github.com/example/action.git/info/refs?service=git-upload-pack"
				tagRaw := "raw.githubusercontent.com/example/action/" + tagObject + "/"
				manifest := "raw.githubusercontent.com/example/action/" + sha + "/action.yml"
				start := time.Now()
				hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
					switch r.URL.Host + r.URL.RequestURI() {
					case tagRaw + "action.yml", tagRaw + "action.yaml":
						time.Sleep(10 * time.Second)
						return respond(r, 404, rawText, ""), nil
					case repo:
						if cancelAfter != 0 {
							timer := time.AfterFunc(cancelAfter, cancelLookup)
							defer timer.Stop()
						}
						<-r.Context().Done()
						return nil, r.Context().Err()
					case git:
						if got := time.Since(start); got != 20*time.Second {
							t.Errorf("Git started after %v, want 20s", got)
						}
						select {
						case <-time.After(2 * time.Second):
							return respond(r, 200, gitwire.ContentType, actionListing()), nil
						case <-r.Context().Done():
							return nil, r.Context().Err()
						}
					case manifest:
						time.Sleep(4 * time.Second)
						return respond(r, 200, rawText, actionSource), nil
					default:
						t.Errorf("unexpected request %s", r.URL)
						return nil, errors.New("unexpected request")
					}
				}}
				client := newListingClient(t, Options{Transport: hosts}, &listingResolver{})
				result, err := client.Lookup(ctx, ref(t, "example/action@"+tagObject))
				before := []string{tagRaw + "action.yml", tagRaw + "action.yaml"}
				var after []string
				if cancelAfter != 0 {
					if !errors.Is(err, context.Canceled) {
						t.Errorf("lookup cancellation = %v", err)
					}
				} else {
					after = []string{manifest}
					if err != nil || !result.Available() || result.Identity().Commit() != sha || result.Selection().Object() != tagObject || time.Since(start) != 26*time.Second {
						t.Errorf("peeled manifest = %+v, %v", result, err)
					}
				}
				if !matchesPinnedProbeRequests(hosts.recorded(), before, []string{repo}, after, true, false) {
					t.Errorf("requests = %v, want both probes between %v and %v", hosts.recorded(), before, after)
				}
			})
		})
	}
}

func TestSlowDockerfileProbeCompletesWithoutGitTagEvidence(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		gitStatus int
	}{
		{"resolver disabled", 0},
		{"no matching tag", http.StatusOK},
		{"listing 404", http.StatusNotFound},
		{"listing offline", http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				const repo = "api.github.com/repos/example/action"
				const git = "github.com/example/action.git/info/refs?service=git-upload-pack"
				raw := "raw.githubusercontent.com/example/action/" + sha + "/"
				commit := repo + "/git/commits/" + sha
				treeSHA := strings.Repeat("d", 40)
				tree := repo + "/git/trees/" + treeSHA
				start := time.Now()
				repoReads := 0
				hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
					switch r.URL.Host + r.URL.RequestURI() {
					case raw + "action.yml", raw + "action.yaml":
						time.Sleep(6 * time.Second)
						return respond(r, 404, rawText, ""), nil
					case repo:
						repoReads++
						if repoReads == 1 {
							select {
							case <-time.After(12 * time.Second):
							case <-r.Context().Done():
								return nil, r.Context().Err()
							}
						}
						return respond(r, 200, "", `{"id":42,"full_name":"example/action"}`), nil
					case git:
						if tc.gitStatus == 0 {
							t.Error("listing attempted with resolver disabled")
							return nil, errors.New("unexpected listing")
						}
						if elapsed := time.Since(start); elapsed != 12*time.Second {
							t.Errorf("Git started after %v, want 12s", elapsed)
						}
						return respond(r, tc.gitStatus, gitwire.ContentType, actionListing()), nil
					case commit:
						return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, sha, treeSHA)), nil
					case tree:
						return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"Dockerfile","type":"blob","mode":"100644"}]}`, treeSHA)), nil
					default:
						t.Errorf("unexpected request %s", r.URL)
						return nil, errors.New("unexpected request")
					}
				}}
				options := Options{Transport: hosts}
				var client *GitHub
				if tc.gitStatus != 0 {
					client = newListingClient(t, options, &listingResolver{})
				} else {
					var err error
					client, err = New(options)
					if err != nil {
						t.Fatal(err)
					}
				}

				result, err := client.Lookup(t.Context(), ref(t, "example/action@"+sha))
				before := []string{raw + "action.yml", raw + "action.yaml"}
				after := []string{tree, repo}
				if err != nil || !result.IsDockerfileOnly() || result.Identity().Commit() != sha ||
					!matchesPinnedProbeRequests(hosts.recorded(), before, []string{repo, commit}, after, tc.gitStatus != 0, false) ||
					time.Since(start) != 24*time.Second {
					t.Fatalf("result=%+v err=%v requests=%v after %v", result, err, hosts.recorded(), time.Since(start))
				}
			})
		})
	}
}

func TestPinnedProbesPauseWhileTransfersAreQueued(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const repo = "api.github.com/repos/example/action"
		const git = "github.com/example/action.git/info/refs?service=git-upload-pack"
		treeSHA := strings.Repeat("d", 40)
		hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
			switch r.URL.Host + r.URL.RequestURI() {
			case repo:
				return respond(r, 200, "", `{"id":42,"full_name":"example/action"}`), nil
			case repo + "/git/commits/" + sha:
				return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, sha, treeSHA)), nil
			case repo + "/git/trees/" + treeSHA:
				return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"Dockerfile","type":"blob","mode":"100644"}]}`, treeSHA)), nil
			case git:
				return respond(r, 404, "", ""), nil
			default:
				t.Errorf("unexpected request %s", r.URL)
				return nil, errors.New("unexpected request")
			}
		}}
		client := newListingClient(t, Options{Transport: hosts}, &listingResolver{})
		if err := client.requests.Acquire(t.Context(), concurrentTransfers); err != nil {
			t.Fatal(err)
		}
		ctx, stop := network.StartLookupBudget(t.Context(), 5*time.Second)
		defer stop()
		result := make(chan error, 1)
		request := ref(t, "example/action@"+sha)
		repositoryID := knownRepositoryID(t, 42)
		go func() {
			filename, id, listing, missing, err := client.confirmDockerfileAfterRawManifestMisses(ctx, request, sha, repositoryID, true)
			if filename != "Dockerfile" || id != repositoryID || listing != nil || missing != nil || err != nil {
				result <- fmt.Errorf("verification = %q, %v, listing=%t, missing=%v, error=%w", filename, id, listing != nil, missing, err)
				return
			}
			result <- nil
		}()
		synctest.Wait()
		time.Sleep(time.Minute)
		if ctx.Err() != nil || len(hosts.recorded()) != 0 {
			t.Errorf("queued probes consumed the budget or issued requests: %v, %v", ctx.Err(), hosts.recorded())
		}
		client.requests.Release(concurrentTransfers)
		if err := <-result; err != nil {
			t.Fatal(err)
		}
	})
}

func TestCanceledSpeculativeListingCanBeRetried(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const repo = "api.github.com/repos/example/action"
		const git = "github.com/example/action.git/info/refs?service=git-upload-pack"
		raw := "raw.githubusercontent.com/example/action/" + sha + "/"
		treeSHA := strings.Repeat("d", 40)
		listingStarted := make(chan struct{})
		listings, manifests := 0, 0
		hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
			switch r.URL.Host + r.URL.RequestURI() {
			case git:
				listings++
				if listings == 1 {
					close(listingStarted)
					<-r.Context().Done()
					return nil, r.Context().Err()
				}
				return respond(r, 200, gitwire.ContentType, actionListing()), nil
			case repo:
				return respond(r, 200, "", `{"id":42,"full_name":"example/action"}`), nil
			case repo + "/git/commits/" + sha:
				<-listingStarted
				return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, sha, treeSHA)), nil
			case repo + "/git/trees/" + treeSHA:
				return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"Dockerfile","type":"blob","mode":"100644"}]}`, treeSHA)), nil
			case raw + "action.yml":
				manifests++
				if manifests == 2 {
					return respond(r, 200, rawText, actionSource), nil
				}
				fallthrough
			case raw + "action.yaml":
				return respond(r, 404, rawText, ""), nil
			default:
				t.Errorf("unexpected request %s", r.URL)
				return nil, errors.New("unexpected request")
			}
		}}
		client := newListingClient(t, Options{Transport: hosts}, &listingResolver{})
		first, err := client.Lookup(t.Context(), ref(t, "example/action@"+sha))
		if err != nil || !first.IsDockerfileOnly() {
			t.Fatalf("pinned lookup = %+v, %v", first, err)
		}
		second, err := client.Lookup(t.Context(), ref(t, "example/action@v1"))
		if err != nil || !second.Available() || second.Identity().Commit() != sha || listings != 2 {
			t.Fatalf("named lookup = %+v, %v after %d listings", second, err, listings)
		}
	})
}
