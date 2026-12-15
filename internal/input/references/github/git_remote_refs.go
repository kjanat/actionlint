package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"

	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	gitremoterefs "github.com/kjanat/git-remote-refs/go"
)

const maxGitSmartHTTPResponseBytes = 16 << 20

// Compilation is process-wide. The HTTP client and credentials belong to one provider.
var sharedGitRuntime = sync.OnceValues(func() (*gitremoterefs.Runtime, error) {
	return gitremoterefs.NewRuntime(context.Background())
})

func (g *GitHub) gitClient() (*gitremoterefs.Client, error) {
	runtime, err := sharedGitRuntime()
	if err != nil {
		return nil, err
	}
	sender := *g.client
	sender.Transport = gitSmartHTTPTransport{base: sender.Transport, token: g.token}
	return runtime.NewClient(&sender, gitremoterefs.ClientOptions{MaxResponseBytes: maxGitSmartHTTPResponseBytes})
}

type gitSmartHTTPTransport struct {
	base  http.RoundTripper
	token string
}

func (t gitSmartHTTPTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	outgoing := request.Clone(request.Context())
	outgoing.Header.Set("User-Agent", "actionlint")
	if t.token != "" && outgoing.URL.Scheme == "https" && outgoing.URL.Host == "github.com" {
		outgoing.SetBasicAuth("x-access-token", t.token)
	}
	response, err := t.base.RoundTrip(outgoing)
	if err != nil {
		return nil, err
	}
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		response.Body = &responseBodyCountingReadFailure{body: response.Body, request: outgoing, remaining: maxGitSmartHTTPResponseBytes}
	}
	return response, nil
}

type responseBodyCountingReadFailure struct {
	body      io.ReadCloser
	request   *http.Request
	remaining int
}

func (b *responseBodyCountingReadFailure) Read(buffer []byte) (int, error) {
	n, err := b.body.Read(buffer)
	b.remaining -= n
	if b.request != nil {
		switch {
		case err != nil && !errors.Is(err, io.EOF):
			accounting.TrackResponseBodyFailure(b.request, err)
			b.request = nil
		case b.remaining < 0:
			accounting.TrackResponseBodyFailure(b.request, accounting.ErrResponseTooLarge)
			b.request = nil
		}
	}
	return n, err
}

func (b *responseBodyCountingReadFailure) Close() error { return b.body.Close() }

func gitSmartHTTPRepositoryURL(owner, repository string) string {
	return "https://github.com/" + url.PathEscape(owner) + "/" + url.PathEscape(repository) + ".git"
}

func (g *GitHub) withGitSmartHTTPRequestOptions(ctx context.Context) context.Context {
	return accounting.WithRequestOptions(ctx, accounting.RequestOptions{Purpose: "resolver", Priority: accounting.Enrichment, RequestKind: accounting.Git})
}

func notOurRef(err error, id string) bool {
	failure, ok := errors.AsType[*gitremoterefs.Error](err)
	// Git and GitHub answer a want for an absent object with this ERR packet.
	return ok && failure.Code == gitremoterefs.CodeRemote && failure.Detail == "upload-pack: not our ref "+id
}

func (g *GitHub) peelRepositoryObject(ctx context.Context, repositoryName, id string) (*gitremoterefs.Peeled, bool, error) {
	owner, repository, ok := splitRepository(repositoryName)
	if !ok {
		return nil, false, errors.New("invalid GitHub repository request")
	}
	client, err := g.gitClient()
	if err != nil {
		return nil, false, err
	}
	ctx = g.withGitSmartHTTPRequestOptions(ctx)
	if err := g.acquireTransfer(ctx, nil); err != nil {
		return nil, false, err
	}
	defer g.requests.Release(1)
	peeled, err := client.Peel(ctx, gitSmartHTTPRepositoryURL(owner, repository), id)
	switch {
	case err == nil:
		return peeled, true, nil
	case ctx.Err() != nil:
		return nil, false, ctx.Err()
	case notOurRef(err, id):
		return nil, false, nil
	}
	return nil, false, fmt.Errorf("GitHub repository object request failed: %w", err)
}

func repositoryObjectsOfPeeledChain(peeled *gitremoterefs.Peeled) (map[string]references.RepositoryObject, error) {
	var target, tagged references.RepositoryObject
	switch object := peeled.Target.(type) {
	case *gitremoterefs.Commit:
		target, tagged = references.RepositoryCommit{}, references.RepositoryPeeledTag{Commit: object.OID}
	case *gitremoterefs.Tree:
		target, tagged = references.RepositoryTree{}, references.RepositoryPeeledTreeTag{Tree: object.OID}
	default:
		return nil, errors.New("git blob objects cannot be resolved as commits or trees")
	}
	objects := make(map[string]references.RepositoryObject, len(peeled.Chain))
	for index, object := range peeled.Chain {
		tag, isTag := object.(*gitremoterefs.Tag)
		if !isTag {
			objects[object.ObjectID()] = target
			continue
		}
		if tag.TargetKind != peeled.Chain[index+1].Kind() {
			return nil, errors.New("annotated Git tag target type does not match")
		}
		objects[tag.OID] = tagged
	}
	return objects, nil
}
