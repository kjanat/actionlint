package accounting

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"actionlint.kjanat.dev/v2/internal/integrations/network"
)

// LoadGitHubRateLimits leaves the quota unknown when the quota endpoint is
// unavailable, and callers must already have selected online access.
func (s *RequestTracker) LoadGitHubRateLimits(ctx context.Context, client *http.Client, request *http.Request) error {
	if err := validRequest(request); err != nil {
		return err
	}
	if !strings.EqualFold(request.URL.Host, "api.github.com") || request.URL.Scheme != "https" {
		return nil
	}
	_, key, _ := requestKeys(request)
	load, err := s.acquireRateLimitLoad(ctx, key)
	if load == nil {
		return err
	}
	interrupted := false
	defer func() {
		s.mu.Lock()
		if interrupted || ctx.Err() != nil {
			delete(s.rateLimitLoads, key.credentialKey)
		}
		close(load.done)
		s.mu.Unlock()
	}()
	probeContext := WithRequestOptions(ctx, RequestOptions{Purpose: "quota-preflight", Priority: Control, RequestKind: REST, QuotaPool: "core"})
	probeRequest, err := http.NewRequestWithContext(probeContext, http.MethodGet, "https://api.github.com/rate_limit", nil)
	if err != nil {
		return err
	}
	probeRequest.Header.Set("Accept", "application/vnd.github+json")
	probeRequest.Header.Set("User-Agent", "actionlint")
	probeRequest.Header.Set("Authorization", request.Header.Get("Authorization"))
	response, err := client.Do(probeRequest)
	if err != nil {
		interrupted = errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
		return ctx.Err()
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return ctx.Err()
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, (64<<10)+1))
	if err != nil || len(body) > 64<<10 {
		interrupted = errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
		return ctx.Err()
	}
	var result struct {
		Resources map[string]struct {
			Remaining *uint64 `json:"remaining"`
			Reset     *int64  `json:"reset"`
		} `json:"resources"`
	}
	if json.Unmarshal(body, &result) != nil || len(result.Resources) > 64 {
		return ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	for resource, quota := range result.Resources {
		if !quotaResource(resource) || quota.Remaining == nil || quota.Reset == nil {
			continue
		}
		reset := time.Unix(*quota.Reset, 0).UTC()
		if reset.Year() < 1 || reset.Year() > 9999 {
			continue
		}
		pool := key
		pool.resource = resource
		s.updateBudget(pool, *quota.Remaining, reset)
	}
	return ctx.Err()
}

func (s *RequestTracker) acquireRateLimitLoad(ctx context.Context, key quotaKey) (*rateLimitLoad, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s.mu.Lock()
		prior := s.rateLimitLoads[key.credentialKey]
		if prior != nil {
			select {
			case <-prior.done:
				b := s.budgets[key]
				if !b.known || b.reset.After(s.now()) {
					s.mu.Unlock()
					return nil, ctx.Err()
				}
			default:
				s.mu.Unlock()
				err := network.WaitOutsideLookupBudget(ctx, func() error {
					select {
					case <-prior.done:
						return ctx.Err()
					case <-ctx.Done():
						return ctx.Err()
					}
				})
				if err != nil {
					return nil, err
				}
				// A canceled initiator removes its load before waking waiters.
				continue
			}
		}
		load := &rateLimitLoad{done: make(chan struct{})}
		s.rateLimitLoads[key.credentialKey] = load
		s.mu.Unlock()
		return load, nil
	}
}

// CheckBatchQuota spends no quota, and another operation can spend it first.
func (s *RequestTracker) CheckBatchQuota(request *http.Request, cost uint64) error {
	if err := validRequest(request); err != nil {
		return err
	}
	group, key, _ := requestKeys(request)
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.budgets[key]
	protected := b.reserved
	if reservation, _ := request.Context().Value(quotaReservationKey{}).(*QuotaReservation); reservation != nil && reservation.session == s && reservation.key == key && !reservation.closed {
		protected -= reservation.remaining
	}
	err := s.checkBudget(group, key, b, cost, protected, s.now())
	if err != nil {
		stats := s.groups[group]
		stats.QuotaRejections++
		s.groups[group] = stats
	}
	return err
}
