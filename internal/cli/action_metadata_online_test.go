package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/integrations/dependencycache"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

// Release v1.17.1 of kjanat/actionlint is immutable.
const immutableReleaseTag, immutableReleaseCommit = "v1.17.1", "220b76cfa568e00ed8b3c476898f849a722b88e2"

type actionMetadataTransport func(*http.Request) (*http.Response, error)

func (f actionMetadataTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestActionMetadataCLIOnlineThenOfflineValidatesUnknownSHA(t *testing.T) {
	t.Setenv("GH_TOKEN", "fixture-secret")
	t.Setenv("GITHUB_TOKEN", "")
	sha := strings.Repeat("a", 40)
	requests := []string{}
	acquisition := dependencycache.Acquisition{UserCacheDir: t.TempDir(), Connections: acquisitionhttp.Connections{Transport: actionMetadataFixture(t, sha, "fixture-secret", &requests)}}
	for _, mode := range []string{"default", "online", "offline"} {
		before := len(requests)
		var out, log bytes.Buffer
		command := Command{Stdin: strings.NewReader("on: push\njobs: {test: {runs-on: ubuntu-latest, steps: [{uses: example/action@" + sha + ", with: {unknown: value}}]}}\n"), Stdout: &out, Stderr: &log, Acquisition: acquisition}
		args := []string{"actionlint", "check", "--no-tool=shellcheck", "--no-tool=ruff", "--no-config", "--output-format=json", "--summary=false", "--network-stats", "-"}
		if mode != "default" {
			args = append(args, "--"+mode)
		}
		code := command.MainContext(t.Context(), args)
		if code != 1 {
			t.Fatalf("%s status=%d stderr=%s output=%s", mode, code, log.String(), out.String())
		}
		var result report.CheckResult
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if len(result.ActionMetadata) != 1 || result.ActionMetadata[0].Commit != sha || result.ActionMetadata[0].State != "available" {
			t.Fatalf("%s coverage=%v", mode, result.ActionMetadata)
		}
		found := false
		for _, d := range result.Diagnostics {
			if d.Rule == "unknown-input" && strings.Contains(d.Message, `input "unknown" is not defined`) {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s unknown-SHA metadata not used: %v", mode, result.Diagnostics)
		}
		if strings.Contains(out.String()+log.String(), "fixture-secret") {
			t.Fatal("credential leaked to diagnostics")
		}
		var statistics struct {
			Network accounting.Statistics `json:"network"`
		}
		if err := json.Unmarshal(log.Bytes(), &statistics); err != nil {
			t.Fatal(err)
		}
		var attempts, resolverCalls, unreported uint64
		for _, group := range statistics.Network.Requests {
			attempts += group.Attempts
			resolverCalls += group.ResolverCalls
			unreported += group.UnreportedResolverCalls
			if group.Attempts != 0 && (group.Host != "raw.githubusercontent.com" || group.Credentials != accounting.CredentialsProvided || group.RequestKind != accounting.HTTP || group.Purpose != "action-metadata") {
				t.Fatalf("wrong accounting: %+v", group)
			}
		}
		want := map[string]int{}
		if mode == "default" {
			want = map[string]int{"raw.githubusercontent.com/example/action/" + sha + "/action.yml": 1}
		}
		assertMetadataRequests(t, requests[before:], want)
		if attempts != uint64(len(requests)-before) {
			t.Fatalf("%s attempts=%d, actual requests=%d", mode, attempts, len(requests)-before)
		}
		if resolverCalls != 0 || unreported != 0 {
			t.Fatalf("%s resolver calls=%d, unreported=%d", mode, resolverCalls, unreported)
		}
	}
}

func actionMetadataFixture(t *testing.T, sha, token string, requests *[]string) actionMetadataTransport {
	t.Helper()
	return func(r *http.Request) (*http.Response, error) {
		t.Helper()
		*requests = append(*requests, r.URL.Host+r.URL.RequestURI())
		wantAuth := ""
		if token != "" {
			wantAuth = "Bearer " + token
		}
		if r.URL.Scheme != "https" || r.URL.Host != "raw.githubusercontent.com" || r.Header.Get("Authorization") != wantAuth || r.URL.Path != "/example/action/"+sha+"/action.yml" {
			t.Errorf("unexpected request %s", r.URL)
			return nil, errors.New("unexpected request")
		}
		header := http.Header{"Content-Type": []string{"text/plain; charset=utf-8"}}
		body := "name: test\ndescription: test\ninputs: {known: {description: known}}\nruns: {using: composite, steps: []}\n"
		return &http.Response{StatusCode: http.StatusOK, Header: header, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	}
}

func assertMetadataRequests(t *testing.T, requests []string, want map[string]int) {
	t.Helper()
	got := make(map[string]int)
	for _, request := range requests {
		got[request]++
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("requests = %v, want %v", got, want)
	}
}

func TestActionMetadataCLIBundledResolverHandlesNamedRef(t *testing.T) {
	liveGitHub := testutil.RequireLiveGitHubAccessOrSkip(t)
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	acquisition := dependencycache.Acquisition{UserCacheDir: t.TempDir(), Connections: acquisitionhttp.Connections{Transport: liveGitHub.Transport}}
	var out, log bytes.Buffer
	command := Command{Stdin: strings.NewReader("on: push\npermissions: {}\njobs: {test: {runs-on: ubuntu-latest, steps: [{uses: kjanat/actionlint@" + immutableReleaseTag + ", with: {unknown: value}}]}}\n"), Stdout: &out, Stderr: &log, Acquisition: acquisition}
	code := command.MainContext(t.Context(), []string{"actionlint", "check", "--no-tool=shellcheck", "--no-tool=ruff", "--no-config", "--output=json", "--summary=false", "--network-stats", "-"})
	if code != 1 {
		t.Fatalf("status=%d stderr=%s stdout=%s", code, &log, &out)
	}
	var result report.CheckResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.ActionMetadata) != 1 || result.ActionMetadata[0].State != "available" || result.ActionMetadata[0].Commit != immutableReleaseCommit {
		t.Fatalf("coverage=%+v", result.ActionMetadata)
	}
	found := false
	for _, d := range result.Diagnostics {
		if d.Rule == "unknown-input" && strings.Contains(d.Message, `input "unknown" is not defined`) {
			found = true
		}
	}
	if !found {
		t.Fatalf("named-ref metadata not used: %v", result.Diagnostics)
	}
	var statistics struct {
		Network accounting.Statistics `json:"network"`
	}
	if err := json.Unmarshal(log.Bytes(), &statistics); err != nil {
		t.Fatal(err)
	}
	var attempts, failures uint64
	for _, group := range statistics.Network.Requests {
		if group.Purpose != "resolver" || group.Attempts == 0 {
			continue
		}
		if group.Host != "github.com" || group.Credentials != accounting.NoCredentials || group.RequestKind != accounting.Git {
			t.Fatalf("wrong resolver accounting: %+v", group)
		}
		attempts += group.Attempts
		failures += group.Failures
	}
	if attempts == 0 || failures != 0 {
		t.Fatalf("resolver attempts=%d failures=%d, want Git requests without a failure", attempts, failures)
	}
}
