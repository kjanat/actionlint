package github

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/integrations/network"
	"actionlint.kjanat.dev/v2/internal/model/availability"
	"actionlint.kjanat.dev/v2/internal/model/repository"
)

type annotatedTagProbe uint8

const (
	skipTagProbe annotatedTagProbe = iota
	probeGitTag
	probeGitTagWithRESTFallback
)

// Two raw 404s identify a candidate. Only the complete action directory at the selected
// commit can prove that neither manifest exists and the Dockerfile is regular.
func (g *GitHub) confirmDockerfileAfterRawManifestMisses(ctx context.Context, ref actions.Reference, commit string, expectedID repository.ID, tagEligible bool) (string, repository.ID, *refListing, *availability.Unavailability, error) {
	ctx = accounting.WithRequestOptions(ctx, accounting.RequestOptions{Purpose: "action-metadata", Priority: accounting.Enrichment, RequestKind: accounting.REST, QuotaPool: "core"})
	rest, git := g.probePinnedAction(ctx, ref, commit, expectedID, tagEligible)
	if err := ctx.Err(); err != nil {
		return "", expectedID, nil, nil, err
	}
	if git.matches(commit) {
		return "", expectedID, git.listing, nil, nil
	}
	if errors.Is(git.err, context.Canceled) || errors.Is(git.err, context.DeadlineExceeded) ||
		(rest.tagProbe == probeGitTagWithRESTFallback && errors.Is(git.err, errEnvironment)) {
		return "", expectedID, nil, git.missing, git.err
	}
	if rest.err != nil || rest.missing != nil {
		return "", expectedID, nil, rest.missing, rest.err
	}

	verified := rest.commit
	filename, missing, err := g.confirmDockerfileOnly(ctx, ref, verified.tree)
	if err != nil || missing != nil {
		return "", verified.id, nil, missing, err
	}
	afterID, afterName, missing, err := g.repository(ctx, ref)
	if err != nil || missing != nil {
		return "", verified.id, nil, missing, err
	}
	if verified.id != afterID || !strings.EqualFold(verified.name, afterName) {
		failed := availability.Failed()
		return "", verified.id, nil, &failed, nil
	}
	return filename, verified.id, nil, nil, nil
}

type commitProbeResult struct {
	commit   verifiedActionCommit
	tagProbe annotatedTagProbe
	missing  *availability.Unavailability
	err      error
}

func (r commitProbeResult) allowsTagProbe() bool {
	return r.err == nil && r.tagProbe != skipTagProbe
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
	_, tag := r.listing.peeled[object]
	return tag
}

func (g *GitHub) probePinnedAction(ctx context.Context, ref actions.Reference, commit string, expectedID repository.ID, tagEligible bool) (commitProbeResult, tagListingResult) {
	verify := func(ctx context.Context) commitProbeResult {
		verified, probe, missing, err := g.verifyCommitAfterRawManifestMisses(ctx, ref, commit, expectedID)
		return commitProbeResult{verified, probe, missing, err}
	}
	list := func(ctx context.Context) tagListingResult {
		listing, missing, err := g.listings.get(ctx, g, ref.Repository())
		return tagListingResult{listing, missing, err}
	}
	remaining, budgeted := network.RemainingLookupBudget(ctx)
	var rest commitProbeResult
	if tagEligible && budgeted {
		if deadline, ok := ctx.Deadline(); ok {
			remaining = min(remaining, time.Until(deadline))
		}
		var git *tagListingResult
		rest, git = probeCommitAndTag(ctx, commit, remaining/2, verify, list)
		if git != nil {
			return rest, *git
		}
	} else {
		rest = verify(ctx)
	}
	if tagEligible && rest.allowsTagProbe() {
		return rest, list(ctx)
	}
	return rest, tagListingResult{}
}

