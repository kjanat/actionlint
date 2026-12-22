package accounting

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"actionlint.kjanat.dev/v2/internal/integrations/network"
)

type (
	attemptKey struct{}
	attempt    struct{ active atomic.Bool }
	transport  struct{ base http.RoundTripper }
)

// TrackHTTPRequests must sit below retry and authentication adapters to observe each attempt.
func TrackHTTPRequests(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return &transport{base}
}

func (t *transport) RoundTrip(request *http.Request) (*http.Response, error) {
	return TrackHTTPAttempt(request, t.base.RoundTrip)
}

var ErrInvalidRequest = errors.New("invalid network accounting request")

func validRequest(request *http.Request) error {
	if request == nil || request.URL == nil {
		return ErrInvalidRequest
	}
	u, err := url.Parse("https://" + request.URL.Host)
	if err != nil || u.Host == "" || u.Host != request.URL.Host || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return ErrInvalidRequest
	}
	return request.Context().Err()
}

// TrackHTTPAttempt must run before a security transport rewrites the address to a pinned IP.
func TrackHTTPAttempt(request *http.Request, send func(*http.Request) (*http.Response, error)) (*http.Response, error) {
	if err := validRequest(request); err != nil {
		return nil, err
	}
	if err := network.RequireOnline(request.Context()); err != nil {
		return nil, err
	}
	session := RequestTrackerFromContext(request.Context())
	if session == nil {
		return send(request)
	}
	if current, _ := request.Context().Value(attemptKey{}).(*attempt); current != nil && current.active.Load() {
		return send(request)
	}
	group, key, err := session.admit(request)
	if err != nil {
		return nil, err
	}
	current := &attempt{}
	current.active.Store(true)
	defer current.active.Store(false)
	response, err := send(request.Clone(context.WithValue(request.Context(), attemptKey{}, current)))
	session.mu.Lock()
	cause := failureCauseOf(response, err)
	if cause != "" {
		session.countFailure(group, cause)
	}
	if response != nil {
		session.observe(key, response)
	}
	session.mu.Unlock()
	if cause == "" && response != nil && response.Body != nil && response.StatusCode != http.StatusSwitchingProtocols {
		response.Body = &responseBodyCountingItsReadFailure{ReadCloser: response.Body, session: session, group: group}
	}
	return response, err
}

type responseBodyCountingItsReadFailure struct {
	io.ReadCloser
	session *RequestTracker
	group   groupKey
	counted sync.Once
}

func (b *responseBodyCountingItsReadFailure) Read(buffer []byte) (int, error) {
	read, err := b.ReadCloser.Read(buffer)
	if err != nil && !errors.Is(err, io.EOF) {
		b.counted.Do(func() {
			b.session.mu.Lock()
			defer b.session.mu.Unlock()
			b.session.countFailure(b.group, failureCauseOf(nil, err))
		})
	}
	return read, err
}

// countFailure runs under the session lock.
func (s *RequestTracker) countFailure(group groupKey, cause string) {
	stats := s.groups[group]
	stats.Failures++
	s.groups[group] = stats
	if s.failureCauses[group] == nil {
		s.failureCauses[group] = map[string]uint64{}
	}
	s.failureCauses[group][cause]++
}

const (
	CanceledCause         = "canceled"
	TimeoutCause          = "timeout"
	DNSLookupCause        = "DNS lookup failed"
	TLSCause              = "TLS handshake failed"
	ConnectionClosedCause = "connection closed"
	TransportCause        = "transport error"
	ResponseTooLargeCause = "response too large"
)

func HTTPStatusCause(status int) string { return "HTTP " + strconv.Itoa(status) }

var ErrResponseTooLarge = errors.New("response body exceeds size limit")

func failureCauseOf(response *http.Response, err error) string {
	if errors.Is(err, ErrResponseTooLarge) {
		return ResponseTooLargeCause
	}
	if err == nil {
		if response != nil && response.StatusCode >= 400 {
			return HTTPStatusCause(response.StatusCode)
		}
		return ""
	}
	if errors.Is(err, context.Canceled) {
		return CanceledCause
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return DNSLookupCause
	}
	if timeout, ok := errors.AsType[net.Error](err); errors.Is(err, context.DeadlineExceeded) || ok && timeout.Timeout() {
		return TimeoutCause
	}
	if _, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return TLSCause
	}
	if _, ok := errors.AsType[tls.RecordHeaderError](err); ok {
		return TLSCause
	}
	// crypto/tls reports a TLS alert as a net.OpError with one of these two operations.
	if alert, ok := errors.AsType[*net.OpError](err); ok && (alert.Op == "remote error" || alert.Op == "local error") {
		return TLSCause
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) {
		return ConnectionClosedCause
	}
	return TransportCause
}

func quotaResource(text string) bool {
	if text == "" || len(text) > 64 {
		return false
	}
	for _, c := range text {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

// observe runs under the session lock.
func (s *RequestTracker) observe(key quotaKey, response *http.Response) {
	now := s.now()
	if response.StatusCode == http.StatusTooManyRequests || response.StatusCode == http.StatusForbidden && response.Header.Get("Retry-After") != "" {
		until := now.Add(time.Minute)
		if seconds, err := strconv.ParseUint(response.Header.Get("Retry-After"), 10, 32); err == nil {
			until = now.Add(time.Duration(seconds) * time.Second)
		} else if date, err := http.ParseTime(response.Header.Get("Retry-After")); err == nil {
			until = date
		}
		if until.After(s.backoffs[key.credentialKey]) {
			s.backoffs[key.credentialKey] = until
		}
		if _, exists := s.budgets[key]; !exists {
			s.budgets[key] = budget{}
		}
	}
	if key.resource == "" {
		return
	}
	if resource := response.Header.Get("X-RateLimit-Resource"); quotaResource(resource) {
		key.resource = resource
	}
	remaining, remErr := strconv.ParseUint(response.Header.Get("X-RateLimit-Remaining"), 10, 64)
	reset, resetErr := strconv.ParseInt(response.Header.Get("X-RateLimit-Reset"), 10, 64)
	resetAt := time.Unix(reset, 0).UTC()
	if remErr != nil || resetErr != nil || resetAt.Year() < 1 || resetAt.Year() > 9999 {
		return
	}
	s.updateBudget(key, remaining, resetAt)
}

func (s *RequestTracker) updateBudget(key quotaKey, remaining uint64, reset time.Time) {
	b := s.budgets[key]
	if b.known && b.reset.Equal(reset) {
		remaining = min(remaining, b.remaining)
	}
	if !b.known || !reset.Before(b.reset) {
		b.remaining, b.reset, b.known = remaining, reset, true
		s.budgets[key] = b
	}
}
