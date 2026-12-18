package github

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"

	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/integrations/network"
	"actionlint.kjanat.dev/v2/internal/model/availability"
	"actionlint.kjanat.dev/v2/internal/model/repository"
)

type commitProbeOutcome uint8

const (
	commitUnverified commitProbeOutcome = iota
	commitVerified
	commitRepositoryConflict
	commitEvidenceInvalid
	commitObjectNotFound
	commitDeferredForTagQuota
)

// A listed tag still needs REST reads for the repository identity, the peeled commit, each action directory tree and the final identity check.
const restRequestsReservedForListedTagVerification = 64

type restFallbackAfterListingError struct {
	cause      error
	repository verifiedActionRepository
	expectedID repository.ID
}

func (f restFallbackAfterListingError) Error() string { return f.cause.Error() }
func (f restFallbackAfterListingError) Unwrap() error { return f.cause }

// Two raw 404s identify a candidate. Only the complete action directory at the selected
// commit can prove that neither manifest exists and the Dockerfile is regular.
func (g *GitHub) confirmDockerfileAfterRawManifestMisses(ctx context.Context, ref actions.Reference, commit string, expectedID repository.ID, tagEligible bool) (string, repository.ID, *refListing, *availability.Unavailability, error) {
	ctx = accounting.WithRequestOptions(ctx, accounting.RequestOptions{Purpose: "action-metadata", Priority: accounting.Enrichment, RequestKind: accounting.REST, QuotaPool: "core"})
	var objects verifiedGitObjects
	defer objects.release()
	rest, git := g.probePinnedAction(ctx, ref, commit, expectedID, tagEligible, &objects)
	if err := ctx.Err(); err != nil {
		return "", expectedID, nil, nil, err
	}
	if !rest.authoritative() && git.matches(commit) {
		if expectedID.IsZero() {
			expectedID = rest.repository.id
		}
		return "", expectedID, git.listing, nil, nil
	}
	if errors.Is(git.err, errEnvironment) && (rest.outcome == commitObjectNotFound || rest.outcome == commitDeferredForTagQuota) {
		fallback := restFallbackAfterListingError{cause: git.err, repository: rest.repository, expectedID: expectedID}
		return "", expectedID, nil, git.missing, fallback
	}
	if rest.err != nil || rest.missing != nil {
		return "", expectedID, nil, rest.missing, rest.err
	}

	verified := rest.repository
	filename, missing, err := g.confirmDockerfileOnly(ctx, ref, verified.id, rest.tree, &objects)
	if err != nil || missing != nil {
		return "", verified.id, nil, missing, err
	}
	if missing, err := g.recheckRepository(ctx, ref, verified); missing != nil || err != nil {
		return "", verified.id, nil, missing, err
	}
	objects.remember()
	return filename, verified.id, nil, nil, nil
}

type commitProbeResult struct {
	repository verifiedActionRepository
	tree       string
	outcome    commitProbeOutcome
	missing    *availability.Unavailability
	err        error
}

// Only a proved commit or repository conflict can rule out a matching Git tag.
func (r commitProbeResult) authoritative() bool {
	return r.outcome == commitVerified || r.outcome == commitRepositoryConflict
}

type tagListingResult struct {
	listing *refListing
	missing *availability.Unavailability
	err     error
}

func (r tagListingResult) matches(object string) bool {
	if r.listing == nil || r.err != nil || r.missing != nil {
		return false
	}
	if !objectIDMatchesFormat(object, r.listing.objectFormat) {
		return r.listing.refs["refs/tags/"+object] != "" || r.listing.refs["refs/heads/"+object] != ""
	}
	_, tag := r.listing.peeled[object]
	return tag
}

func (g *GitHub) probePinnedAction(ctx context.Context, ref actions.Reference, commit string, expectedID repository.ID, tagEligible bool, objects *verifiedGitObjects) (commitProbeResult, tagListingResult) {
	if !tagEligible {
		return g.verifyCommitAfterRawManifestMisses(ctx, ref, commit, expectedID, false, objects), tagListingResult{}
	}
	verify := func(ctx context.Context) commitProbeResult {
		return g.verifyCommitAfterRawManifestMisses(ctx, ref, commit, expectedID, true, objects)
	}
	list := func(ctx context.Context) tagListingResult {
		listing, missing, err := g.listings.getForRef(ctx, g, ref.Repository(), optionalRefListing, commit)
		return tagListingResult{listing, missing, err}
	}
	rest, git := probeCommitAndTag(ctx, commit, verify, list)
	if rest.outcome == commitDeferredForTagQuota && !git.matches(commit) && !errors.Is(git.err, errEnvironment) && ctx.Err() == nil {
		if rest.repository.id.IsZero() {
			rest = g.verifyCommitAfterRawManifestMisses(ctx, ref, commit, expectedID, false, objects)
		} else {
			rest = g.verifyActionCommit(ctx, ref, commit, rest.repository, objects)
		}
	}
	return rest, git
}

func probeCommitAndTag(ctx context.Context, commit string, verify func(context.Context) commitProbeResult,
	list func(context.Context) tagListingResult,
) (commitProbeResult, tagListingResult) {
	restCtx, stopREST := context.WithCancel(ctx)
	restCtx, finishREST := network.ForkLookupBudget(restCtx)
	gitCtx, stopGit := context.WithCancel(ctx)
	gitCtx, finishGit := network.ForkLookupBudget(gitCtx)
	var workers sync.WaitGroup
	restDone := make(chan commitProbeResult, 1)
	gitDone := make(chan tagListingResult, 1)
	workers.Go(func() {
		defer finishREST()
		restDone <- verify(restCtx)
	})
	workers.Go(func() {
		defer finishGit()
		gitDone <- list(gitCtx)
	})

	var rest commitProbeResult
	var git tagListingResult
	_ = network.WaitOutsideLookupBudget(ctx, func() error {
		defer func() {
			stopREST()
			stopGit()
			workers.Wait()
		}()
		select {
		case rest = <-restDone:
			if !rest.authoritative() {
				git = <-gitDone
			}
		case git = <-gitDone:
			if git.matches(commit) {
				stopREST()
			}
			rest = <-restDone
		case <-ctx.Done():
			rest.err = ctx.Err()
		}
		return nil
	})
	return rest, git
}

