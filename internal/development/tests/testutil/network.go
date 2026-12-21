package testutil

import (
	"errors"
	"net"
	"net/http"
	"os"
	"testing"
)

var unblockedDefaultTransport = http.DefaultTransport

type localHTTPTransport struct{ base http.RoundTripper }

func (t localHTTPTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	host := request.URL.Hostname()
	if host == "localhost" || net.ParseIP(host).IsLoopback() {
		return t.base.RoundTrip(request)
	}
	return nil, errors.New("external HTTP is disabled in unit tests; provide a fixture transport")
}

func BlockExternalHTTP() { http.DefaultTransport = localHTTPTransport{base: unblockedDefaultTransport} }

type LiveGitHubAccessForTests struct {
	Transport http.RoundTripper
	Token     string
}

func RequireLiveGitHubAccessOrSkip(tb testing.TB) LiveGitHubAccessForTests {
	tb.Helper()
	if os.Getenv("ACTIONLINT_TEST_GITHUB") != "1" {
		tb.Skip("set ACTIONLINT_TEST_GITHUB=1 to read immutable releases and fixtures on github.com, and ACTIONLINT_TEST_GITHUB_TOKEN to authenticate those reads")
	}
	return LiveGitHubAccessForTests{Transport: unblockedDefaultTransport, Token: os.Getenv("ACTIONLINT_TEST_GITHUB_TOKEN")}
}
