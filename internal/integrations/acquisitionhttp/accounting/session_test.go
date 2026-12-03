package accounting

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"actionlint.kjanat.dev/v2/internal/integrations/network"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func response(status int, headers http.Header, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: headers, Body: io.NopCloser(strings.NewReader(body))}
}

func request(t *testing.T, ctx context.Context, path, token string) *http.Request {
	t.Helper()
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com"+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	return r
}

func quota(remaining int, reset time.Time, resource string) http.Header {
	return http.Header{"X-Ratelimit-Remaining": {strconv.Itoa(remaining)}, "X-Ratelimit-Reset": {strconv.FormatInt(reset.Unix(), 10)}, "X-Ratelimit-Resource": {resource}}
}

func TestTransportCountsNestedRequestsOnceAndRedacts(t *testing.T) {
	t.Parallel()
	ctx, s := TrackRequests(t.Context())
	base := roundTripFunc(func(*http.Request) (*http.Response, error) {
		return response(200, quota(8, time.Now().Add(time.Hour), "core"), ""), nil
	})
	transport := TrackHTTPRequests(TrackHTTPRequests(base))
	r := request(t, ctx, "/repos/private-secret?token=query-secret", "credential-secret")
	got, err := transport.RoundTrip(r)
	if err != nil {
		t.Fatal(err)
	}
	got.Body.Close()
	report := s.Statistics()
	if len(report.Requests) != 1 || report.Requests[0].Attempts != 1 || report.Requests[0].Credentials != CredentialsProvided || report.Requests[0].RequestKind != REST {
		t.Fatalf("%+v", report)
	}
	encoded, err := json.Marshal(report)
	if err != nil || strings.Contains(string(encoded), "secret") {
		t.Fatalf("unsafe report: %s %v", encoded, err)
	}
	*report.Quotas[0].Remaining = 999
	report.Requests[0].Attempts = 999
	if fresh := s.Statistics(); *fresh.Quotas[0].Remaining != 8 || fresh.Requests[0].Attempts != 1 {
		t.Fatal("snapshot aliases session storage")
	}
}

func TestReservationsProtectDependenciesAtomically(t *testing.T) {
	t.Parallel()
	ctx, s := TrackRequests(t.Context())
	reset := time.Now().Add(time.Hour)
	calls := 0
	transport := TrackHTTPRequests(roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return response(200, quota(3, reset, "core"), ""), nil
		}
		return response(200, http.Header{}, ""), nil
	}))
	r := request(t, ctx, "/repos/example/action", "token")
	got, err := transport.RoundTrip(r)
	if err != nil {
		t.Fatal(err)
	}
	got.Body.Close()
	reservation, err := s.ReserveQuota(r, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer reservation.Close()
	if err := s.CheckBatchQuota(request(t, reservation.Context(ctx), "/repos/required/action", "token"), 2); err != nil {
		t.Fatalf("reservation owner could not plan its batch: %v", err)
	}
	if err := s.CheckBatchQuota(r, 2); !errors.Is(err, ErrBudget) {
		t.Fatalf("unreserved batch could spend protected quota: %v", err)
	}
	optional := request(t, WithRequestOptions(ctx, RequestOptions{Purpose: "metadata", Priority: Enrichment, QuotaCost: 2}), "/repos/example/action", "token")
	got, err = transport.RoundTrip(optional)
	if got != nil {
		got.Body.Close()
	}
	if !errors.Is(err, ErrBudget) {
		t.Fatalf("optional spent reserved quota: %v", err)
	}
	optional = request(t, WithRequestOptions(ctx, RequestOptions{Purpose: "metadata", Priority: Enrichment}), "/repos/example/action", "token")
	got, err = transport.RoundTrip(optional)
	if err != nil {
		t.Fatal(err)
	}
	got.Body.Close()
	for range 2 {
		got, err = transport.RoundTrip(request(t, reservation.Context(ctx), "/repos/required/action", "token"))
		if err != nil {
			t.Fatal(err)
		}
		got.Body.Close()
	}
	reservation.Close()
	if calls != 4 || *s.Statistics().Quotas[0].Remaining != 0 || s.Statistics().Quotas[0].Reserved != 0 {
		t.Fatalf("calls=%d report=%+v", calls, s.Statistics())
	}
}

