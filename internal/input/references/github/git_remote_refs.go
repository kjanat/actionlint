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

type gitSmartHTTPRequestOwnerKey struct{}

var processWideGitRemoteRefs struct {
	once   sync.Once
	client *gitremoterefs.Client
	err    error
}

// Loading the embedded WebAssembly component takes about 130 ms, and every GitHub client in the process shares one load.
func sharedGitRemoteRefsClient(ctx context.Context) (*gitremoterefs.Client, error) {
	shared := &processWideGitRemoteRefs
	shared.once.Do(func() {
		sender := &http.Client{
			Transport:     gitSmartHTTPRequestsOfOwningClient{},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		shared.client, shared.err = gitremoterefs.NewWithOptions(context.WithoutCancel(ctx), sender, gitremoterefs.ClientOptions{MaxResponseBytes: maxGitSmartHTTPResponseBytes})
	})
	return shared.client, shared.err
}

type gitSmartHTTPRequestsOfOwningClient struct{}

func (gitSmartHTTPRequestsOfOwningClient) RoundTrip(request *http.Request) (*http.Response, error) {
	owner, _ := request.Context().Value(gitSmartHTTPRequestOwnerKey{}).(*GitHub)
	if owner == nil {
		return nil, errors.New("git smart HTTP request has no owning GitHub client")
	}
	outgoing := request.Clone(request.Context())
	outgoing.Header.Set("User-Agent", "actionlint")
	if owner.token != "" {
		outgoing.SetBasicAuth("x-access-token", owner.token)
	}
	response, err := owner.client.Do(outgoing)
	if err != nil {
		return nil, err
	}
	response.Body = &responseBodyCountingReadFailure{body: response.Body, request: outgoing}
	return response, nil
}

type responseBodyCountingReadFailure struct {
	body    io.ReadCloser
	request *http.Request
}

func (b *responseBodyCountingReadFailure) Read(buffer []byte) (int, error) {
	read, err := b.body.Read(buffer)
	if err != nil && !errors.Is(err, io.EOF) {
		accounting.TrackResponseBodyFailure(b.request, err)
	}
	return read, err
}

func (b *responseBodyCountingReadFailure) Close() error { return b.body.Close() }

func gitSmartHTTPRepositoryURL(owner, repository string) string {
	return "https://github.com/" + url.PathEscape(owner) + "/" + url.PathEscape(repository) + ".git"
}

func (g *GitHub) withGitSmartHTTPRequestOptions(ctx context.Context) context.Context {
	ctx = accounting.WithRequestOptions(ctx, accounting.RequestOptions{Purpose: "resolver", Priority: accounting.Enrichment, RequestKind: accounting.Git})
	return context.WithValue(ctx, gitSmartHTTPRequestOwnerKey{}, g)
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
	client, err := sharedGitRemoteRefsClient(ctx)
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
