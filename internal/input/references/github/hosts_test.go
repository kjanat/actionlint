package github

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/gitwire"
	"actionlint.kjanat.dev/v2/internal/input/references"
)

const (
	rawText      = "text/plain; charset=utf-8"
	jsDelivrYAML = "text/yaml; charset=utf-8"
)

func respond(r *http.Request, status int, contentType, body string) *http.Response {
	header := http.Header{}
	if contentType != "" {
		header.Set("Content-Type", contentType)
	}
	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body)), Request: r}
}

func listing(head string, refs ...gitwire.Ref) string {
	return string(gitwire.RefAdvertisement(head, "refs/heads/main", refs...))
}

type recorder struct {
	mu       sync.Mutex
	requests []string
	handle   func(*http.Request) (*http.Response, error)
}

func (r *recorder) RoundTrip(request *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.requests = append(r.requests, request.URL.Host+request.URL.RequestURI())
	r.mu.Unlock()
	return r.handle(request)
}

func (r *recorder) recorded() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.requests...)
}

func (r *recorder) count(host string) int {
	n := 0
	for _, request := range r.recorded() {
		if strings.HasPrefix(request, host+"/") {
			n++
		}
	}
	return n
}

type listingResolver struct {
	mu    sync.Mutex
	calls int
}

func (r *listingResolver) Resolve(ctx context.Context, request references.Request) (references.ResolutionRecord, error) {
	r.mu.Lock()
	r.calls++
	r.mu.Unlock()
	access := references.RepositoryAccessFromContext(ctx)
	if access == nil {
		return references.ResolutionRecord{}, errors.New("no repository access")
	}
	session, err := access.Open(ctx, request)
	if err != nil {
		return references.ResolutionRecord{}, err
	}
	candidates := []string{"refs/tags/" + request.Ref, "refs/heads/" + request.Ref}
	if request.Ref == "HEAD" || strings.HasPrefix(request.Ref, "refs/") {
		candidates = []string{request.Ref}
	}
	selected, object := "", ""
	if fullSHA1(request.Ref) {
		candidates, object = nil, strings.ToLower(request.Ref)
	}
	for _, name := range candidates {
		id, found, err := session.Reference(ctx, name)
		if err != nil {
			return references.ResolutionRecord{}, err
		}
		if found {
			selected, object = name, id
			break
		}
	}
	if object == "" {
		return references.ResolutionRecord{}, errors.New("reference not found")
	}
	kind, found, err := session.Object(ctx, object)
	if err != nil || !found {
		return references.ResolutionRecord{}, errors.Join(errors.New("selected object not found"), err)
	}
	commit := object
	if tag, ok := kind.(references.RepositoryPeeledTag); ok {
		commit = tag.Commit
		if _, found, err := session.Object(ctx, commit); err != nil || !found {
			return references.ResolutionRecord{}, errors.Join(errors.New("peeled commit not found"), err)
		}
	}
	log, err := session.Finish(ctx)
	if err != nil {
		return references.ResolutionRecord{}, err
	}
	identity := session.Repository()
	return references.ResolutionRecord{Version: 1, Repository: identity.Name, RepositoryID: identity.ID, Commit: commit, SelectedObject: object, SelectedRef: selected, ObservedAt: identity.ObservedAt, FetchLog: log}, nil
}

func (r *listingResolver) resolutions() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

func newListingClient(t *testing.T, options Options, resolver references.Resolver) *GitHub {
	t.Helper()
	var client *GitHub
	options.Resolver = func() references.Resolver { return references.BindRepositoryAccess(resolver, client) }
	client, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// matchesPinnedProbeRequests checks the ordered requests in each branch. The
// listing can interleave with REST, and a winning tag can cancel the REST tail.
func matchesPinnedProbeRequests(requests, before, rest, after []string, requireListing, mayCancelREST bool) bool {
	const git = "github.com/example/action.git/info/refs?service=git-upload-pack"
	if len(requests) < len(before)+len(after) || !slices.Equal(requests[:len(before)], before) ||
		!slices.Equal(requests[len(requests)-len(after):], after) {
		return false
	}
	middle := requests[len(before) : len(requests)-len(after)]
	restCalls, listingCalls := 0, 0
	for _, request := range middle {
		if request == git {
			listingCalls++
			continue
		}
		if restCalls >= len(rest) || request != rest[restCalls] {
			return false
		}
		restCalls++
	}
	return listingCalls <= 1 && (!requireListing || listingCalls == 1) && (mayCancelREST || restCalls == len(rest))
}

func refListingOfAdvertisement(t *testing.T, advertisement string) (*refListing, error) {
	t.Helper()
	client, err := sharedGitRemoteRefsClient(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	listed, err := client.ParseAdvertisement(t.Context(), []byte(advertisement))
	if err != nil {
		t.Fatal(err)
	}
	return newRefListing(listed)
}

func respondGitRepository(t *testing.T, r *http.Request, repository gitwire.Repository) *http.Response {
	t.Helper()
	contentType, body, err := repository.Respond(r)
	if err != nil {
		t.Fatal(err)
	}
	return respond(r, http.StatusOK, contentType, string(body))
}
