package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/model/availability"
)

func TestSiblingDockerfileActionsShareImmutableReads(t *testing.T) {
	t.Parallel()
	for _, overlap := range []string{"sequential", "object reads", "closing identity check"} {
		t.Run(overlap, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				const repo = "api.github.com/repos/example/action"
				const rateLimit = "api.github.com/rate_limit"
				raw := "raw.githubusercontent.com/example/action/" + sha + "/"
				commit := repo + "/git/commits/" + sha
				rootSHA, alphaSHA, betaSHA := strings.Repeat("d", 40), strings.Repeat("e", 40), strings.Repeat("f", 40)
				root, alpha, beta := repo+"/git/trees/"+rootSHA, repo+"/git/trees/"+alphaSHA, repo+"/git/trees/"+betaSHA
				finalStarted, finishIdentity := make(chan struct{}), make(chan struct{})
				var repositoryReads atomic.Int32
				hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
					switch address := r.URL.Host + r.URL.RequestURI(); address {
					case raw + "alpha/action.yml", raw + "alpha/action.yaml", raw + "beta/action.yml", raw + "beta/action.yaml":
						return respond(r, http.StatusNotFound, rawText, ""), nil
					case rateLimit:
						return respond(r, http.StatusOK, "", fmt.Sprintf(`{"resources":{"core":{"remaining":8,"reset":%d}}}`, time.Now().Add(time.Hour).Unix())), nil
					case repo:
						if overlap == "closing identity check" && repositoryReads.Add(1) == 2 {
							close(finalStarted)
							select {
							case <-finishIdentity:
							case <-r.Context().Done():
								return nil, r.Context().Err()
							}
						}
						return respond(r, http.StatusOK, "", `{"id":42,"full_name":"example/action"}`), nil
					case commit:
						if overlap == "object reads" {
							time.Sleep(time.Second)
						}
						return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, sha, rootSHA)), nil
					case root:
						if overlap == "object reads" {
							time.Sleep(time.Second)
						}
						return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"alpha","type":"tree","mode":"040000","sha":%q},{"path":"beta","type":"tree","mode":"040000","sha":%q}]}`, rootSHA, alphaSHA, betaSHA)), nil
					case alpha, beta:
						treeSHA := strings.TrimPrefix(address, repo+"/git/trees/")
						return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"Dockerfile","type":"blob","mode":"100644"}]}`, treeSHA)), nil
					default:
						t.Errorf("unexpected request %s", r.URL)
						return nil, errors.New("unexpected request")
					}
				}}
				client, err := New(Options{Transport: hosts})
				if err != nil {
					t.Fatal(err)
				}
				ctx, tracker := accounting.TrackRequests(t.Context())
				lookup := func(reference actions.Reference) {
					result, err := client.Lookup(ctx, reference)
					if err != nil || !result.IsDockerfileOnly() || result.Identity().Commit() != sha ||
						result.Identity().RepositoryID() != knownRepositoryID(t, 42) || result.Identity().Directory() != reference.Directory() {
						t.Errorf("%s = %+v, %v", reference.Directory(), result, err)
					}
				}
				first := ref(t, "example/action/alpha@"+sha)
				second := ref(t, "example/action/beta@"+sha)
				if overlap != "sequential" {
					done := make(chan struct{})
					go func() {
						defer close(done)
						lookup(first)
					}()
					if overlap == "closing identity check" {
						select {
						case <-finalStarted:
						case <-done:
							t.Fatal("first lookup exited before the final identity check")
						}
					}
					lookup(second)
					close(finishIdentity)
					<-done
				} else {
					lookup(first)
					lookup(second)
				}
				want := []string{
					raw + "alpha/action.yml", raw + "alpha/action.yaml", raw + "beta/action.yml", raw + "beta/action.yaml",
					rateLimit, repo, repo, repo, repo, commit, root, alpha, beta,
				}
				got := hosts.recorded()
				slices.Sort(want)
				slices.Sort(got)
				if !slices.Equal(got, want) {
					t.Errorf("requests = %v, want %v", got, want)
				}
				quotas := tracker.Statistics().Quotas
				if len(quotas) != 1 || quotas[0].Remaining == nil || *quotas[0].Remaining != 0 {
					t.Errorf("quota = %+v, want exactly eight core requests", quotas)
				}
			})
		})
	}
}

