package github

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/integrations/network"
)

// nativeResolver selects GitHub references using the repository observations
// supplied by git-remote-refs. It does not apply generic Git DWIM precedence.
type nativeResolver struct{}

func (nativeResolver) NewSession() references.Resolver {
	return references.NewCachedResolver(nativeResolver{})
}

func (nativeResolver) Resolve(ctx context.Context, request references.Request) (references.ResolutionRecord, error) {
	defer accounting.RecordResolverCall(ctx, &accounting.RequestReport{AllRequestsReported: true}, false)
	access := references.RepositoryAccessFromContext(ctx)
	if access == nil {
		return references.ResolutionRecord{}, errors.New("GitHub repository access is unavailable")
	}
	session, err := access.Open(ctx, request)
	if err != nil {
		return references.ResolutionRecord{}, err
	}
	git, ok := session.(*listingSession)
	if !ok {
		return references.ResolutionRecord{}, errors.New("expected GitHub repository session")
	}
	identity := git.Repository()
	result := references.ResolutionRecord{Version: 1, Repository: identity.Name, RepositoryID: identity.ID, ObservedAt: identity.ObservedAt}
	if objectIDMatchesFormat(request.Ref, git.listing.objectFormat) {
		result.SelectedObject = strings.ToLower(request.Ref)
	} else {
		names := []string{"refs/tags/" + request.Ref, "refs/heads/" + request.Ref}
		if request.Ref == "HEAD" || strings.HasPrefix(request.Ref, "refs/") {
			names = []string{request.Ref}
		}
		for _, name := range names {
			id, found, err := git.Reference(ctx, name)
			if err != nil {
				return references.ResolutionRecord{}, err
			}
			if !found {
				continue
			}
			if result.SelectedObject == "" {
				result.SelectedRef, result.SelectedObject = name, id
			} else {
				network.Warn(ctx, fmt.Sprintf("Ambiguous GitHub reference %s@%s: %s (%s) takes precedence over %s (%s)", request.Repository, request.Ref, result.SelectedRef, result.SelectedObject, name, id))
			}
		}
	}
	if result.SelectedObject == "" {
		return references.ResolutionRecord{}, errors.New("GitHub reference not found")
	}
	object, found, err := git.Object(ctx, result.SelectedObject)
	if err != nil {
		return references.ResolutionRecord{}, err
	}
	if !found {
		return references.ResolutionRecord{}, errors.New("GitHub object not found")
	}
	switch object := object.(type) {
	case references.RepositoryCommit:
		result.Commit = result.SelectedObject
	case references.RepositoryTree:
		result.Tree = result.SelectedObject
	case references.RepositoryPeeledTag:
		result.Commit = object.Commit
	case references.RepositoryPeeledTreeTag:
		result.Tree = object.Tree
	default:
		return references.ResolutionRecord{}, errors.New("unsupported GitHub object type")
	}
	result.FetchLog, err = git.Finish(ctx)
	if err != nil {
		return references.ResolutionRecord{}, err
	}
	if err := references.ValidateResult(request, result); err != nil {
		return references.ResolutionRecord{}, err
	}
	return result, nil
}