type verifiedActionRepository struct {
	id   repository.ID
	name string
}

func (g *GitHub) verifyCommitAfterRawManifestMisses(ctx context.Context, ref actions.Reference, commit string, expectedID repository.ID, speculative bool, objects *verifiedGitObjects) commitProbeResult {
	if session := accounting.RequestTrackerFromContext(ctx); session != nil {
		request, err := g.request(ctx, repositoryURL(ref), false)
		if err != nil {
			return commitProbeResult{err: err}
		}
		// Admit the initial repository and commit checks. The tree walk has its own gate.
		const cost = 2
		if missing, err := admitBatch(ctx, session, request, cost); missing != nil || err != nil {
			return commitProbeResult{missing: missing, err: err}
		}
		if err := session.LoadGitHubRateLimits(ctx, g.client, request); err != nil {
			return commitProbeResult{err: err}
		}
		if speculative {
			ctx = accounting.WithQuotaHeadroom(ctx, restRequestsReservedForListedTagVerification)
			request = request.WithContext(ctx)
		}
		err = session.CheckBatchQuota(request, cost)
		if speculative && errors.Is(err, accounting.ErrQuotaHeadroom) {
			return commitProbeResult{outcome: commitDeferredForTagQuota}
		}
		if missing, err := unavailableBatch(ctx, err); missing != nil || err != nil {
			return commitProbeResult{missing: missing, err: err}
		}
	}
	id, name, missing, err := g.repository(ctx, ref)
	if errors.Is(err, accounting.ErrQuotaHeadroom) {
		return commitProbeResult{outcome: commitDeferredForTagQuota}
	}
	if g.selections.repository(ref.Repository()).isReplaced() {
		failed := availability.Failed()
		return commitProbeResult{outcome: commitRepositoryConflict, missing: &failed}
	}
	if err != nil || missing != nil {
		return commitProbeResult{missing: missing, err: err}
	}
	if expectedID.Conflicts(id) {
		failed := availability.Failed()
		return commitProbeResult{outcome: commitRepositoryConflict, missing: &failed}
	}
	return g.verifyActionCommit(ctx, ref, commit, verifiedActionRepository{id: id, name: name}, objects)
}

func (g *GitHub) verifyActionCommit(ctx context.Context, ref actions.Reference, commit string, verified verifiedActionRepository, objects *verifiedGitObjects) commitProbeResult {
	tree, outcome, missing, err := g.readCommitTree(ctx, ref, verified.id, commit, 0, objects)
	if errors.Is(err, accounting.ErrQuotaHeadroom) {
		return commitProbeResult{repository: verified, outcome: commitDeferredForTagQuota}
	}
	return commitProbeResult{repository: verified, tree: tree, outcome: outcome, missing: missing, err: err}
}

func directoryTreeReads(directory string) uint64 {
	if directory == "" {
		return 1
	}
	return uint64(strings.Count(directory, "/")) + 2
}

func (g *GitHub) confirmDockerfileOnly(ctx context.Context, ref actions.Reference, id repository.ID, treeSHA string, objects *verifiedGitObjects) (string, *availability.Unavailability, error) {
	unresolved := availability.Inaccessible()
	if !fullObjectID(treeSHA) {
		return "", &unresolved, nil
	}
	directory := ref.Directory()
	for {
		entries, missing, err := g.readDirectory(ctx, ref, id, treeSHA, directoryTreeReads(directory)+1, objects)
		if missing != nil || err != nil {
			return "", missing, err
		}
		if entries == nil {
			return "", &unresolved, nil
		}

		if directory == "" {
			if _, exists := entries["action.yml"]; exists {
				return "", &unresolved, nil
			}
			if _, exists := entries["action.yaml"]; exists {
				return "", &unresolved, nil
			}
			for _, name := range []string{"Dockerfile", "dockerfile"} {
				entry := entries[name]
				if entry.Type == "blob" && (entry.Mode == "100644" || entry.Mode == "100755") {
					return name, nil, nil
				}
			}
			return "", &unresolved, nil
		}
		next, rest, _ := strings.Cut(directory, "/")
		entry := entries[next]
		if entry.Type != "tree" || entry.Mode != "040000" || !sameObjectFormat(entry.SHA, treeSHA) {
			return "", &unresolved, nil
		}
		treeSHA, directory = entry.SHA, rest
	}
}

type directoryEntry struct{ Path, Mode, Type, SHA string }

func verifiedDirectoryEntries(data []byte, expectedSHA string) map[string]directoryEntry {
	var tree struct {
		SHA       string
		Truncated *bool
		Tree      []directoryEntry
	}
	if json.Unmarshal(data, &tree) != nil || tree.SHA != expectedSHA || tree.Truncated == nil || *tree.Truncated || tree.Tree == nil {
		return nil
	}
	entries := make(map[string]directoryEntry, len(tree.Tree))
	for _, entry := range tree.Tree {
		if entry.Path == "" || strings.Contains(entry.Path, "/") {
			return nil
		}
		if _, duplicate := entries[entry.Path]; duplicate {
			return nil
		}
		entries[entry.Path] = entry
	}
	return entries
}
