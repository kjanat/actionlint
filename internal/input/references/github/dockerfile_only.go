package github

import (
	"context"
	"encoding/json"
	"path"
	"strings"

	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/model/availability"
	"actionlint.kjanat.dev/v2/internal/model/repository"
)

// Two raw 404s identify a candidate. Only the complete tree of the selected
// commit can prove that neither manifest exists and the Dockerfile is regular.
func (g *GitHub) confirmDockerfileAfterRawManifestMisses(ctx context.Context, ref actions.Reference, commit string, expectedID repository.ID) (string, repository.ID, *availability.Unavailability, error) {
	ctx = accounting.WithRequestOptions(ctx, accounting.RequestOptions{Purpose: "action-metadata", Priority: accounting.Enrichment, RequestKind: accounting.REST, QuotaPool: "core"})
	if session := accounting.RequestTrackerFromContext(ctx); session != nil {
		request, err := g.request(ctx, repositoryURL(ref), false)
		if err != nil {
			return "", expectedID, nil, err
		}
		// Two repository identity checks bracket the commit and tree reads.
		const cost = 4
		if missing, err := admitBatch(ctx, session, request, cost); missing != nil || err != nil {
			return "", expectedID, missing, err
		}
		if err := session.LoadGitHubRateLimits(ctx, g.client, request); err != nil {
			return "", expectedID, nil, err
		}
		if missing, err := admitBatch(ctx, session, request, cost); missing != nil || err != nil {
			return "", expectedID, missing, err
		}
	}
	id, name, missing, err := g.repository(ctx, ref)
	if err != nil || missing != nil {
		return "", expectedID, missing, err
	}
	failed := availability.Failed()
	if expectedID.Conflicts(id) {
		return "", expectedID, &failed, nil
	}
	treeSHA, missing, err := g.verifiedCommitTree(ctx, ref, commit)
	if err != nil || missing != nil {
		return "", id, missing, err
	}
	filename, missing, err := g.confirmDockerfileOnly(ctx, ref, treeSHA)
	if err != nil || missing != nil {
		return "", id, missing, err
	}
	afterID, afterName, missing, err := g.repository(ctx, ref)
	if err != nil || missing != nil {
		return "", id, missing, err
	}
	if id != afterID || !strings.EqualFold(name, afterName) {
		return "", id, &failed, nil
	}
	return filename, id, nil, nil
}

func (g *GitHub) confirmDockerfileOnly(ctx context.Context, ref actions.Reference, treeSHA string) (string, *availability.Unavailability, error) {
	unresolved := availability.Inaccessible()
	if !fullSHA1(treeSHA) {
		return "", &unresolved, nil
	}
	address := repositoryURL(ref) + "/git/trees/" + treeSHA
	if ref.Directory() != "" {
		address += "?recursive=1"
	}
	if session := accounting.RequestTrackerFromContext(ctx); session != nil {
		request, err := g.request(ctx, address, false)
		if err != nil {
			return "", nil, err
		}
		// A confirmed tree still needs a final repository identity check.
		if missing, err := admitBatch(ctx, session, request, 2); missing != nil || err != nil {
			return "", missing, err
		}
	}
	data, missing, err := g.get(ctx, address, false)
	if missing != nil || err != nil {
		return "", missing, err
	}
	if filename := dockerfileOnlyFromTree(data, treeSHA, ref.Directory()); filename != "" {
		return filename, nil, nil
	}
	return "", &unresolved, nil
}

func dockerfileOnlyFromTree(data []byte, treeSHA, directory string) string {
	var tree struct {
		SHA       string
		Truncated *bool
		Tree      []struct{ Path, Mode, Type string }
	}
	if json.Unmarshal(data, &tree) != nil || tree.SHA != treeSHA || tree.Truncated == nil || *tree.Truncated {
		return ""
	}
	var filename string
	for _, entry := range tree.Tree {
		if entry.Path == path.Join(directory, "action.yml") || entry.Path == path.Join(directory, "action.yaml") {
			return ""
		}
		if entry.Type == "blob" && (entry.Mode == "100644" || entry.Mode == "100755") {
			switch entry.Path {
			case path.Join(directory, "Dockerfile"):
				filename = "Dockerfile"
			case path.Join(directory, "dockerfile"):
				if filename == "" {
					filename = "dockerfile"
				}
			}
		}
	}
	return filename
}
