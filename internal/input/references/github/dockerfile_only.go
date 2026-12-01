package github

import (
	"context"
	"encoding/json"
	"strings"

	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/model/availability"
	"actionlint.kjanat.dev/v2/internal/model/repository"
)

// Two raw 404s identify a candidate. Only the complete action directory at the selected
// commit can prove that neither manifest exists and the Dockerfile is regular.
// The boolean permits a tag probe when REST could not establish the commit.
// Once verified, directory and identity failures cannot enable a tag probe.
func (g *GitHub) confirmDockerfileAfterRawManifestMisses(ctx context.Context, ref actions.Reference, commit string, expectedID repository.ID) (string, repository.ID, bool, *availability.Unavailability, error) {
	ctx = accounting.WithRequestOptions(ctx, accounting.RequestOptions{Purpose: "action-metadata", Priority: accounting.Enrichment, RequestKind: accounting.REST, QuotaPool: "core"})
	if session := accounting.RequestTrackerFromContext(ctx); session != nil {
		request, err := g.request(ctx, repositoryURL(ref), false)
		if err != nil {
			return "", expectedID, false, nil, err
		}
		// Admit the initial repository and commit checks. The tree walk has its own gate.
		const cost = 2
		if missing, err := admitBatch(ctx, session, request, cost); missing != nil || err != nil {
			return "", expectedID, missing != nil, missing, err
		}
		if err := session.LoadGitHubRateLimits(ctx, g.client, request); err != nil {
			return "", expectedID, false, nil, err
		}
		if missing, err := admitBatch(ctx, session, request, cost); missing != nil || err != nil {
			return "", expectedID, missing != nil, missing, err
		}
	}
	id, name, missing, err := g.repository(ctx, ref)
	if err != nil || missing != nil {
		return "", expectedID, missing != nil && missing.Reason() != availability.InaccessibleReason, missing, err
	}
	failed := availability.Failed()
	if expectedID.Conflicts(id) {
		return "", expectedID, false, &failed, nil
	}
	treeSHA, probeTag, missing, err := g.verifiedCommitTree(ctx, ref, commit)
	if err != nil || missing != nil {
		return "", id, probeTag, missing, err
	}
	filename, missing, err := g.confirmDockerfileOnly(ctx, ref, treeSHA)
	if err != nil || missing != nil {
		return "", id, false, missing, err
	}
	afterID, afterName, missing, err := g.repository(ctx, ref)
	if err != nil || missing != nil {
		return "", id, false, missing, err
	}
	if id != afterID || !strings.EqualFold(name, afterName) {
		return "", id, false, &failed, nil
	}
	return filename, id, false, nil, nil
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
