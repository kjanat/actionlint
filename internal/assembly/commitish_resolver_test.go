package assembly

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/input/references/github"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/plugins/pluginselection"
)

type notFoundEverywhere struct {
	mu       sync.Mutex
	requests []string
}

func (r *notFoundEverywhere) RoundTrip(request *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.requests = append(r.requests, request.URL.Host+request.URL.RequestURI())
	r.mu.Unlock()
	return &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: request}, nil
}

type forbiddenMetadataResolver struct{ t *testing.T }

func (r forbiddenMetadataResolver) Resolve(context.Context, references.Request) (references.ResolutionRecord, error) {
	r.t.Error("offline metadata invoked a resolver")
	return references.ResolutionRecord{}, errors.New("unexpected resolver call")
}

func TestBundledCommitishUnavailableMetadataDoesNotFailAnalysis(t *testing.T) {
	t.Parallel()
	transport := &notFoundEverywhere{}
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
			transport := &notFoundEverywhere{}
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

// Release v1.17.1 of kjanat/actionlint is immutable: its annotated tag 31ecd61e72413d638cd1a0d9b7b2fc62ba02086c points to commit 220b76cfa568e00ed8b3c476898f849a722b88e2 on no branch.
func TestBundledCommitishResolvesImmutableActionlintReleaseOnGitHub(t *testing.T) {
	t.Parallel()
	const tag, commit = "31ecd61e72413d638cd1a0d9b7b2fc62ba02086c", "220b76cfa568e00ed8b3c476898f849a722b88e2"
	liveGitHub := testutil.RequireLiveGitHubAccessOrSkip(t).WithMissingActionManifest("kjanat/actionlint", tag, "")
	for _, reference := range []string{"v1.17.1", tag, commit} {
		t.Run(reference, func(t *testing.T) {
			t.Parallel()
			provider, err := github.New(github.Options{Mode: github.Online, CacheDir: t.TempDir(), Transport: liveGitHub.Transport})
			if err != nil {
				t.Fatal(err)
			}
			ctx, tracker := accounting.TrackRequests(t.Context())
			workflow := fmt.Sprintf("on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: kjanat/actionlint@%s\n        with: {unlisted-input: true}\n", reference)
			result, err := CheckWithPlugins(ctx, checking.Options{WorkingDir: t.TempDir(), SkipProjectConfig: true, RemoteActions: provider}, checkrequest.Request{Kind: checkrequest.Stdin, Name: "workflow.yml", Reader: strings.NewReader(workflow)}, pluginselection.Sources{})
			if err != nil {
				t.Fatal(err)
			}
			if len(result.ActionMetadata) != 1 || result.ActionMetadata[0].Availability.State() != actions.MetadataAvailable {
				t.Fatalf("metadata = %+v, requests = %+v", result.ActionMetadata, tracker.Statistics().Requests)
			}
			manifestUsed := false
			for _, diagnostic := range result.Diagnostics {
				manifestUsed = manifestUsed || diagnostic.Rule == "unknown-input" && strings.Contains(diagnostic.Message, "unlisted-input")
			}
			if !manifestUsed {
				t.Fatalf("the release manifest was not used: %+v", result.Diagnostics)
			}
			selection := result.ActionMetadata[0].Availability.Selection()
			wantObject, wantRoute := tag, "refs/tags/v1.17.1"
			if reference != "v1.17.1" {
				wantObject, wantRoute = reference, ""
			}
			if selection.Identity().Commit() != commit || selection.Object() != wantObject || selection.Route().Reference() != wantRoute {
				t.Fatalf("selection = %+v, want commit %s, object %s and route %q", selection, commit, wantObject, wantRoute)
			}
			for _, group := range tracker.Statistics().Requests {
				if group.Host == "api.github.com" && group.Purpose != "quota-preflight" && group.Attempts != 0 {
					t.Errorf("resolving a release spent GitHub REST quota: %+v", group)
				}
			}
		})
	}
}
