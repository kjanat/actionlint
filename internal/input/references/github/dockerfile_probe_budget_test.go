package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/gitwire"
	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/integrations/network"
	"actionlint.kjanat.dev/v2/internal/model/availability"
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

func TestPinnedCommitStillVerifiedWhenQuotaUnknownAndListingTimesOut(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const repo = "api.github.com/repos/example/action"
		const git = "github.com/example/action.git/info/refs?service=git-upload-pack"
		const rateLimit = "api.github.com/rate_limit"
		raw := "raw.githubusercontent.com/example/action/" + sha + "/"
		commit := repo + "/git/commits/" + sha
		treeSHA := strings.Repeat("d", 40)
		tree := repo + "/git/trees/" + treeSHA
		start := time.Now()
		hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
			switch r.URL.Host + r.URL.RequestURI() {
			case raw + "action.yml", raw + "action.yaml":
				return respond(r, 404, rawText, ""), nil
			case rateLimit:
				return respond(r, 200, "", "{}"), nil
			case git:
				<-r.Context().Done()
				return nil, r.Context().Err()
			case repo:
				return respond(r, 200, "", `{"id":42,"full_name":"example/action"}`), nil
			case repo + "/contents/action.yml?ref=" + sha, repo + "/contents/action.yaml?ref=" + sha:
				return respond(r, 404, "", ""), nil
			case commit:
				return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, sha, treeSHA)), nil
			case tree:
				return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"Dockerfile","type":"blob","mode":"100644"}]}`, treeSHA)), nil
			default:
				t.Errorf("unexpected request %s", r.URL)
				return nil, errors.New("unexpected request")
			}
		}}
		client := newListingClient(t, Options{Transport: hosts}, &listingResolver{})
		ctx, _ := accounting.TrackRequests(t.Context())
		result, err := client.Lookup(ctx, ref(t, "example/action@"+sha))
		if err != nil || !result.IsDockerfileOnly() || result.Identity().Commit() != sha || time.Since(start) != client.client.Timeout {
			t.Errorf("verified commit after listing timeout = %+v, %v, elapsed %v", result, err, time.Since(start))
		}
		before := []string{raw + "action.yml", raw + "action.yaml"}
		rest := []string{rateLimit, repo, commit}
		after := []string{repo + "/contents/action.yml?ref=" + sha, repo + "/contents/action.yaml?ref=" + sha, tree, repo}
		if !matchesPinnedProbeRequests(hosts.recorded(), before, rest, after, true, false) {
			t.Errorf("unexpected requests: %v", hosts.recorded())
		}
	})
}

func TestPinnedCommitResumesAfterSpeculativeQuotaDrops(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const repo = "api.github.com/repos/example/action"
		const git = "github.com/example/action.git/info/refs?service=git-upload-pack"
		const rateLimit = "api.github.com/rate_limit"
		raw := "raw.githubusercontent.com/example/action/" + sha + "/"
		commit := repo + "/git/commits/" + sha
		treeSHA := strings.Repeat("d", 40)
		tree := repo + "/git/trees/" + treeSHA
		start := time.Now()
		reset := start.Add(time.Hour).Unix()
		repositoryReads := 0
		hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
			switch r.URL.Host + r.URL.RequestURI() {
			case raw + "action.yml", raw + "action.yaml":
				return respond(r, http.StatusNotFound, rawText, ""), nil
			case rateLimit:
				return respond(r, http.StatusOK, "", fmt.Sprintf(`{"resources":{"core":{"remaining":66,"reset":%d}}}`, reset)), nil
			case git:
				time.Sleep(time.Second)
				return respond(r, http.StatusOK, gitwire.ContentType, actionListing()), nil
			case repo:
				repositoryReads++
				response := respond(r, http.StatusOK, "", `{"id":42,"full_name":"example/action"}`)
				if repositoryReads == 1 {
					response.Header.Set("X-RateLimit-Remaining", "64")
					response.Header.Set("X-RateLimit-Reset", strconv.FormatInt(reset, 10))
				}
				return response, nil
			case commit:
				if elapsed := time.Since(start); elapsed != time.Second {
					t.Errorf("commit started after %v, want Git to finish at 1s", elapsed)
				}
				return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, sha, treeSHA)), nil
			case tree:
				return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"Dockerfile","type":"blob","mode":"100644"}]}`, treeSHA)), nil
			default:
				t.Errorf("unexpected request %s", r.URL)
				return nil, errors.New("unexpected request")
			}
		}}
		client := newListingClient(t, Options{Transport: hosts}, &listingResolver{})
		ctx, tracker := accounting.TrackRequests(t.Context())
		result, err := client.Lookup(ctx, ref(t, "example/action@"+sha))
		if err != nil || !result.IsDockerfileOnly() || result.Identity().Commit() != sha || result.Identity().RepositoryID() != knownRepositoryID(t, 42) {
			t.Errorf("verified commit after quota drop = %+v, %v", result, err)
		}
		before := []string{raw + "action.yml", raw + "action.yaml"}
		if repositoryReads != 2 || !matchesPinnedProbeRequests(hosts.recorded(), before, []string{rateLimit, repo, commit}, []string{tree, repo}, true, false) {
			t.Errorf("unexpected requests: %v", hosts.recorded())
		}
		stats := tracker.Statistics()
		if len(stats.Quotas) != 1 || stats.Quotas[0].Remaining == nil || *stats.Quotas[0].Remaining != 61 {
			t.Errorf("quota after commit, tree, and final identity checks = %+v", stats.Quotas)
		}
		for _, group := range stats.Requests {
			if group.RequestKind == accounting.REST && group.Purpose == "action-metadata" &&
				(group.Attempts != 4 || group.QuotaRejections != 1) {
				t.Errorf("REST request accounting = %+v", group)
			}
		}
	})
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