func TestConcurrentDockerfileLookupsShareTreeReadFailure(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		rateLimit bool
		want      availability.Reason
	}{
		{name: "access denied", want: availability.DeniedReason},
		{name: "server rate limit", rateLimit: true, want: availability.LimitReason},
		{name: "transport failure", want: availability.FailedReason},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				const repo = "api.github.com/repos/example/action"
				commit := repo + "/git/commits/" + sha
				root := strings.Repeat("d", 40)
				raw := "raw.githubusercontent.com/example/action/" + sha + "/"
				started, finishRead := make(chan struct{}), make(chan struct{})
				var treeReads atomic.Int32
				failRead := true
				hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
					switch address := r.URL.Host + r.URL.RequestURI(); address {
					case repo:
						return respond(r, http.StatusOK, "", `{"id":42,"full_name":"example/action"}`), nil
					case commit:
						return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, sha, root)), nil
					case repo + "/git/trees/" + root:
						if treeReads.Add(1) == 1 {
							close(started)
							<-finishRead
						}
						if failRead {
							if tc.want == availability.FailedReason {
								return nil, errors.New("tree transfer failed")
							}
							response := respond(r, http.StatusForbidden, "", "")
							if tc.rateLimit {
								response.Header.Set("X-RateLimit-Remaining", "0")
							}
							return response, nil
						}
						return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"Dockerfile","type":"blob","mode":"100644"}]}`, root)), nil
					default:
						if strings.HasPrefix(address, raw) {
							return respond(r, http.StatusNotFound, rawText, ""), nil
						}
						t.Errorf("unexpected request %s", r.URL)
						return nil, errors.New("unexpected request")
					}
				}}
				client, err := New(Options{Transport: hosts})
				if err != nil {
					t.Fatal(err)
				}
				var lookups sync.WaitGroup
				lookup := func(i int) {
					request := ref(t, fmt.Sprintf("example/action/sibling-%d@%s", i, sha))
					result, err := client.Lookup(t.Context(), request)
					if err != nil || result.Reason() != tc.want {
						t.Errorf("sibling %d = %+v, %v, want %s", i, result, err, tc.want)
					}
				}
				for i := range 8 {
					lookups.Go(func() { lookup(i) })
					if i == 0 {
						<-started
					}
				}
				synctest.Wait()
				close(finishRead)
				lookups.Wait()
				sharedTreeReads := int32(1)
				if tc.want == availability.FailedReason {
					sharedTreeReads = 2
				}
				if reads := treeReads.Load(); reads != sharedTreeReads {
					t.Errorf("concurrent tree requests = %d, want %d", reads, sharedTreeReads)
				}
				failRead = false
				result, err := client.Lookup(t.Context(), ref(t, "example/action@"+sha))
				if err != nil || !result.IsDockerfileOnly() || treeReads.Load() != sharedTreeReads+1 {
					t.Errorf("later lookup = %+v, %v, tree requests = %d", result, err, treeReads.Load())
				}
			})
		})
	}
}

func TestSharedDirectoryReadRetriesCallerQuotaRejection(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const repo = "api.github.com/repos/example/action"
		root := strings.Repeat("d", 40)
		firstCtx, firstTracker := accounting.TrackRequests(t.Context())
		secondCtx, secondTracker := accounting.TrackRequests(t.Context())
		hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
			switch r.URL.Host + r.URL.RequestURI() {
			case "api.github.com/rate_limit":
				return respond(r, http.StatusOK, "", fmt.Sprintf(`{"resources":{"core":{"remaining":2,"reset":%d}}}`, time.Now().Add(time.Hour).Unix())), nil
			case repo + "/git/trees/" + root:
				if accounting.RequestTrackerFromContext(r.Context()) != secondTracker {
					t.Error("the tree request used the rejected caller's accounting")
				}
				return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[]}`, root)), nil
			default:
				t.Errorf("unexpected request %s", r.URL)
				return nil, errors.New("unexpected request")
			}
		}}
		client, err := New(Options{Transport: hosts})
		if err != nil {
			t.Fatal(err)
		}
		reference := ref(t, "example/action@"+sha)
		request, err := client.request(firstCtx, "https://"+repo, false)
		if err != nil {
			t.Fatal(err)
		}
		if err := firstTracker.LoadGitHubRateLimits(firstCtx, client.client, request); err != nil {
			t.Fatal(err)
		}
		if err := client.requests.Acquire(t.Context(), concurrentTransfers); err != nil {
			t.Fatal(err)
		}
		id := knownRepositoryID(t, 42)
		var lookups sync.WaitGroup
		lookup := func(ctx context.Context, wantLimit bool) {
			var objects verifiedGitObjects
			defer objects.release()
			entries, missing, err := client.readDirectory(ctx, reference, id, root, 2, &objects)
			if wantLimit {
				if err != nil || missing == nil || missing.Reason() != availability.LimitReason {
					t.Errorf("initiating lookup = %v, %v, %v", entries, missing, err)
				}
			} else if err != nil || missing != nil || entries == nil {
				t.Errorf("joining lookup = %v, %v, %v", entries, missing, err)
			}
		}
		lookups.Go(func() { lookup(firstCtx, true) })
		synctest.Wait()
		lookups.Go(func() { lookup(secondCtx, false) })
		synctest.Wait()
		// The initial batch check succeeded. Reserve the remaining quota while
		// the shared transfer is still queued so only HTTP admission rejects it.
		reservation, err := firstTracker.ReserveQuota(request, 2)
		if err != nil {
			client.requests.Release(concurrentTransfers)
			t.Fatal(err)
		}
		defer reservation.Close()
		client.requests.Release(concurrentTransfers)
		lookups.Wait()
		if got, want := hosts.recorded(), []string{"api.github.com/rate_limit", repo + "/git/trees/" + root}; !slices.Equal(got, want) {
			t.Errorf("requests = %v, want %v", got, want)
		}
		if counts := firstTracker.Statistics().Requests; !slices.ContainsFunc(counts, func(count accounting.RequestCounts) bool {
			return count.QuotaRejections == 1 && count.Attempts == 0
		}) {
			t.Errorf("initiator's admission rejection was lost: %+v", counts)
		}
	})
}

