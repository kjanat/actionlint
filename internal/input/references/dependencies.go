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
	provider      Resolver
	mu            sync.Mutex
	repositoryIDs map[string]repository.ID
}

func NewResolutionSession(provider Resolver) *ResolutionSession {
	return &ResolutionSession{provider: provider}
}

// ResolveDependencies returns successful observations before any failure.
// Admitted metadata selections already resolved the corresponding dependencies.
// Unsupported reference forms do not initiate provider requests.
func (session *ResolutionSession) ResolveDependencies(ctx context.Context, dependencies []facts.Dependency, admitted ...facts.ResolvedDependency) ([]facts.ResolvedDependency, error) {
	var selections map[facts.Dependency]facts.ResolvedDependency
	if len(admitted) != 0 {
		selections = make(map[facts.Dependency]facts.ResolvedDependency, len(admitted))
		for _, selection := range admitted {
			selections[selection.Dependency] = selection
		}
	}
	var resolved []facts.ResolvedDependency
	for _, dependency := range dependencies {
		if err := ctx.Err(); err != nil {
			return resolved, err
		}
		target, ok := callreferences.ParseRepositoryUses(dependency.Uses)
		if !ok {
			continue
		}
		request := Request{Version: 1, Repository: target.Owner + "/" + target.Repo, Ref: target.Ref, Kind: dependency.Kind}
		if selection, ok := selections[dependency]; ok {
			if err := session.admitRepositoryID(request.Repository, selection.RepositoryID); err != nil {
				return resolved, fmt.Errorf("resolve %s: %w", dependency.Uses, err)
			}
			resolved = append(resolved, selection)
			continue
		}
		result, err := session.resolve(ctx, request)
		if err != nil {
			return resolved, fmt.Errorf("resolve %s: %w", dependency.Uses, err)
		}
		resolved = append(resolved, facts.ResolvedDependency{
			Dependency: dependency, Ref: request.Ref,
			RepositoryID: result.RepositoryID, Commit: result.Commit, Tree: result.Tree, ObservedAt: result.ObservedAt,
		})
	}
	return resolved, nil
}

func (session *ResolutionSession) resolve(ctx context.Context, request Request) (ResolutionRecord, error) {
	repo := strings.ToLower(request.Repository)
	session.mu.Lock()
	request.ExpectedRepositoryID = session.repositoryIDs[repo]
	session.mu.Unlock()
	result, err := session.provider.Resolve(ctx, request)
	if err != nil {
		return result, err
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	// A concurrent lookup may have established the identity after this request.
	request.ExpectedRepositoryID = session.repositoryIDs[repo]
	if err := ValidateResult(request, result); err != nil {
		return result, err
	}
	session.rememberRepositoryID(repo, result.RepositoryID)
	return result, nil
}

func (session *ResolutionSession) admitRepositoryID(name string, id repository.ID) error {
	repo := strings.ToLower(name)
	session.mu.Lock()
	defer session.mu.Unlock()
	if id.Conflicts(session.repositoryIDs[repo]) {
		return errors.New("metadata selection conflicts with the resolved repository identity")
	}
	session.rememberRepositoryID(repo, id)
	return nil
}

// rememberRepositoryID runs with session.mu held.
func (session *ResolutionSession) rememberRepositoryID(repo string, id repository.ID) {
	if id.IsZero() {
		return
	}
	if session.repositoryIDs == nil {
		session.repositoryIDs = make(map[string]repository.ID)
	}
	session.repositoryIDs[repo] = id
}