func TestQuotaHeadroomProtectsPrimaryWorkAlongsideReservations(t *testing.T) {
	t.Parallel()
	ctx, tracker := TrackRequests(t.Context())
	requests := 0
	transport := TrackHTTPRequests(roundTripFunc(func(*http.Request) (*http.Response, error) {
		requests++
		if requests == 1 {
			return response(http.StatusOK, quota(5, time.Now().Add(time.Hour), "core"), ""), nil
		}
		return response(http.StatusOK, http.Header{}, ""), nil
	}))
	send := func(r *http.Request) error {
		got, err := transport.RoundTrip(r)
		if got != nil {
			got.Body.Close()
		}
		return err
	}
	primary := request(t, ctx, "/repos/example/action", "token")
	optional := request(t, WithQuotaHeadroom(ctx, 2), "/repos/example/action/git/commits/optional", "token")
	if err := send(optional); !errors.Is(err, ErrQuotaHeadroom) || requests != 0 {
		t.Fatalf("optional request with unknown quota: requests=%d error=%v", requests, err)
	}
	if err := send(primary); err != nil {
		t.Fatal(err)
	}
	reservation, err := tracker.ReserveQuota(primary, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer reservation.Close()
	if err := tracker.CheckBatchQuota(optional, 2); !errors.Is(err, ErrQuotaHeadroom) {
		t.Fatalf("optional batch with reserved quota: %v", err)
	}
	if err := tracker.CheckBatchQuota(optional, 1); err != nil {
		t.Fatalf("single optional request should fit: %v", err)
	}
	if err := send(optional); err != nil {
		t.Fatal(err)
	}
	if err := send(optional); !errors.Is(err, ErrQuotaHeadroom) {
		t.Fatalf("second optional request spent protected quota: %v", err)
	}
	for range 2 {
		if err := send(primary); err != nil {
			t.Fatalf("primary request lost quota: %v", err)
		}
	}
	snapshot := tracker.Statistics().Quotas
	if requests != 4 || len(snapshot) != 1 || snapshot[0].Remaining == nil || *snapshot[0].Remaining != 2 || snapshot[0].Reserved != 2 {
		t.Fatalf("requests=%d quota=%+v", requests, snapshot)
	}
}

func TestQuotaPoolsAndSecondaryBackoff(t *testing.T) {
	t.Parallel()
	ctx, _ := TrackRequests(t.Context())
	reset := time.Now().Add(time.Hour)
	transport := TrackHTTPRequests(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/graphql":
			return response(200, quota(0, reset, "graphql"), "{}"), nil
		case "/blocked":
			h := http.Header{"Retry-After": {"120"}}
			return response(429, h, ""), nil
		case "/denied":
			return response(403, http.Header{}, ""), nil
		default:
			return response(200, quota(5, reset, "core"), ""), nil
		}
	}))
	for _, path := range []string{"/graphql", "/repos/example/action", "/denied", "/repos/example/action"} {
		got, err := transport.RoundTrip(request(t, ctx, path, "a"))
		if err != nil {
			t.Fatal(err)
		}
		got.Body.Close()
	}
	got, err := transport.RoundTrip(request(t, ctx, "/graphql", "a"))
	if got != nil {
		got.Body.Close()
	}
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("GraphQL exhausted: %v", err)
	}
	got, err = transport.RoundTrip(request(t, ctx, "/blocked", "a"))
	if err != nil {
		t.Fatal(err)
	}
	got.Body.Close()
	got, err = transport.RoundTrip(request(t, ctx, "/repos/example/action", "a"))
	if got != nil {
		got.Body.Close()
	}
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("secondary limit ignored: %v", err)
	}
	got, err = transport.RoundTrip(request(t, ctx, "/repos/example/action", "b"))
	if err != nil {
		t.Fatal(err)
	}
	got.Body.Close()
}