func TestSharedCommitReadFollowsLiveLookups(t *testing.T) {
	t.Parallel()
	for _, lastLeaves := range []bool{false, true} {
		t.Run(fmt.Sprintf("last_waiter_leaves=%t", lastLeaves), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				const repo = "api.github.com/repos/example/action"
				const rateLimit = "api.github.com/rate_limit"
				raw := "raw.githubusercontent.com/example/action/" + sha + "/"
				commit := repo + "/git/commits/" + sha
				root := strings.Repeat("d", 40)
				firstCtx, firstTracker := accounting.TrackRequests(t.Context())
				secondCtx, secondTracker := accounting.TrackRequests(t.Context())
				started, finishRead := make(chan struct{}), make(chan struct{})
				readCanceled := make(chan struct{})
				var commitReads atomic.Int32
				hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
					switch r.URL.Host + r.URL.RequestURI() {
					case raw + "action.yml", raw + "action.yaml":
						return respond(r, http.StatusNotFound, rawText, ""), nil
					case rateLimit:
						return respond(r, http.StatusOK, "", fmt.Sprintf(`{"resources":{"core":{"remaining":100,"reset":%d}}}`, time.Now().Add(time.Hour).Unix())), nil
					case repo:
						return respond(r, http.StatusOK, "", `{"id":42,"full_name":"example/action"}`), nil
					case commit:
						tracker := accounting.RequestTrackerFromContext(r.Context())
						if commitReads.Add(1) == 1 {
							if tracker != firstTracker {
								t.Error("initial commit read lost the initiating caller's tracker")
							}
							close(started)
							select {
							case <-finishRead:
							case <-r.Context().Done():
								close(readCanceled)
								return nil, r.Context().Err()
							}
						} else if tracker != secondTracker {
							t.Error("retried commit read lost the retrying caller's tracker")
						}
						return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, sha, root)), nil
					case repo + "/git/trees/" + root:
						return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"Dockerfile","type":"blob","mode":"100644"}]}`, root)), nil
					default:
						t.Errorf("unexpected request %s", r.URL)
						return nil, errors.New("unexpected request")
					}
				}}
				client, err := New(Options{Transport: hosts})
				if err != nil {
					t.Fatal(err)
				}
				request := ref(t, "example/action@"+sha)
				firstCtx, cancelFirst := context.WithCancel(firstCtx)
				defer cancelFirst()
				waitingCtx, cancelWaiter := context.WithCancel(secondCtx)
				defer cancelWaiter()
				firstDone, secondDone := make(chan error, 1), make(chan error, 1)
				go func() {
					_, err := client.Lookup(firstCtx, request)
					firstDone <- err
				}()
				<-started
				lookupSecond := func(ctx context.Context, wantCanceled bool) {
					result, err := client.Lookup(ctx, request)
					if wantCanceled {
						if !errors.Is(err, context.Canceled) {
							secondDone <- fmt.Errorf("last caller returned %w, want cancellation", err)
							return
						}
					} else if err != nil || !result.IsDockerfileOnly() || result.Identity().RepositoryID() != knownRepositoryID(t, 42) {
						secondDone <- fmt.Errorf("second lookup = %+v, %w", result, err)
						return
					}
					secondDone <- nil
				}
				go lookupSecond(waitingCtx, lastLeaves)
				synctest.Wait()
				cancelFirst()
				if err := <-firstDone; !errors.Is(err, context.Canceled) {
					t.Errorf("first lookup = %v, want cancellation", err)
				}
				synctest.Wait()
				select {
				case <-readCanceled:
					t.Error("first caller canceled a read still needed by the second caller")
				default:
				}
				wantReads := int32(1)
				if lastLeaves {
					cancelWaiter()
					if err := <-secondDone; err != nil {
						t.Error(err)
					}
					select {
					case <-readCanceled:
					default:
						t.Error("the last caller left an active commit read")
					}
					wantReads = 2
					lookupSecond(secondCtx, false)
				}
				close(finishRead)
				if err := <-secondDone; err != nil {
					t.Error(err)
				}
				if reads := commitReads.Load(); reads != wantReads {
					t.Errorf("commit reads = %d, want %d", reads, wantReads)
				}
			})
		})
	}
}

func TestDeepDockerfileWalkBoundsTreeLeasesAndPublishes(t *testing.T) {
	t.Parallel()
	const repo = "api.github.com/repos/example/action"
	commit := repo + "/git/commits/" + sha
	// Use a literal fixture size and require more reads than can be retained.
	const depth = 70
	directory := strings.TrimSuffix(strings.Repeat("nested/", depth), "/")
	raw := "raw.githubusercontent.com/example/action/" + sha + "/" + directory + "/"
	treeIDs := make([]string, depth+1)
	treeResponses := make(map[string]string, len(treeIDs))
	for i := range treeIDs {
		treeIDs[i] = fmt.Sprintf("%040x", i+1)
	}
	for i, tree := range treeIDs {
		entry := `{"path":"Dockerfile","type":"blob","mode":"100644"}`
		if i+1 < len(treeIDs) {
			entry = fmt.Sprintf(`{"path":"nested","type":"tree","mode":"040000","sha":%q}`, treeIDs[i+1])
		}
		treeResponses[repo+"/git/trees/"+tree] = fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[%s]}`, tree, entry)
	}
	var client *GitHub
	repoReads, treeReads, peakPending := 0, 0, 0
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		address := r.URL.Host + r.URL.RequestURI()
		switch address {
		case raw + "action.yml", raw + "action.yaml":
			return respond(r, http.StatusNotFound, rawText, ""), nil
		case commit:
			return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, sha, treeIDs[0])), nil
		case repo:
			repoReads++
			if repoReads == 2 {
				trees := &client.immutable.trees
				trees.mu.Lock()
				pending, known := len(trees.pending), len(trees.known)
				trees.mu.Unlock()
				if pending != maxRetainedGitObjects || known != 0 {
					t.Errorf("at closing check: %d pending trees, %d published, want %d pending and zero published", pending, known, maxRetainedGitObjects)
				}
			}
			return respond(r, http.StatusOK, "", `{"id":42,"full_name":"example/action"}`), nil
		}
		if body, ok := treeResponses[address]; ok {
			treeReads++
			trees := &client.immutable.trees
			trees.mu.Lock()
			peakPending = max(peakPending, len(trees.pending))
			trees.mu.Unlock()
			return respond(r, http.StatusOK, "", body), nil
		}
		t.Errorf("unexpected request %s", r.URL)
		return nil, errors.New("unexpected request")
	}}
	var err error
	client, err = New(Options{Transport: hosts})
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.Lookup(t.Context(), ref(t, "example/action/"+directory+"@"+sha))
	if err != nil || !result.IsDockerfileOnly() || result.Identity().Directory() != directory ||
		result.Identity().RepositoryID() != knownRepositoryID(t, 42) || treeReads != len(treeIDs) || repoReads != 2 {
		t.Errorf("deep lookup = %+v, %v, %d tree reads, %d identity checks", result, err, treeReads, repoReads)
	}
	if peakPending != maxRetainedGitObjects+1 {
		t.Errorf("peak pending trees = %d, want the retained prefix plus one active read", peakPending)
	}
	trees := &client.immutable.trees
	id := knownRepositoryID(t, 42)
	trees.mu.Lock()
	defer trees.mu.Unlock()
	if len(trees.pending) != 0 || len(trees.known) != maxRetainedGitObjects ||
		trees.known[gitObjectKey{id, treeIDs[0]}] == nil || trees.known[gitObjectKey{id, treeIDs[depth]}] != nil {
		t.Errorf("after publication: %d pending trees, %d published, want a bounded prefix", len(trees.pending), len(trees.known))
	}
}

