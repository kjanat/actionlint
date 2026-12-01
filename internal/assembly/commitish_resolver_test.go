package assembly

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/gitwire"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/input/references/github"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/plugins/pluginselection"
)

type resolverMetadataTransport struct {
	mu                    sync.Mutex
	requests              []string
	commit                string
	tag                   string
	missing               bool
	unadvertisedTagTarget bool
	awaitQuotaDecision    func(context.Context) error
}

func (r *resolverMetadataTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.requests = append(r.requests, request.URL.Host+request.URL.RequestURI())
	r.mu.Unlock()
	header := http.Header{}
	switch request.URL.Host {
	case "github.com":
		if r.missing || request.URL.Path != "/example/action.git/info/refs" {
			return &http.Response{StatusCode: http.StatusNotFound, Header: header, Body: io.NopCloser(strings.NewReader("")), Request: request}, nil
		}
		if r.awaitQuotaDecision != nil {
			if err := r.awaitQuotaDecision(request.Context()); err != nil {
				return nil, err
			}
		}
		head := r.commit
		if r.unadvertisedTagTarget {
			head = strings.Repeat("c", 40)
		}
		header.Set("Content-Type", gitwire.ContentType)
		body := gitwire.RefAdvertisement(head, "refs/heads/master",
			gitwire.Ref{Name: "refs/heads/master", Object: head},
			gitwire.Ref{Name: "refs/heads/v1", Object: strings.Repeat("c", 40)},
			gitwire.Ref{Name: "refs/tags/v1", Object: r.tag, Peeled: r.commit},
		)
		return &http.Response{StatusCode: http.StatusOK, Header: header, Body: io.NopCloser(bytes.NewReader(body)), Request: request}, nil
	case "raw.githubusercontent.com":
		header.Set("Content-Type", "text/plain; charset=utf-8")
		if r.missing || request.URL.Path != "/example/action/"+r.commit+"/action.yml" {
			return &http.Response{StatusCode: http.StatusNotFound, Header: header, Body: io.NopCloser(strings.NewReader("404: Not Found")), Request: request}, nil
		}
		body := "name: test\ndescription: test\ninputs:\n  token: {description: token}\nruns: {using: composite, steps: []}\n"
		return &http.Response{StatusCode: http.StatusOK, Header: header, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
	case "api.github.com":
		status, body := http.StatusOK, ""
		switch request.URL.Path {
		case "/rate_limit":
			remaining := 100
			if r.unadvertisedTagTarget {
				remaining = unadvertisedTagRESTCost
			}
			body = fmt.Sprintf(`{"resources":{"core":{"remaining":%d,"reset":%d}}}`, remaining, time.Now().Add(time.Hour).Unix())
		case "/repos/example/action":
			body = `{"id":42,"full_name":"example/action","default_branch":"master"}`
		case "/repos/example/action/contents":
			if !r.unadvertisedTagTarget || request.URL.RawQuery != "ref=master" {
				return nil, fmt.Errorf("unexpected API request %s", request.URL)
			}
			body = `[]`
		case "/repos/example/action/git/commits/" + r.tag:
			status = http.StatusNotFound
		case "/repos/example/action/git/tags/" + r.tag:
			if !r.unadvertisedTagTarget {
				return nil, fmt.Errorf("unexpected API request %s", request.URL)
			}
			body = fmt.Sprintf(`{"sha":%q,"object":{"sha":%q,"type":"commit"}}`, r.tag, r.commit)
		case "/repos/example/action/git/commits/" + r.commit:
			if !r.unadvertisedTagTarget {
				return nil, fmt.Errorf("unexpected API request %s", request.URL)
			}
			body = fmt.Sprintf(`{"sha":%q}`, r.commit)
		default:
			return nil, fmt.Errorf("unexpected API request %s", request.URL.Path)
		}
		return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
	}
	return nil, fmt.Errorf("unexpected request authority %s", request.URL.Host)
}

func TestBundledCommitishResolvesMetadataWithoutExternalExecutable(t *testing.T) {
	t.Parallel()
	for _, reference := range []string{"v1", strings.Repeat("a", 40), strings.Repeat("b", 40)} {
		t.Run(reference, func(t *testing.T) {
			t.Parallel()
			transport := &resolverMetadataTransport{commit: strings.Repeat("a", 40), tag: strings.Repeat("b", 40)}
			provider, err := github.New(github.Options{Mode: github.Online, CacheDir: t.TempDir(), Transport: transport})
			if err != nil {
				t.Fatal(err)
			}
			workflow := fmt.Sprintf("on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: example/action@%s\n        with: {unlisted-input: true}\n", reference)
			result, err := CheckWithPlugins(t.Context(), checking.Options{WorkingDir: t.TempDir(), SkipProjectConfig: true, RemoteActions: provider}, checkrequest.Request{Kind: checkrequest.Stdin, Name: "workflow.yml", Reader: strings.NewReader(workflow)}, pluginselection.Sources{})
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, diagnostic := range result.Diagnostics {
				if diagnostic.Rule == "remote-resolution" {
					t.Fatalf("metadata lookup unexpectedly enabled commit-pin suggestions: %+v", diagnostic)
				}
				if diagnostic.Rule == "unknown-input" && strings.Contains(diagnostic.Message, "unlisted-input") {
					found = true
				}
			}
			transport.mu.Lock()
			defer transport.mu.Unlock()
			manifest := "raw.githubusercontent.com/example/action/" + transport.commit + "/action.yml"
			switch reference {
			case "v1":
				want := []string{"github.com/example/action.git/info/refs?service=git-upload-pack", manifest}
				if !found || !slices.Equal(transport.requests, want) {
					t.Fatalf("found=%t requests=%v, want %v", found, transport.requests, want)
				}
			case transport.commit:
				if !found || !slices.Equal(transport.requests, []string{manifest}) {
					t.Fatalf("found=%t requests=%v", found, transport.requests)
				}
			case transport.tag:
				const git = "github.com/example/action.git/info/refs?service=git-upload-pack"
				before := []string{
					"raw.githubusercontent.com/example/action/" + transport.tag + "/action.yml",
					"raw.githubusercontent.com/example/action/" + transport.tag + "/action.yaml",
				}
				rest := []string{
					"api.github.com/rate_limit",
					"api.github.com/repos/example/action",
					"api.github.com/repos/example/action/git/commits/" + transport.tag,
				}
				requests := transport.requests
				if !found || len(requests) < len(before)+2 || !slices.Equal(requests[:len(before)], before) ||
					requests[len(requests)-1] != manifest || len(result.ActionMetadata) != 1 || result.ActionMetadata[0].Availability.State() != actions.MetadataAvailable {
					t.Fatalf("tag object=%t requests=%v coverage=%+v", found, requests, result.ActionMetadata)
				}
				middle := requests[len(before) : len(requests)-1]
				listed := 0
				var restRequests []string
				for _, request := range middle {
					if request == git {
						listed++
					} else {
						restRequests = append(restRequests, request)
					}
				}
				if listed != 1 || len(restRequests) > len(rest) || !slices.Equal(restRequests, rest[:len(restRequests)]) {
					t.Fatalf("wanted one listing and an ordered REST prefix, got %v", middle)
				}
				selection := result.ActionMetadata[0].Availability.Selection()
				if selection.Object() != transport.tag || selection.Identity().Commit() != transport.commit || !selection.Route().Object() {
					t.Fatalf("unexpected tag selection: %+v", selection)
				}
			}
		})
	}
}

// Opening costs two requests. Resolving the tag costs three, checking its
// peeled commit costs one, and closing with an identity check costs one.
const unadvertisedTagRESTCost = 7

func TestBundledPinnedTagKeepsQuotaForUnadvertisedCommit(t *testing.T) {
	t.Parallel()
	ctx, tracker := accounting.TrackRequests(t.Context())
	transport := &resolverMetadataTransport{
		commit: strings.Repeat("a", 40), tag: strings.Repeat("b", 40), unadvertisedTagTarget: true,
		awaitQuotaDecision: func(ctx context.Context) error {
			ctx, stop := context.WithTimeout(ctx, 2*time.Second)
			defer stop()
			ticker := time.NewTicker(time.Millisecond)
			defer ticker.Stop()
			// Let the speculative branch reach admission before Git reveals the tag.
			for {
				for _, count := range tracker.Statistics().Requests {
					if count.RequestKind == accounting.REST && count.Purpose == "action-metadata" &&
						(count.QuotaRejections != 0 || count.Attempts != 0) {
						return nil
					}
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-ticker.C:
				}
			}
		},
	}
	provider, err := github.New(github.Options{Mode: github.Online, CacheDir: t.TempDir(), Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	workflow := fmt.Sprintf("on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: example/action@%s\n        with: {unlisted-input: true}\n", transport.tag)
	result, err := CheckWithPlugins(ctx, checking.Options{WorkingDir: t.TempDir(), SkipProjectConfig: true, RemoteActions: provider}, checkrequest.Request{Kind: checkrequest.Stdin, Name: "workflow.yml", Reader: strings.NewReader(workflow)}, pluginselection.Sources{})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.Rule == "unknown-input" && strings.Contains(diagnostic.Message, "unlisted-input") {
			found = true
		}
	}
	if !found || len(result.ActionMetadata) != 1 || result.ActionMetadata[0].Availability.State() != actions.MetadataAvailable {
		t.Fatalf("diagnostics=%+v metadata=%+v", result.Diagnostics, result.ActionMetadata)
	}
	selection := result.ActionMetadata[0].Availability.Selection()
	if selection.Object() != transport.tag || selection.Identity().Commit() != transport.commit || !selection.Route().Object() {
		t.Fatalf("tag selection=%+v", selection)
	}
	const repo = "api.github.com/repos/example/action"
	const git = "github.com/example/action.git/info/refs?service=git-upload-pack"
	const quota = "api.github.com/rate_limit"
	raw := "raw.githubusercontent.com/example/action/"
	before := []string{raw + transport.tag + "/action.yml", raw + transport.tag + "/action.yaml"}
	after := []string{
		repo, repo + "/contents?ref=master", repo + "/git/commits/" + transport.tag, repo + "/git/tags/" + transport.tag,
		repo + "/git/commits/" + transport.commit, repo + "/git/commits/" + transport.commit, repo,
		raw + transport.commit + "/action.yml",
	}
	transport.mu.Lock()
	requests := slices.Clone(transport.requests)
	transport.mu.Unlock()
	if len(requests) != len(before)+2+len(after) || !slices.Equal(requests[:len(before)], before) ||
		!slices.Equal(requests[len(before)+2:], after) {
		t.Fatalf("requests=%v, want %v, Git and quota preflight, then %v", requests, before, after)
	}
	probes := requests[len(before) : len(before)+2]
	if !slices.Equal(probes, []string{git, quota}) && !slices.Equal(probes, []string{quota, git}) {
		t.Fatalf("probe requests=%v", probes)
	}
	report := tracker.Statistics()
	if len(report.Quotas) != 1 || report.Quotas[0].Pool != "core" || report.Quotas[0].Remaining == nil ||
		*report.Quotas[0].Remaining != 0 || report.Quotas[0].Reserved != 0 {
		t.Fatalf("quota after tag resolution=%+v", report.Quotas)
	}
	for _, count := range report.Requests {
		if count.RequestKind == accounting.REST && count.Purpose == "action-metadata" && count.Attempts != 0 {
			t.Fatalf("speculative verification spent quota: %+v", count)
		}
	}
}

type forbiddenMetadataResolver struct{ t *testing.T }

func (r forbiddenMetadataResolver) Resolve(context.Context, references.Request) (references.ResolutionRecord, error) {
	r.t.Error("offline metadata invoked a resolver")
	return references.ResolutionRecord{}, errors.New("unexpected resolver call")
}

func TestBundledCommitishUnavailableMetadataDoesNotFailAnalysis(t *testing.T) {
	t.Parallel()
	transport := &resolverMetadataTransport{missing: true}
	provider, err := github.New(github.Options{Mode: github.Online, CacheDir: t.TempDir(), Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	_, err = CheckWithPlugins(t.Context(), checking.Options{WorkingDir: t.TempDir(), SkipProjectConfig: true, RemoteActions: provider}, checkrequest.Request{Kind: checkrequest.Stdin, Name: "workflow.yml", Reader: strings.NewReader("on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: example/missing@v1\n")}, pluginselection.Sources{})
	if err != nil {
		t.Fatalf("unavailable optional metadata failed analysis: %v", err)
	}
}

func TestBundledCommitishOfflineDoesNotResolve(t *testing.T) {
	t.Parallel()
	for _, mode := range []github.Mode{github.Off, github.Offline} {
		t.Run(string(mode), func(t *testing.T) {
			t.Parallel()
			transport := &resolverMetadataTransport{}
			provider, err := github.New(github.Options{Mode: mode, CacheDir: t.TempDir(), Transport: transport})
			if err != nil {
				t.Fatal(err)
			}
			_, err = CheckWithPlugins(t.Context(), checking.Options{WorkingDir: t.TempDir(), SkipProjectConfig: true, RemoteActions: provider, Resolver: forbiddenMetadataResolver{t}, SuggestCommitPins: true}, checkrequest.Request{Kind: checkrequest.Stdin, Name: "workflow.yml", Reader: strings.NewReader("on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: example/action@v1\n")}, pluginselection.Sources{})
			if err != nil {
				t.Fatal(err)
			}
			if len(transport.requests) != 0 {
				t.Fatalf("%s contacted network: %v", mode, transport.requests)
			}
		})
	}
}

type barrierTransport struct {
	host     string
	mu       sync.Mutex
	inFlight int
	released chan struct{}
	commit   string
}

func (b *barrierTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	header := http.Header{}
	if request.URL.Host == b.host {
		b.mu.Lock()
		b.inFlight++
		if b.inFlight == 2 {
			close(b.released)
		}
		b.mu.Unlock()
		select {
		case <-b.released:
		case <-time.After(5 * time.Second):
			return nil, errors.New("metadata requests for different repositories ran one after another")
		}
	}
	switch request.URL.Host {
	case "github.com":
		header.Set("Content-Type", gitwire.ContentType)
		body := gitwire.RefAdvertisement(b.commit, "refs/heads/main", gitwire.Ref{Name: "refs/tags/v1", Object: b.commit})
		return &http.Response{StatusCode: http.StatusOK, Header: header, Body: io.NopCloser(bytes.NewReader(body)), Request: request}, nil
	case "raw.githubusercontent.com":
		header.Set("Content-Type", "text/plain; charset=utf-8")
		body := "name: test\ndescription: test\nruns: {using: composite, steps: []}\n"
		return &http.Response{StatusCode: http.StatusOK, Header: header, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
	}
	return nil, fmt.Errorf("unexpected request authority %s", request.URL.Host)
}

func TestBundledCommitishListsDifferentRepositoriesConcurrently(t *testing.T) {
	t.Parallel()
	commit := strings.Repeat("a", 40)
	for _, tc := range []struct{ host, ref string }{{"github.com", "v1"}, {"raw.githubusercontent.com", commit}} {
		t.Run(tc.host, func(t *testing.T) {
			t.Parallel()
			transport := &barrierTransport{host: tc.host, released: make(chan struct{}), commit: commit}
			provider, err := github.New(github.Options{Mode: github.Online, Transport: transport})
			if err != nil {
				t.Fatal(err)
			}
			workflow := fmt.Sprintf("on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: example/first@%s\n      - uses: example/second@%s\n", tc.ref, tc.ref)
			result, err := CheckWithPlugins(t.Context(), checking.Options{WorkingDir: t.TempDir(), SkipProjectConfig: true, RemoteActions: provider}, checkrequest.Request{Kind: checkrequest.Stdin, Name: "workflow.yml", Reader: strings.NewReader(workflow)}, pluginselection.Sources{})
			if err != nil {
				t.Fatal(err)
			}
			if len(result.ActionMetadata) != 2 {
				t.Fatalf("coverage=%+v", result.ActionMetadata)
			}
			for _, coverage := range result.ActionMetadata {
				if coverage.Availability.State() != actions.MetadataAvailable {
					t.Fatalf("coverage=%+v", result.ActionMetadata)
				}
			}
		})
	}
}