func TestConcurrentAdmissionDoesNotOverspend(t *testing.T) {
	t.Parallel()
	ctx, s := TrackRequests(t.Context())
	r := request(t, ctx, "/repos/example/action", "")
	_, key, _ := requestKeys(r)
	s.budgets[key] = budget{remaining: 1, known: true, reset: time.Now().Add(time.Hour)}
	var calls atomic.Int32
	transport := TrackHTTPRequests(roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return response(200, http.Header{}, ""), nil
	}))
	var group sync.WaitGroup
	for range 20 {
		group.Go(func() {
			got, err := transport.RoundTrip(r)
			if err == nil {
				got.Body.Close()
			} else if !errors.Is(err, ErrRateLimited) {
				t.Errorf("unexpected admission error: %v", err)
			}
		})
	}
	group.Wait()
	if calls.Load() != 1 {
		t.Fatalf("sent %d requests for one available unit", calls.Load())
	}
}

func TestPreflightCoalescesAndRefreshesAfterReset(t *testing.T) {
	t.Parallel()
	ctx, s := TrackRequests(t.Context())
	now := time.Now()
	s.now = func() time.Time { return now }
	calls := 0
	client := &http.Client{Transport: TrackHTTPRequests(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/rate_limit" {
			t.Fatal("wrong probe endpoint")
		}
		return response(200, http.Header{}, fmt.Sprintf(`{"resources":{"core":{"remaining":7,"reset":%d},"graphql":{"remaining":20,"reset":%d}}}`, now.Add(time.Hour).Unix(), now.Add(time.Hour).Unix())), nil
	}))}
	r := request(t, ctx, "/repos/example/action", "a")
	for range 2 {
		if err := s.LoadGitHubRateLimits(ctx, client, r); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 || len(s.Statistics().Quotas) != 2 {
		t.Fatalf("calls=%d report=%+v", calls, s.Statistics())
	}
	if err := s.CheckBatchQuota(r, 8); !errors.Is(err, ErrBudget) {
		t.Fatalf("oversized batch: %v", err)
	}
	now = now.Add(2 * time.Hour)
	if err := s.LoadGitHubRateLimits(ctx, client, r); err != nil || calls != 2 {
		t.Fatalf("probe did not refresh: %v calls=%d", err, calls)
	}
}

func TestConcurrentPreflightSharesOneRequest(t *testing.T) {
	t.Parallel()
	ctx, s := TrackRequests(t.Context())
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	reset := time.Now().Add(time.Hour)
	client := &http.Client{Transport: TrackHTTPRequests(roundTripFunc(func(*http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-release
		return response(http.StatusOK, quota(20, reset, "core"), "{}"), nil
	}))}
	r := request(t, ctx, "/repos/example/action", "token")
	var workers sync.WaitGroup
	run := func() {
		if err := s.LoadGitHubRateLimits(ctx, client, r); err != nil {
			t.Error(err)
		}
	}
	workers.Go(run)
	<-started
	for range 20 {
		workers.Go(run)
	}
	close(release)
	workers.Wait()
	if calls.Load() != 1 {
		t.Fatalf("sent %d quota requests for one credential scope", calls.Load())
	}
}

func TestPreflightWaitIsOutsideLookupBudget(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, s := TrackRequests(t.Context())
		reset := time.Now().Add(time.Hour)
		client := &http.Client{Transport: TrackHTTPRequests(roundTripFunc(func(*http.Request) (*http.Response, error) {
			time.Sleep(10 * time.Second)
			return response(http.StatusOK, quota(20, reset, "core"), "{}"), nil
		}))}
		probing := make(chan error, 1)
		go func() {
			probing <- s.LoadGitHubRateLimits(ctx, client, request(t, ctx, "/repos/example/action", "token"))
		}()
		synctest.Wait()
		budgeted, stop := network.StartLookupBudget(ctx, time.Second)
		defer stop()
		err := s.LoadGitHubRateLimits(budgeted, client, request(t, budgeted, "/repos/example/action", "token"))
		if probeErr := <-probing; err != nil || probeErr != nil || budgeted.Err() != nil {
			t.Fatalf("waiter=%v probe=%v budget=%v", err, probeErr, context.Cause(budgeted))
		}
	})
}