func TestConcurrentDockerfileWalksShareTreeRetentionLimit(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		type walk struct {
			ref       actions.Reference
			id        uint64
			started   chan struct{}
			repoReads int
		}
		closing := make(chan struct{})
		repositories := make(map[string]*walk)
		objects := make(map[string]string)
		var client *GitHub
		makeWalk := func(name string, id uint64, depth int, holdClosing bool) *walk {
			repository := "example/" + name
			repoPath := "/repos/" + repository
			directory := strings.TrimSuffix(strings.Repeat("nested/", depth), "/")
			w := &walk{ref: ref(t, repository+"/"+directory+"@"+sha), id: id}
			if holdClosing {
				w.started = make(chan struct{})
			}
			repositories[repoPath] = w
			treeSHA := func(i int) string { return fmt.Sprintf("%038x%02x", id, i) }
			objects[repoPath+"/git/commits/"+sha] = fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, sha, treeSHA(0))
			for i := 0; i <= depth; i++ {
				entry := `{"path":"Dockerfile","type":"blob","mode":"100644"}`
				if i < depth {
					entry = fmt.Sprintf(`{"path":"nested","type":"tree","mode":"040000","sha":%q}`, treeSHA(i+1))
				}
				objects[repoPath+"/git/trees/"+treeSHA(i)] = fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[%s]}`, treeSHA(i), entry)
			}
			return w
		}
		warm := makeWalk("warm", 41, 15, false)
		first := makeWalk("first", 42, 40, true)
		second := makeWalk("second", 43, 40, true)
		// During a walk, completed pending entries and remembered entries have
		// distinct keys. Current transfers do not count as retained maps.
		checkRetained := func() (int, int) {
			trees := &client.immutable.trees
			trees.mu.Lock()
			defer trees.mu.Unlock()
			pending := 0
			for key, entry := range trees.pending {
				if entry.complete {
					if _, published := trees.known[key]; !published {
						pending++
					}
				}
			}
			return len(trees.known), pending
		}
		hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
			switch {
			case r.URL.Host == "raw.githubusercontent.com":
				return respond(r, http.StatusNotFound, rawText, ""), nil
			case repositories[r.URL.Path] != nil:
				w := repositories[r.URL.Path]
				w.repoReads++
				if w.repoReads == 2 && w.started != nil {
					close(w.started)
					select {
					case <-closing:
					case <-r.Context().Done():
						return nil, r.Context().Err()
					}
				}
				return respond(r, http.StatusOK, "", fmt.Sprintf(`{"id":%d,"full_name":%q}`, w.id, w.ref.Repository())), nil
			case objects[r.URL.Path] != "":
				known, pending := checkRetained()
				if known+pending > maxRetainedGitObjects {
					t.Errorf("while reading %s: %d known and %d pending trees exceed retention limit", r.URL.Path, known, pending)
				}
				return respond(r, http.StatusOK, "", objects[r.URL.Path]), nil
			default:
				t.Errorf("unexpected request %s", r.URL)
				return nil, errors.New("unexpected request")
			}
		}}
		var err error
		client, err = New(Options{Transport: hosts})
		if err != nil {
			t.Fatal(err)
		}
		lookup := func(w *walk) {
			result, err := client.Lookup(t.Context(), w.ref)
			if err != nil || !result.IsDockerfileOnly() || result.Identity().RepositoryID() != knownRepositoryID(t, w.id) || w.repoReads != 2 {
				t.Errorf("%s = %+v, %v with %d identity checks", w.ref.Repository(), result, err, w.repoReads)
			}
		}
		lookup(warm)
		if known, pending := checkRetained(); known != 16 || pending != 0 {
			t.Fatalf("warm lookup retained %d known and %d pending trees", known, pending)
		}
		var lookups sync.WaitGroup
		for _, w := range []*walk{first, second} {
			done := make(chan struct{})
			lookups.Go(func() {
				defer close(done)
				lookup(w)
			})
			select {
			case <-w.started:
			case <-done:
				close(closing)
				lookups.Wait()
				t.Fatalf("%s exited before the closing identity check", w.ref.Repository())
			}
		}
		if known, pending := checkRetained(); known+pending != maxRetainedGitObjects {
			t.Errorf("overlapping closing checks retained %d known and %d pending trees, want %d total", known, pending, maxRetainedGitObjects)
		}
		close(closing)
		lookups.Wait()
		if known, pending := checkRetained(); known != maxRetainedGitObjects || pending != 0 {
			t.Errorf("after publication retained %d known and %d pending trees", known, pending)
		}
		if want := 3*2 + 3 + 16 + 2*41; hosts.count("api.github.com") != want {
			t.Errorf("REST request count = %d, want %d", hosts.count("api.github.com"), want)
		}
	})
}

func TestFullTreeRetentionStillDeliversToCurrentWaiters(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var trees immutableReads[map[string]directoryEntry]
		var held verifiedGitObjects
		defer held.release()
		id := knownRepositoryID(t, 42)
		fetch := func(context.Context, chan<- struct{}) immutableReadResult[map[string]directoryEntry] {
			return immutableReadResult[map[string]directoryEntry]{value: map[string]directoryEntry{"Dockerfile": {Mode: "100644"}}, verified: true}
		}
		for i := range maxRetainedGitObjects {
			_, lease := trees.read(t.Context(), gitObjectKey{id, fmt.Sprintf("%040x", i+1)}, fetch)
			if lease == nil {
				t.Fatal("retention filled before the limit")
			}
			held.trees = append(held.trees, lease)
		}
		started, finishRead := make(chan struct{}), make(chan struct{})
		var requests atomic.Int32
		read := func() {
			result, lease := trees.read(t.Context(), gitObjectKey{id, sha}, func(ctx context.Context, transferReady chan<- struct{}) immutableReadResult[map[string]directoryEntry] {
				if requests.Add(1) == 1 {
					close(started)
					<-finishRead
				}
				return fetch(ctx, transferReady)
			})
			defer lease.release()
			if result.err != nil || !result.verified || result.value["Dockerfile"].Mode != "100644" || lease != nil {
				t.Errorf("overflow result = %+v, retained = %t", result, lease != nil)
			}
		}
		var lookups sync.WaitGroup
		lookups.Go(read)
		<-started
		lookups.Go(read)
		synctest.Wait()
		close(finishRead)
		lookups.Wait()
		if got := requests.Load(); got != 1 {
			t.Errorf("current waiters started %d reads, want 1", got)
		}
		read()
		if got := requests.Load(); got != 2 {
			t.Errorf("after a later read, got %d reads, want 2", got)
		}
	})
}

func TestImmutableDockerfileReadsRespectRepositoryIdentityAndAnalysis(t *testing.T) {
	t.Parallel()
	const repo = "api.github.com/repos/example/action"
	const git = "github.com/example/action.git/info/refs?service=git-upload-pack"
	rootSHA := strings.Repeat("d", 40)
	commit, tree := repo+"/git/commits/"+sha, repo+"/git/trees/"+rootSHA
	raw := "raw.githubusercontent.com/example/action/" + sha + "/"
	id := uint64(42)
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host + r.URL.RequestURI() {
		case raw + "action.yml", raw + "action.yaml", git:
			return respond(r, http.StatusNotFound, rawText, ""), nil
		case repo:
			return respond(r, http.StatusOK, "", fmt.Sprintf(`{"id":%d,"full_name":"example/action"}`, id)), nil
		case commit:
			return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, sha, rootSHA)), nil
		case tree:
			return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"Dockerfile","type":"blob","mode":"100644"}]}`, rootSHA)), nil
		default:
			t.Errorf("unexpected request %s", r.URL)
			return nil, errors.New("unexpected request")
		}
	}}
	client, err := New(Options{Transport: hosts})
	if err != nil {
		t.Fatal(err)
	}
	spec := ref(t, "example/action@"+sha)
	var provider actions.Provider = client
	for _, scenario := range []string{"original repository", "same-name replacement", "new analysis"} {
		switch scenario {
		case "same-name replacement":
			id = 43
		case "new analysis":
			provider = client.WithResolver(&listingResolver{})
		}
		before := len(hosts.recorded())
		result, err := provider.Lookup(t.Context(), spec)
		if scenario == "same-name replacement" {
			requests := hosts.recorded()[before:]
			if err != nil || result.Reason() != availability.FailedReason || !slices.Equal(requests, []string{raw + "action.yml", raw + "action.yaml", repo}) {
				t.Errorf("%s: manifest = %+v, %v, requests = %v", scenario, result, err, requests)
			}
			continue
		}
		if err != nil || !result.IsDockerfileOnly() || result.Identity().RepositoryID() != knownRepositoryID(t, id) {
			t.Errorf("%s: manifest = %+v, %v", scenario, result, err)
		}
		if requests := hosts.recorded()[before:]; !matchesPinnedProbeRequests(requests, []string{raw + "action.yml", raw + "action.yaml"}, []string{repo, commit}, []string{tree, repo}, false, false) {
			t.Errorf("%s: requests = %v", scenario, requests)
		}
	}
}

