package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"time"

	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	gitremoterefs "github.com/kjanat/git-remote-refs"
)

const maxGitSmartHTTPResponseBytes = 16 << 20

func newGitRemoteRefsClient(transport http.RoundTripper, token string, timeout time.Duration) (*gitremoterefs.Client, error) {
	limited := accounting.TrackHTTPRequests(gitSmartHTTPResponseBodyLimit{base: transport})
	return gitremoterefs.NewWithOptions(newHTTPClientRefusingRedirects(gitSmartHTTPCredentials{base: limited, token: token}, timeout), gitremoterefs.ClientOptions{MaxResponseBytes: maxGitSmartHTTPResponseBytes})
}

type gitSmartHTTPCredentials struct {
	base  http.RoundTripper
	token string
}

func (c gitSmartHTTPCredentials) RoundTrip(request *http.Request) (*http.Response, error) {
	outgoing := request.Clone(request.Context())
	outgoing.Header.Set("User-Agent", "actionlint")
	if c.token != "" && outgoing.URL.Scheme == "https" && outgoing.URL.Host == "github.com" {
		outgoing.SetBasicAuth("x-access-token", c.token)
	}
	return c.base.RoundTrip(outgoing)
}

type gitSmartHTTPResponseBodyLimit struct {
	base http.RoundTripper
}

func (l gitSmartHTTPResponseBodyLimit) RoundTrip(request *http.Request) (*http.Response, error) {
	base := l.base
	if base == nil {
		base = http.DefaultTransport
	}
	response, err := base.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	response.Body = &responseBodyFailingBeyondLimit{ReadCloser: response.Body, remaining: maxGitSmartHTTPResponseBytes}
	return response, nil
}

type responseBodyFailingBeyondLimit struct {
	io.ReadCloser
	remaining int
}

func (b *responseBodyFailingBeyondLimit) Read(buffer []byte) (int, error) {
	read, err := b.ReadCloser.Read(buffer)
	b.remaining -= read
	if b.remaining < 0 {
		return read, accounting.ErrResponseTooLarge
	}
	return read, err
}

func gitSmartHTTPRepositoryURL(owner, repository string) string {
	return "https://github.com/" + url.PathEscape(owner) + "/" + url.PathEscape(repository) + ".git"
}

func (g *GitHub) withGitSmartHTTPRequestOptions(ctx context.Context) context.Context {
	return accounting.WithRequestOptions(ctx, accounting.RequestOptions{Purpose: "resolver", Priority: accounting.Enrichment, RequestKind: accounting.Git})
}

// Retrying each object cannot repair a transport, authentication or framing failure.
func retryObjectsSeparately(err error, ids []string) bool {
	failure, ok := errors.AsType[*gitremoterefs.Error](err)
	if !ok {
		return false
	}
	switch failure.Code {
	case gitremoterefs.CodeMissingObject, gitremoterefs.CodeLimitExceeded:
		return true
	case gitremoterefs.CodeRemote:
		return slices.ContainsFunc(ids, func(id string) bool { return notOurRef(err, id) })
	default:
		return false
	}
}

func notOurRef(err error, id string) bool {
	failure, ok := errors.AsType[*gitremoterefs.Error](err)
	// Git and GitHub answer a want for an absent object with this ERR packet.
	return ok && failure.Code == gitremoterefs.CodeRemote && failure.Detail == "upload-pack: not our ref "+id
}

// withGitObjectSession owns the transfer slot for the callback, including discovery.
func (g *GitHub) withGitObjectSession(ctx context.Context, repositoryName string, work func(*gitremoterefs.Session) error) error {
	owner, repository, ok := splitRepository(repositoryName)
	if !ok {
		return errors.New("invalid GitHub repository request")
	}
	ctx = g.withGitSmartHTTPRequestOptions(ctx)
	if err := g.acquireTransfer(ctx, nil); err != nil {
		return err
	}
	defer g.requests.Release(1)
	return g.gitRemoteRefs.WithSession(ctx, gitSmartHTTPRepositoryURL(owner, repository), work)
}

type peelObject func(string) (*gitremoterefs.Peeled, bool, error)

func peelResult(ctx context.Context, id string, peeled *gitremoterefs.Peeled, err error) (*gitremoterefs.Peeled, bool, error) {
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

func (g *GitHub) peelRepositoryObject(ctx context.Context, repositoryName, id string) (*gitremoterefs.Peeled, bool, error) {
	var peeled *gitremoterefs.Peeled
	err := g.withGitObjectSession(ctx, repositoryName, func(session *gitremoterefs.Session) error {
		var err error
		peeled, err = session.Peel(id)
		return err
	})
	return peelResult(ctx, id, peeled, err)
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
