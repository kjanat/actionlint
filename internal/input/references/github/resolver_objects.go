package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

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

type repositoryAccessOfOneLookup struct {
	github                       *GitHub
	listing                      *refListing
	listingKnownUnavailable      bool
	listingUnavailableToResolver atomic.Bool
}

func (g *GitHub) Open(ctx context.Context, request references.Request) (references.RepositorySession, error) {
	return (&repositoryAccessOfOneLookup{github: g}).Open(ctx, request)
}

func (g *GitHub) resolveWithRepositoryAccess(ctx context.Context, access *repositoryAccessOfOneLookup, request references.Request) (references.ResolutionRecord, error) {
	return references.BindRepositoryAccess(g.resolver(), access).Resolve(ctx, request)
}

func (a *repositoryAccessOfOneLookup) Open(ctx context.Context, request references.Request) (references.RepositorySession, error) {
	g := a.github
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
	listing := a.listing
	session := &listingSession{id: request.ExpectedRepositoryID, kind: request.Kind, github: g, access: a, name: request.Repository}
	// A listing cached by name cannot establish which repository ID it describes.
	if !session.id.IsZero() || listing == nil || !strings.EqualFold(listing.repository, request.Repository) {
		var err error
		listing, err = session.openRefListing(ctx, request.Ref, false)
		if err != nil {
			return nil, err
		}
		session.observed = make(map[string]string)
	}
	session.listing = listing
	session.log = append(session.log, "listing sha256:"+listing.digest)
	return session, nil
}

func (s *listingSession) verifyRepository(ctx context.Context) error {
	if s.github.selections.repository(s.name).isReplaced() {
		return errors.New("GitHub repository identity is invalid")
	}
	if s.id.IsZero() {
		return nil
	}
	ref, err := actions.ParseReference("github.com", s.name+"@HEAD")
	if err != nil {
		return err
	}
	verified, missing, err := s.github.admittedRESTRepositoryIdentity(withRESTMetadataRequestOptions(ctx, s.kind), ref)
	if err != nil {
		return err
	}
	if missing != nil || verified.id != s.id {
		return errors.New("GitHub repository identity does not match the expected ID")
	}
	return nil
}

