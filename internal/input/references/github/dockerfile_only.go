package github

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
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
func (g *GitHub) confirmDockerfileAfterRawManifestMisses(ctx context.Context, ref actions.Reference, commit string, expectedID repository.ID, tagEligible bool) (string, repository.ID, annotatedTagProbe, *availability.Unavailability, error) {
	ctx = accounting.WithRequestOptions(ctx, accounting.RequestOptions{Purpose: "action-metadata", Priority: accounting.Enrichment, RequestKind: accounting.REST, QuotaPool: "core"})
	probeContext := ctx
	stop := func() {}
	if remaining, budgeted := network.RemainingLookupBudget(ctx); tagEligible && budgeted {
		if deadline, ok := ctx.Deadline(); ok {
			remaining = min(remaining, time.Until(deadline))
		}
		// Give Git and the peeled manifest lookup at least half the remaining time.
		probeContext, stop = context.WithTimeout(ctx, remaining/2)
	}
	verified, tagProbe, missing, err := g.verifyCommitAfterRawManifestMisses(probeContext, ref, commit, expectedID)
	probeErr := probeContext.Err()
	stop()
	if err := ctx.Err(); err != nil {
		return "", expectedID, skipTagProbe, nil, err
	}
	if err != nil && errors.Is(probeErr, context.DeadlineExceeded) {
		failed := availability.Failed()
		return "", expectedID, probeGitTag, &failed, nil
	}
	if err != nil || missing != nil {
		return "", expectedID, tagProbe, missing, err
	}

	filename, missing, err := g.confirmDockerfileOnly(ctx, ref, verified.tree)
	if err != nil || missing != nil {
		return "", verified.id, skipTagProbe, missing, err
	}
	afterID, afterName, missing, err := g.repository(ctx, ref)
	if err != nil || missing != nil {
		return "", verified.id, skipTagProbe, missing, err
	}
	if verified.id != afterID || !strings.EqualFold(verified.name, afterName) {
		failed := availability.Failed()
		return "", verified.id, skipTagProbe, &failed, nil
	}
	return filename, verified.id, skipTagProbe, nil, nil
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