func TestInvalidImmutableReadsDoNotPoisonLaterEvidence(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		failure    string
		wantReason availability.Reason
		firstTrees int
	}{
		{failure: "wrong commit SHA", wantReason: availability.FailedReason},
		{failure: "wrong tree SHA", wantReason: availability.InaccessibleReason, firstTrees: 1},
		{failure: "failed tree read", wantReason: availability.DeniedReason, firstTrees: 1},
		{failure: "repository changed after tree read", wantReason: availability.FailedReason, firstTrees: 1},
	} {
		t.Run(tc.failure, func(t *testing.T) {
			t.Parallel()
			const repo = "api.github.com/repos/example/action"
			rootSHA := strings.Repeat("d", 40)
			commit, tree := repo+"/git/commits/"+sha, repo+"/git/trees/"+rootSHA
			raw := "raw.githubusercontent.com/example/action/" + sha + "/"
			first := true
			repoReads, commitReads, treeReads := 0, 0, 0
			hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
				switch r.URL.Host + r.URL.RequestURI() {
				case raw + "action.yml", raw + "action.yaml":
					return respond(r, http.StatusNotFound, rawText, ""), nil
				case repo:
					repoReads++
					id := 42
					if first && tc.failure == "repository changed after tree read" && repoReads == 2 {
						id = 43
					}
					return respond(r, http.StatusOK, "", fmt.Sprintf(`{"id":%d,"full_name":"example/action"}`, id)), nil
				case commit:
					commitReads++
					id := sha
					if first && tc.failure == "wrong commit SHA" {
						id = branchTip
					}
					return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, id, rootSHA)), nil
				case tree:
					treeReads++
					id := rootSHA
					if first {
						switch tc.failure {
						case "wrong tree SHA":
							id = branchTip
						case "failed tree read":
							return respond(r, http.StatusForbidden, "", ""), nil
						}
					}
					return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"Dockerfile","type":"blob","mode":"100644"}]}`, id)), nil
				default:
					t.Errorf("unexpected request %s", r.URL)
					return nil, errors.New("unexpected request")
				}
			}}
			client, err := New(Options{Transport: hosts})
			if err != nil {
				t.Fatal(err)
			}
			spec := ref(t, "example/action@"+sha)
			result, err := client.Lookup(t.Context(), spec)
			if err != nil || result.IsDockerfileOnly() || result.Reason() != tc.wantReason || commitReads != 1 || treeReads != tc.firstTrees {
				t.Errorf("first lookup = %+v, %v, requests = %v", result, err, hosts.recorded())
			}
			first = false
			result, err = client.Lookup(t.Context(), spec)
			if tc.failure == "repository changed after tree read" {
				if err != nil || result.Reason() != availability.FailedReason || repoReads != 2 || commitReads != 1 || treeReads != 1 {
					t.Errorf("replacement was reused: %+v, %v, requests = %v", result, err, hosts.recorded())
				}
				return
			}
			if err != nil || !result.IsDockerfileOnly() || result.Identity().RepositoryID() != knownRepositoryID(t, 42) ||
				commitReads != 2 || treeReads != tc.firstTrees+1 {
				t.Errorf("second lookup = %+v, %v, requests = %v", result, err, hosts.recorded())
			}
		})
	}
}