func TestSpeculativeListingCancellationPreservesNamedConsumer(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"later named lookup retries", "waiting named lookup shares", "waiting named lookup spends its budget"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				const repo = "api.github.com/repos/example/action"
				const git = "github.com/example/action.git/info/refs?service=git-upload-pack"
				raw := "raw.githubusercontent.com/example/action/" + sha + "/"
				treeSHA := strings.Repeat("d", 40)
				listingStarted := make(chan struct{})
				allowCommit := make(chan struct{})
				allowListing := make(chan struct{})
				listings := 0
				var manifests atomic.Int32
				listingCanceled := false
				hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
					switch r.URL.Host + r.URL.RequestURI() {
					case git:
						listings++
						if listings == 1 {
							close(listingStarted)
							select {
							case <-allowListing:
							case <-r.Context().Done():
								listingCanceled = true
								return nil, r.Context().Err()
							}
						}
						return respond(r, 200, gitwire.ContentType, actionListing()), nil
					case repo:
						return respond(r, 200, "", `{"id":42,"full_name":"example/action"}`), nil
					case repo + "/git/commits/" + sha:
						<-allowCommit
						return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, sha, treeSHA)), nil
					case repo + "/git/trees/" + treeSHA:
						return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"Dockerfile","type":"blob","mode":"100644"}]}`, treeSHA)), nil
					case raw + "action.yml":
						if manifests.Add(1) > 1 {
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
				expires := name == "waiting named lookup spends its budget"
				if expires {
					client.client.Timeout = 2 * lookupBudget
					gitRemoteRefs, err := newGitRemoteRefsClientWithCredentials(client.client, "")
					if err != nil {
						t.Fatal(err)
					}
					client.gitRemoteRefs = gitRemoteRefs
				}
				pinned := ref(t, "example/action@"+sha)
				named := ref(t, "example/action@v1")
				pinnedDone, namedDone := make(chan error, 1), make(chan error, 1)
				go func() {
					result, err := client.Lookup(t.Context(), pinned)
					if err != nil || !result.IsDockerfileOnly() {
						err = fmt.Errorf("pinned lookup = %+v, %w", result, err)
					}
					pinnedDone <- err
				}()
				<-listingStarted
				lookupNamed := func() {
					result, err := client.Lookup(t.Context(), named)
					if err != nil || !result.Available() || result.Identity().Commit() != sha || result.Selection().Object() != tagObject {
						err = fmt.Errorf("named lookup = %+v, %w", result, err)
					}
					namedDone <- err
				}
				expiredNamed := make(chan error, 1)
				if expires {
					go func() {
						result, err := client.Lookup(t.Context(), named)
						if err != nil || result.Available() || result.Reason() != availability.FailedReason {
							err = fmt.Errorf("expired named lookup = %+v, %w", result, err)
						}
						expiredNamed <- err
					}()
					synctest.Wait()
					// The second named caller has one more second in its own budget.
					time.Sleep(time.Second)
				}
				joined := name != "later named lookup retries"
				if joined {
					go lookupNamed()
					synctest.Wait()
				}
				close(allowCommit)
				if err := <-pinnedDone; err != nil {
					t.Error(err)
				}
				synctest.Wait()
				if listings != 1 || listingCanceled == joined {
					t.Errorf("pinned lookup left %d listings, canceled=%t, named consumer joined=%t", listings, listingCanceled, joined)
				}
				if expires {
					time.Sleep(lookupBudget - time.Second/2)
					synctest.Wait()
					select {
					case err := <-expiredNamed:
						if err != nil {
							t.Error(err)
						}
					default:
						t.Error("the first named lookup did not expire while waiting for the active transfer")
					}
					if listings != 1 || listingCanceled {
						t.Errorf("named lookup expiry interrupted the other consumer: listings=%d, canceled=%t", listings, listingCanceled)
					}
				}
				if joined {
					close(allowListing)
				} else {
					lookupNamed()
				}
				if err := <-namedDone; err != nil {
					t.Error(err)
				}
				wantListings := 2
				if joined {
					wantListings = 1
				}
				cached, missing, err := client.listings.get(t.Context(), client, "Example/Action", requiredRefListing)
				if err != nil || missing != nil || cached == nil || cached.peeled[tagObject] != sha || listings != wantListings {
					t.Fatalf("completed observation: listing=%v missing=%v err=%v requests=%d, want %d", cached, missing, err, listings, wantListings)
				}
			})
		})
	}
}

func TestMalformedRESTCommitDoesNotOverridePinnedTag(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, body       string
		gitStatus        int
		identityConflict bool
	}{
		{name: "bad JSON", body: "{", gitStatus: http.StatusOK},
		{name: "wrong commit", body: fmt.Sprintf(`{"sha":%q}`, sha), gitStatus: http.StatusOK},
		{name: "wrong commit with no listing", body: fmt.Sprintf(`{"sha":%q}`, sha), gitStatus: http.StatusNotFound},
		{name: "repository identity conflict", gitStatus: http.StatusOK, identityConflict: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				const repo = "api.github.com/repos/example/action"
				const git = "github.com/example/action.git/info/refs?service=git-upload-pack"
				raw := "raw.githubusercontent.com/example/action/" + tagObject + "/"
				manifest := "raw.githubusercontent.com/example/action/" + sha + "/action.yml"
				commit := repo + "/git/commits/" + tagObject
				hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
					switch r.URL.Host + r.URL.RequestURI() {
					case raw + "action.yml", raw + "action.yaml":
						return respond(r, 404, rawText, ""), nil
					case repo:
						return respond(r, 200, "", `{"id":42,"full_name":"example/action"}`), nil
					case commit:
						return respond(r, 200, "", tc.body), nil
					case git:
						select {
						case <-time.After(time.Second):
							return respond(r, tc.gitStatus, gitwire.ContentType, actionListing()), nil
						case <-r.Context().Done():
							return nil, r.Context().Err()
						}
					case manifest:
						return respond(r, 200, rawText, actionSource), nil
					default:
						t.Errorf("unexpected request %s", r.URL)
						return nil, errors.New("unexpected request")
					}
				}}
				client := newListingClient(t, Options{Transport: hosts}, &listingResolver{})
				reference := ref(t, "example/action@"+tagObject)
				ctx, stop := network.StartLookupBudget(t.Context(), lookupBudget)
				defer stop()
				id := knownRepositoryID(t, 42)
				if tc.identityConflict {
					id = knownRepositoryID(t, 99)
				}
				result, err := client.fetchSelectedFile(ctx, reference, "action", []string{"action.yml", "action.yaml"}, id, tagObject, tagObject, actions.ObjectRoute(), time.Now().UTC().Format(time.RFC3339Nano))
				var after []string
				rest := []string{repo, commit}
				if tc.gitStatus == http.StatusOK && !tc.identityConflict {
					after = []string{repo, gitDiscoveryRequest, repo, repo, manifest}
					if err != nil || !result.Available() || result.identity.Commit() != sha || result.selection.Object() != tagObject || result.content != actionSource {
						t.Errorf("tagged manifest = %+v, %v", result, err)
					}
				} else if err != nil || result.Available() || result.missing.Reason() != availability.FailedReason {
					t.Errorf("failure = %+v, %v", result, err)
				}
				if tc.identityConflict {
					rest = []string{repo}
				}
				before := []string{raw + "action.yml", raw + "action.yaml"}
				if !matchesPinnedProbeRequests(hosts.recorded(), before, rest, after, !tc.identityConflict, false) {
					t.Errorf("requests = %v, want probes between %v and %v", hosts.recorded(), before, after)
				}
			})
		})
	}
}
