package accounting

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"testing"
)

type timeoutError struct{}

func (timeoutError) Error() string   { return "i/o timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

func TestFailureCausesNameStatusOrTransportLabel(t *testing.T) {
	t.Parallel()
	wrapped := func(err error) error {
		return &url.Error{Op: "Get", URL: "https://api.github.com/repos/secret-owner/secret-repository", Err: err}
	}
	for _, tc := range []struct {
		name   string
		status int
		err    error
		want   string
	}{
		{name: "success", status: http.StatusOK},
		{name: "redirect", status: http.StatusFound},
		{name: "not found", status: http.StatusNotFound, want: "HTTP 404"},
		{name: "bad gateway", status: http.StatusBadGateway, want: "HTTP 502"},
		{name: "canceled", err: wrapped(context.Canceled), want: CanceledCause},
		{name: "deadline", err: wrapped(context.DeadlineExceeded), want: TimeoutCause},
		{name: "network timeout", err: wrapped(timeoutError{}), want: TimeoutCause},
		{name: "DNS", err: wrapped(&net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", Name: "api.github.com", IsNotFound: true}}), want: DNSLookupCause},
		{name: "certificate", err: wrapped(&tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}), want: TLSCause},
		{name: "TLS record", err: wrapped(tls.RecordHeaderError{Msg: "first record does not look like a TLS handshake"}), want: TLSCause},
		{name: "TLS alert", err: wrapped(tls.AlertError(40)), want: TLSCause},
		{name: "closed", err: wrapped(io.EOF), want: ConnectionClosedCause},
		{name: "truncated", err: wrapped(io.ErrUnexpectedEOF), want: ConnectionClosedCause},
		{name: "other", err: wrapped(errors.New("connection reset by peer")), want: TransportCause},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var answer *http.Response
			if tc.err == nil {
				answer = response(tc.status, nil, "")
			}
			if got := failureCauseOf(answer, tc.err); got != tc.want {
				t.Errorf("failure cause = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestStatisticsCountFailureCausesPerRequestGroup(t *testing.T) {
	t.Parallel()
	ctx, tracker := TrackRequests(t.Context())
	resolver := WithRequestOptions(ctx, RequestOptions{Purpose: "resolver", Priority: Enrichment, RequestKind: REST, QuotaPool: "core"})
	metadata := WithRequestOptions(ctx, RequestOptions{Purpose: "action-metadata", Priority: Enrichment, RequestKind: REST, QuotaPool: "core"})
	answers := []struct {
		ctx    context.Context
		status int
		err    error
	}{
		{ctx: resolver, status: http.StatusBadGateway},
		{ctx: resolver, status: http.StatusBadGateway},
		{ctx: resolver, err: io.EOF},
		{ctx: resolver, status: http.StatusOK},
		{ctx: metadata, status: http.StatusNotFound},
	}
	for index, answer := range answers {
		_, err := TrackHTTPAttempt(request(t, answer.ctx, fmt.Sprintf("/repos/example/action/%d", index), ""), func(*http.Request) (*http.Response, error) {
			if answer.err != nil {
				return nil, answer.err
			}
			return response(answer.status, nil, ""), nil
		})
		if !errors.Is(err, answer.err) {
			t.Fatalf("attempt %d error = %v, want %v", index, err, answer.err)
		}
	}
	causes := map[string][]FailureCause{}
	for _, group := range tracker.Statistics().Requests {
		if group.Failures != 0 || len(group.FailureCauses) != 0 {
			causes[group.Purpose] = group.FailureCauses
		}
	}
	if want := []FailureCause{{Cause: "HTTP 502", Count: 2}, {Cause: ConnectionClosedCause, Count: 1}}; !slices.Equal(causes["resolver"], want) {
		t.Errorf("resolver failure causes = %+v, want %+v", causes["resolver"], want)
	}
	if want := []FailureCause{{Cause: "HTTP 404", Count: 1}}; !slices.Equal(causes["action-metadata"], want) {
		t.Errorf("metadata failure causes = %+v, want %+v", causes["action-metadata"], want)
	}
}