func TestOlderQuotaResponsesCannotRestoreSpentUnits(t *testing.T) {
	t.Parallel()
	ctx, s := TrackRequests(t.Context())
	now := time.Now().Truncate(time.Second)
	s.now = func() time.Time { return now }
	reset := now.Add(time.Hour)
	remaining := 3
	transport := TrackHTTPRequests(roundTripFunc(func(*http.Request) (*http.Response, error) {
		return response(http.StatusOK, quota(remaining, reset, "core"), ""), nil
	}))
	r := request(t, ctx, "/repos/example/action", "token")
	for _, observed := range []int{3, 1, 8} {
		remaining = observed
		got, err := transport.RoundTrip(r)
		if err != nil {
			t.Fatal(err)
		}
		got.Body.Close()
	}
	if got := *s.Statistics().Quotas[0].Remaining; got != 0 {
		t.Fatalf("stale response restored quota: %d", got)
	}
	now = reset.Add(time.Second)
	reset = now.Add(time.Hour)
	remaining = 10
	got, err := transport.RoundTrip(r)
	if err != nil {
		t.Fatal(err)
	}
	got.Body.Close()
	if current := *s.Statistics().Quotas[0].Remaining; current != 10 {
		t.Fatalf("new quota window was not accepted: %d", current)
	}
}

func TestResolverCoverageIsNotInvented(t *testing.T) {
	t.Parallel()
	ctx, s := TrackRequests(t.Context())
	RecordResolverCall(ctx, nil, false)
	RecordResolverCall(ctx, nil, true)
	RecordResolverCall(ctx, &RequestReport{AllRequestsReported: true, Requests: []RequestCounts{{Host: "github.com", RequestKind: "git", Credentials: "unknown", Attempts: 2}}}, false)
	RecordResolverCall(ctx, &RequestReport{AllRequestsReported: true, Requests: []RequestCounts{{Host: "https://token@host/private?secret", RequestKind: "rest", Credentials: "provided", Attempts: 2}}}, false)
	var attempts, opaque, cached, lookups uint64
	for _, group := range s.Statistics().Requests {
		attempts += group.Attempts
		opaque += group.UnreportedResolverCalls
		cached += group.CacheHits
		lookups += group.ResolverCalls
	}
	if attempts != 2 || opaque != 2 || cached != 1 || lookups != 4 {
		t.Fatalf("attempts=%d opaque=%d cache=%d lookups=%d", attempts, opaque, cached, lookups)
	}
}

func TestCacheLookupsCountHitsAndMissesWithoutRequests(t *testing.T) {
	t.Parallel()
	RecordCacheLookup(t.Context(), "repository-metadata", true)
	ctx, tracker := TrackRequests(t.Context())
	ctx = WithRequestOptions(ctx, RequestOptions{Priority: Enrichment})
	for _, hit := range []bool{true, true, false} {
		RecordCacheLookup(ctx, "repository-metadata", hit)
	}
	stats := tracker.Statistics()
	if len(stats.Requests) != 1 {
		t.Fatalf("groups = %+v, want one cache group", stats.Requests)
	}
	group := stats.Requests[0]
	if group.RequestKind != Cache || group.Purpose != "repository-metadata" || group.Priority != Enrichment {
		t.Fatalf("group = %+v, want an enrichment cache group for repository-metadata", group)
	}
	if group.CacheHits != 2 || group.CacheMisses != 1 || group.Attempts != 0 {
		t.Fatalf("hits=%d misses=%d attempts=%d, want 2, 1 and 0", group.CacheHits, group.CacheMisses, group.Attempts)
	}
}