func (s *listingSession) openRefListing(ctx context.Context, ref string, exactOnly bool) (*refListing, error) {
	if s.access.listingKnownUnavailable {
		s.access.listingUnavailableToResolver.Store(true)
		return nil, errors.New("GitHub reference listing is unavailable")
	}
	g := s.github
	var listing *refListing
	var missing *availability.Unavailability
	var err error
	if s.id.IsZero() && !exactOnly {
		listing, missing, err = g.listings.getForRef(ctx, g, s.name, requiredRefListing, ref)
	} else {
		if err := s.verifyRepository(ctx); err != nil {
			return nil, err
		}
		entry := &refListingEntry{purpose: requiredRefListing, refsOnly: exactOnly, verifyID: !s.id.IsZero()}
		if ref != "" {
			entry.wanted = map[string]bool{ref: true}
		}
		listing, missing, err = g.readRefListing(ctx, s.name, nil, entry)
	}
	if err == nil && missing == nil {
		return listing, s.verifyRepository(ctx)
	}
	if ctx.Err() == nil {
		s.access.listingUnavailableToResolver.Store(true)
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

// Protocol v0 advertises peeled IDs without their types. Classify them through REST.
func (s *listingSession) legacyObject(ctx context.Context, id string) (references.RepositoryObject, bool, error) {
	ref, err := actions.ParseReference("github.com", s.name+"@"+id)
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
	return s.readLegacyObject(ctx, ref, id, make(map[string]bool))
}

func (s *listingSession) readLegacyObject(ctx context.Context, ref actions.Reference, id string, tags map[string]bool) (references.RepositoryObject, bool, error) {
	if object, ok := s.fetched[id]; ok {
		return object, true, nil
	}
	if len(tags) > 16 || tags[id] {
		return nil, false, errors.New("annotated Git tag chain exceeds its limit or contains a cycle")
	}
	target, tag := s.listing.peeled[id]
	if !tag {
		target = id
	}
	g := s.github
	if missing, err := g.admitMetadataReads(ctx, ref, 1); err != nil {
		return nil, false, err
	} else if missing != nil {
		return nil, false, fmt.Errorf("GitHub commit lookup unavailable: %s", missing.Reason())
	}
	outcome, commitMissing, err := g.verifiedCommit(ctx, ref, target, nil)
	if err != nil {
		return nil, false, err
	}
	var object, peeled references.RepositoryObject
	switch outcome {
	case commitVerified:
		object = references.RepositoryCommit{}
		peeled = references.RepositoryPeeledTag{Commit: target}
	case commitObjectNotFound:
		data, found, err := s.readLegacyRESTObject(ctx, ref, "tree", target)
		if err != nil {
			return nil, false, err
		}
		if !found {
			if !tag {
				return s.readLegacyTag(ctx, ref, id, tags)
			}
			return nil, false, errors.New("annotated Git tag target is inaccessible")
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
	s.cacheLegacyObject(target, object)
	if tag {
		s.cacheLegacyObject(id, peeled)
	}
	return s.fetched[id], true, nil
}

func (s *listingSession) readLegacyTag(ctx context.Context, ref actions.Reference, id string, tags map[string]bool) (references.RepositoryObject, bool, error) {
	data, found, err := s.readLegacyRESTObject(ctx, ref, "tag", id)
	if err != nil {
		return nil, false, err
	}
	if !found {
		data, found, err := s.readLegacyRESTObject(ctx, ref, "blob", id)
		if err != nil || !found {
			return nil, false, err
		}
		var blob struct{ SHA string }
		if json.Unmarshal(data, &blob) != nil || !strings.EqualFold(blob.SHA, id) {
			return nil, false, errors.New("invalid GitHub blob response")
		}
		return nil, false, errors.New("blob objects are unsupported")
	}
	var tag struct {
		SHA    string
		Object struct{ SHA, Type string }
	}
	if json.Unmarshal(data, &tag) != nil || !strings.EqualFold(tag.SHA, id) || !sameObjectFormat(tag.Object.SHA, id) {
		return nil, false, errors.New("invalid GitHub tag response")
	}
	switch tag.Object.Type {
	case "commit", "tree", "tag":
	default:
		return nil, false, errors.New("invalid annotated Git tag target type")
	}
	target := strings.ToLower(tag.Object.SHA)
	tags[id] = true
	object, found, err := s.readLegacyObject(ctx, ref, target, tags)
	if err != nil {
		return nil, false, err
	}
	if !found {
		return nil, false, errors.New("annotated Git tag target is inaccessible")
	}
	var peeled references.RepositoryObject
	switch object.(type) {
	case references.RepositoryCommit:
		if tag.Object.Type == "commit" {
			peeled = references.RepositoryPeeledTag{Commit: target}
		}
	case references.RepositoryTree:
		if tag.Object.Type == "tree" {
			peeled = references.RepositoryPeeledTreeTag{Tree: target}
		}
	case references.RepositoryPeeledTag, references.RepositoryPeeledTreeTag:
		if tag.Object.Type == "tag" {
			peeled = object
		}
	}
	if peeled == nil {
		return nil, false, errors.New("annotated Git tag target type does not match")
	}
	s.cacheLegacyObject(id, peeled)
	return peeled, true, nil
}

func (s *listingSession) readLegacyRESTObject(ctx context.Context, ref actions.Reference, kind, id string) ([]byte, bool, error) {
	g := s.github
	if missing, err := g.admitMetadataReads(ctx, ref, 1); err != nil {
		return nil, false, err
	} else if missing != nil {
		return nil, false, fmt.Errorf("GitHub %s lookup unavailable: %s", kind, missing.Reason())
	}
	data, missing, err := g.get(ctx, repositoryURL(ref)+"/git/"+kind+"s/"+id, false)
	if err != nil {
		return nil, false, err
	}
	if missing == nil {
		return data, true, nil
	}
	if missing.Reason() == availability.InaccessibleReason {
		return nil, false, nil
	}
	return nil, false, fmt.Errorf("GitHub %s lookup unavailable: %s", kind, missing.Reason())
}

func (s *listingSession) cacheLegacyObject(id string, object references.RepositoryObject) {
	if s.fetched == nil {
		s.fetched = make(map[string]references.RepositoryObject)
	}
	s.fetched[id] = object
	s.log = append(s.log, "REST object "+id)
}
