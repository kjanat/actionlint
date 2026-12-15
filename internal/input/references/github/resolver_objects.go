package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/model/availability"
)

type repositoryResponse struct {
	Private *bool  `json:"private"`
	ID      uint64 `json:"id"`
	Name    string `json:"full_name"`
}

func (g *GitHub) Open(ctx context.Context, request references.Request) (references.RepositorySession, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if g.mode != Online {
		return nil, errors.New("GitHub repository access is unavailable while network access is off or offline")
	}
	if _, _, valid := splitRepository(request.Repository); request.Version != 1 || !valid {
		return nil, errors.New("invalid GitHub repository request")
	}
	if g.selections.repository(request.Repository).isReplaced() {
		return nil, errors.New("GitHub repository identity is invalid")
	}
	listing := refListingFromContext(ctx)
	if listing == nil || !strings.EqualFold(listing.repository, request.Repository) {
		var err error
		if listing, err = g.refListingForOpenedRepository(ctx, request.Repository, request.Ref); err != nil {
			return nil, err
		}
	}
	if !request.ExpectedRepositoryID.IsZero() {
		ref, err := actions.ParseReference("github.com", request.Repository+"@HEAD")
		if err != nil {
			return nil, err
		}
		verified, missing, err := g.admittedRESTRepositoryIdentity(withRESTMetadataRequestOptions(ctx, request.Kind), ref)
		if err != nil {
			return nil, err
		}
		if missing != nil || verified.id != request.ExpectedRepositoryID {
			return nil, errors.New("GitHub repository identity does not match the expected ID")
		}
	}
	return newListingSession(g, listing, request), nil
}

func (g *GitHub) refListingForOpenedRepository(ctx context.Context, repositoryName, ref string) (*refListing, error) {
	fallback, _ := ctx.Value(refListingOfRESTFallbackKey{}).(*refListingOfRESTFallback)
	if fallback != nil && fallback.knownUnavailable {
		fallback.unavailableToResolver.Store(true)
		return nil, errors.New("GitHub reference listing is unavailable")
	}
	listing, missing, err := g.listings.getForRef(ctx, g, repositoryName, requiredRefListing, ref)
	if err == nil && missing == nil {
		return listing, nil
	}
	if fallback != nil && ctx.Err() == nil {
		fallback.unavailableToResolver.Store(true)
	}
	if err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("GitHub reference listing is unavailable: %s", missing.Reason())
}

func validRef(name string) bool {
	if !strings.HasPrefix(name, "refs/") {
		return false
	}
	for _, c := range name {
		if c < 32 || c == 127 {
			return false
		}
	}
	if strings.HasSuffix(name, "/") || strings.Contains(name, "//") || strings.Contains(name, "..") || strings.Contains(name, "@{") || strings.ContainsAny(name, " ~^:?*[\\\x00\r\n") {
		return false
	}
	for p := range strings.SplitSeq(name, "/") {
		if p == "" || strings.HasPrefix(p, ".") || strings.HasSuffix(p, ".") || strings.HasSuffix(p, ".lock") {
			return false
		}
	}
	return true
}

func validSHA(id string) bool {
	if len(id) != 40 {
		return false
	}
	for _, c := range id {
		if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
			return false
		}
	}
	return true
}

// Protocol v0 advertises peeled IDs without their types and cannot serve
// the library's v2 object requests. Check the target, never the tag's ID.
func (s *listingSession) legacyObject(ctx context.Context, id string) (references.RepositoryObject, bool, error) {
	target, tag := s.listing.peeled[id]
	if !tag {
		target = id
	}
	ref, err := actions.ParseReference("github.com", s.name+"@"+target)
	if err != nil {
		return nil, false, err
	}
	ctx = withRESTMetadataRequestOptions(ctx, s.kind)
	g := s.github
	if tracker := accounting.RequestTrackerFromContext(ctx); tracker != nil {
		request, err := g.request(ctx, repositoryURL(ref), false)
		if err != nil {
			return nil, false, err
		}
		if err := tracker.LoadGitHubRateLimits(ctx, g.client, request); err != nil {
			return nil, false, err
		}
	}
	if missing, err := g.admitMetadataReads(ctx, ref, 1); err != nil {
		return nil, false, err
	} else if missing != nil {
		return nil, false, fmt.Errorf("GitHub commit lookup unavailable: %s", missing.Reason())
	}
	_, outcome, commitMissing, err := g.verifiedCommitTree(ctx, ref, target, nil)
	if err != nil {
		return nil, false, err
	}
	var object, peeled references.RepositoryObject
	switch outcome {
	case commitVerified:
		object = references.RepositoryCommit{}
		peeled = references.RepositoryPeeledTag{Commit: target}
	case commitObjectNotFound:
		if missing, err := g.admitMetadataReads(ctx, ref, 1); err != nil {
			return nil, false, err
		} else if missing != nil {
			return nil, false, fmt.Errorf("GitHub tree lookup unavailable: %s", missing.Reason())
		}
		data, missing, err := g.get(ctx, repositoryURL(ref)+"/git/trees/"+target, false)
		if err != nil {
			return nil, false, err
		}
		if missing != nil {
			if missing.Reason() == availability.InaccessibleReason {
				return nil, false, nil
			}
			return nil, false, fmt.Errorf("GitHub tree lookup unavailable: %s", missing.Reason())
		}
		var tree struct{ SHA string }
		if json.Unmarshal(data, &tree) != nil || !strings.EqualFold(tree.SHA, target) {
			return nil, false, errors.New("invalid GitHub tree response")
		}
		object = references.RepositoryTree{}
		peeled = references.RepositoryPeeledTreeTag{Tree: target}
	default:
		if commitMissing != nil {
			return nil, false, fmt.Errorf("GitHub commit lookup unavailable: %s", commitMissing.Reason())
		}
		return nil, false, errors.New("could not verify GitHub object")
	}
	if s.fetched == nil {
		s.fetched = make(map[string]references.RepositoryObject)
	}
	s.fetched[target] = object
	if tag {
		s.fetched[id] = peeled
	}
	s.log = append(s.log, "REST object "+target)
	return s.fetched[id], true, nil
}