func TestRequestKeysUseCanonicalAuthority(t *testing.T) {
	t.Parallel()
	ctx, s := TrackRequests(t.Context())
	transport := TrackHTTPRequests(roundTripFunc(func(*http.Request) (*http.Response, error) {
		return response(200, http.Header{}, ""), nil
	}))
	for _, address := range []string{
		"https://example.test/a", "https://EXAMPLE.test:443/b", "https://example.test:0443/c",
		"https://user@example.test/d", "https://Under_Score.example/e",
	} {
		r, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := transport.RoundTrip(r)
		if err != nil {
			t.Fatal(err)
		}
		got.Body.Close()
	}
	hosts := map[string]uint64{}
	for _, counts := range s.Statistics().Requests {
		hosts[counts.Host] += counts.Attempts
	}
	if len(hosts) != 2 || hosts["example.test"] != 4 || hosts["under_score.example"] != 1 {
		t.Fatalf("request hosts = %v, want 4 attempts for example.test and 1 for under_score.example", hosts)
	}
}

func TestPreflightRetriesAfterCanceledInitiator(t *testing.T) {
	t.Parallel()
	for _, waiting := range []bool{false, true} {
		t.Run(fmt.Sprintf("waiting=%t", waiting), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				ctx, tracker := TrackRequests(t.Context())
				first, cancel := context.WithCancel(ctx)
				defer cancel()
				firstStarted := make(chan struct{})
				var calls atomic.Int32
				client := &http.Client{Transport: TrackHTTPRequests(roundTripFunc(func(r *http.Request) (*http.Response, error) {
					if calls.Add(1) == 1 {
						close(firstStarted)
						<-r.Context().Done()
						return nil, r.Context().Err()
					}
					return response(http.StatusOK, quota(20, time.Now().Add(time.Hour), "core"), "{}"), nil
				}))}
				firstDone := make(chan error, 1)
				go func() {
					firstDone <- tracker.LoadGitHubRateLimits(first, client, request(t, first, "/repos/example/action", "token"))
				}()
				<-firstStarted

				budgeted, stop := network.StartLookupBudget(ctx, time.Second)
				defer stop()
				secondRequest := request(t, budgeted, "/repos/example/other", "token")
				secondDone := make(chan error, 1)
				runSecond := func() { secondDone <- tracker.LoadGitHubRateLimits(budgeted, client, secondRequest) }
				if waiting {
					go runSecond()
					synctest.Wait()
					time.Sleep(10 * time.Second)
					if calls.Load() != 1 || budgeted.Err() != nil {
						t.Fatalf("waiting lookup started a duplicate probe or spent its budget: calls=%d err=%v", calls.Load(), budgeted.Err())
					}
				}

				cancel()
				if err := <-firstDone; !errors.Is(err, context.Canceled) {
					t.Fatalf("first preflight returned %v", err)
				}
				if !waiting {
					runSecond()
				}
				if err := <-secondDone; err != nil || calls.Load() != 2 {
					t.Fatalf("second preflight returned %v with %d calls", err, calls.Load())
				}
				if err := tracker.CheckBatchQuota(secondRequest, 21); !errors.Is(err, ErrBudget) {
					t.Fatalf("second preflight failed to establish quota: %v", err)
				}
			})
		})
	}
}

func TestPreflightSharesHTTPTimeoutWithLiveWaiters(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, tracker := TrackRequests(t.Context())
		started := make(chan struct{})
		var calls atomic.Int32
		client := &http.Client{Timeout: time.Second, Transport: TrackHTTPRequests(roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if calls.Add(1) == 1 {
				close(started)
			}
			<-r.Context().Done()
			return nil, r.Context().Err()
		}))}
		req := request(t, ctx, "/repos/example/action", "token")
		var users sync.WaitGroup
		acquire := func() {
			if err := tracker.LoadGitHubRateLimits(ctx, client, req); err != nil {
				t.Errorf("live lookup got preflight error %v", err)
			}
		}
		users.Go(acquire)
		<-started
		for range 8 {
			users.Go(acquire)
		}
		synctest.Wait()
		time.Sleep(2 * time.Second)
		users.Wait()
		acquire()
		if ctx.Err() != nil || calls.Load() != 1 || len(tracker.Statistics().Quotas) != 0 {
			t.Fatalf("shared timeout = %d requests, caller error=%v, quotas=%v", calls.Load(), ctx.Err(), tracker.Statistics().Quotas)
		}
	})
}