func probeCommitAndTag(ctx context.Context, commit string, delay time.Duration, verify func(context.Context) commitProbeResult,
	list func(context.Context) tagListingResult,
) (commitProbeResult, *tagListingResult) {
	restCtx, stopREST := context.WithCancel(ctx)
	gitCtx, stopGit := context.WithCancel(ctx)
	var workers sync.WaitGroup
	defer func() {
		stopREST()
		stopGit()
		workers.Wait()
	}()
	restDone := make(chan commitProbeResult, 1)
	workers.Go(func() { restDone <- verify(restCtx) })
	midpoint := time.NewTimer(delay)
	defer midpoint.Stop()
	select {
	case rest := <-restDone:
		return rest, nil
	case <-ctx.Done():
		return commitProbeResult{err: ctx.Err()}, nil
	case <-midpoint.C:
		// Prefer a completed REST result when it races the midpoint.
		select {
		case rest := <-restDone:
			return rest, nil
		default:
		}
	}

	endOverlap := network.KeepLookupBudgetRunning(ctx)
	gitDone := make(chan tagListingResult, 1)
	workers.Go(func() { gitDone <- list(gitCtx) })
	select {
	case rest := <-restDone:
		endOverlap()
		if !rest.allowsTagProbe() {
			return rest, nil
		}
		git := <-gitDone
		return rest, &git
	case git := <-gitDone:
		endOverlap()
		if git.matches(commit) {
			stopREST()
		}
		rest := <-restDone
		// A definitive REST result takes precedence if it arrived before cancellation.
		if rest.err == nil && !rest.allowsTagProbe() {
			return rest, nil
		}
		return rest, &git
	case <-ctx.Done():
		endOverlap()
		return commitProbeResult{err: ctx.Err()}, nil
	}
}

type verifiedActionCommit struct {
	id         repository.ID
	name, tree string
}

func (g *GitHub) verifyCommitAfterRawManifestMisses(ctx context.Context, ref actions.Reference, commit string, expectedID repository.ID) (verifiedActionCommit, annotatedTagProbe, *availability.Unavailability, error) {
	if session := accounting.RequestTrackerFromContext(ctx); session != nil {
		request, err := g.request(ctx, repositoryURL(ref), false)
		if err != nil {
			return verifiedActionCommit{}, skipTagProbe, nil, err
		}
		// Admit the initial repository and commit checks. The tree walk has its own gate.
		const cost = 2
		if missing, err := admitBatch(ctx, session, request, cost); missing != nil || err != nil {
			return verifiedActionCommit{}, probeGitTag, missing, err
		}
		if err := session.LoadGitHubRateLimits(ctx, g.client, request); err != nil {
			return verifiedActionCommit{}, skipTagProbe, nil, err
		}
		if missing, err := admitBatch(ctx, session, request, cost); missing != nil || err != nil {
			return verifiedActionCommit{}, probeGitTag, missing, err
		}
	}
	id, name, missing, err := g.repository(ctx, ref)
	if err != nil || missing != nil {
		return verifiedActionCommit{}, probeGitTag, missing, err
	}
	if expectedID.Conflicts(id) {
		failed := availability.Failed()
		return verifiedActionCommit{}, skipTagProbe, &failed, nil
	}
	tree, probeTag, missing, err := g.verifiedCommitTree(ctx, ref, commit)
	if err != nil || missing != nil {
		tagProbe := skipTagProbe
		if probeTag {
			tagProbe = probeGitTag
			if missing.Reason() == availability.InaccessibleReason {
				tagProbe = probeGitTagWithRESTFallback
			}
		}
		return verifiedActionCommit{}, tagProbe, missing, err
	}
	return verifiedActionCommit{id: id, name: name, tree: tree}, skipTagProbe, nil, nil
}

func directoryTreeReads(directory string) uint64 {
	if directory == "" {
		return 1
	}
	return uint64(strings.Count(directory, "/")) + 2
}

func (g *GitHub) confirmDockerfileOnly(ctx context.Context, ref actions.Reference, treeSHA string) (string, *availability.Unavailability, error) {
	unresolved := availability.Inaccessible()
	if !fullSHA1(treeSHA) {
		return "", &unresolved, nil
	}
	if session := accounting.RequestTrackerFromContext(ctx); session != nil {
		request, err := g.request(ctx, repositoryURL(ref), false)
		if err != nil {
			return "", nil, err
		}
		// The walk includes the root tree and ends with a repository identity check.
		if missing, err := admitBatch(ctx, session, request, directoryTreeReads(ref.Directory())+1); missing != nil || err != nil {
			return "", missing, err
		}
	}
	directory := ref.Directory()
	for {
		data, missing, err := g.get(ctx, repositoryURL(ref)+"/git/trees/"+treeSHA, false)
		if missing != nil || err != nil {
			return "", missing, err
		}
		entries := verifiedDirectoryEntries(data, treeSHA)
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
		if entry.Type != "tree" || entry.Mode != "040000" || !fullSHA1(entry.SHA) {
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
	if json.Unmarshal(data, &tree) != nil || tree.SHA != expectedSHA || tree.Truncated == nil || *tree.Truncated {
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
