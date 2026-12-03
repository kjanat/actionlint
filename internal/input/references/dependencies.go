package references

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"actionlint.kjanat.dev/v2/internal/model/calls/callreferences"
	"actionlint.kjanat.dev/v2/internal/model/repository"
	"actionlint.kjanat.dev/v2/internal/model/workflows/facts"
)

// ResolutionSession must not be reused across analyses.
type ResolutionSession struct {
	provider     Resolver
	mu           sync.Mutex
	repositories map[string]resolutionRepository
}

type resolutionRepository struct {
	id         repository.ID
	conflicted bool
}

func NewResolutionSession(provider Resolver) *ResolutionSession {
	return &ResolutionSession{provider: provider, repositories: make(map[string]resolutionRepository)}
}

var errMetadataIdentityConflict = errors.New("metadata selection conflicts with the resolved repository identity")

// ResolveDependencies establishes the document's checked identities before
// resolving gaps. A standalone failure stops further standalone requests.
func (session *ResolutionSession) ResolveDependencies(ctx context.Context, dependencies []facts.Dependency, admitted ...facts.ResolvedDependency) ([]facts.ResolvedDependency, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var selections map[facts.Dependency]facts.ResolvedDependency
	if len(admitted) != 0 {
		selections = make(map[facts.Dependency]facts.ResolvedDependency, len(admitted))
		for _, selection := range admitted {
			selections[selection.Dependency] = selection
		}
		session.admitCheckedIdentities(dependencies, selections)
	}
	var resolved []facts.ResolvedDependency
	var failure error
	resolveUnchecked := true
	for _, dependency := range dependencies {
		if err := ctx.Err(); err != nil {
			return resolved, errors.Join(failure, err)
		}
		target, ok := callreferences.ParseRepositoryUses(dependency.Uses)
		if !ok {
			continue
		}
		request := Request{Version: 1, Repository: target.Owner + "/" + target.Repo, Ref: target.Ref, Kind: dependency.Kind}
		if selection, ok := selections[dependency]; ok {
			if session.repositoryState(request.Repository).conflicted {
				failure = errors.Join(failure, fmt.Errorf("resolve %s: %w", dependency.Uses, errMetadataIdentityConflict))
				continue
			}
			resolved = append(resolved, selection)
			continue
		}
		if !resolveUnchecked {
			continue
		}
		result, err := session.resolve(ctx, request)
		if err != nil {
			failure = errors.Join(failure, fmt.Errorf("resolve %s: %w", dependency.Uses, err))
			resolveUnchecked = false
			continue
		}
		resolved = append(resolved, facts.ResolvedDependency{
			Dependency: dependency, Ref: request.Ref,
			RepositoryID: result.RepositoryID, Commit: result.Commit, Tree: result.Tree, ObservedAt: result.ObservedAt,
		})
	}
	return resolved, failure
}

func (session *ResolutionSession) resolve(ctx context.Context, request Request) (ResolutionRecord, error) {
	repo := strings.ToLower(request.Repository)
	identity := session.repositoryState(repo)
	if identity.conflicted {
		return ResolutionRecord{}, errMetadataIdentityConflict
	}
	request.ExpectedRepositoryID = identity.id
	result, err := session.provider.Resolve(ctx, request)
	if err != nil {
		return result, err
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	// A concurrent lookup may have established the identity after this request.
	identity = session.repositories[repo]
	if identity.conflicted {
		return result, errMetadataIdentityConflict
	}
	request.ExpectedRepositoryID = identity.id
	if err := ValidateResult(request, result); err != nil {
		return result, err
	}
	if !result.RepositoryID.IsZero() {
		session.repositories[repo] = resolutionRepository{id: result.RepositoryID}
	}
	return result, nil
}

func (session *ResolutionSession) repositoryState(name string) resolutionRepository {
	session.mu.Lock()
	defer session.mu.Unlock()
	return session.repositories[strings.ToLower(name)]
}

func (session *ResolutionSession) admitCheckedIdentities(dependencies []facts.Dependency, selections map[facts.Dependency]facts.ResolvedDependency) {
	session.mu.Lock()
	defer session.mu.Unlock()
	for _, dependency := range dependencies {
		selection, ok := selections[dependency]
		if !ok || selection.RepositoryID.IsZero() {
			continue
		}
		target, ok := callreferences.ParseRepositoryUses(dependency.Uses)
		if !ok {
			continue
		}
		key := strings.ToLower(target.Owner + "/" + target.Repo)
		identity := session.repositories[key]
		if identity.id.Conflicts(selection.RepositoryID) {
			identity.conflicted = true
		} else {
			identity.id = selection.RepositoryID
		}
		session.repositories[key] = identity
	}
}
