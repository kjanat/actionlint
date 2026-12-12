package github

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"actionlint.kjanat.dev/v2/internal/input/references"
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
		if listing, err = g.refListingForOpenedRepository(ctx, request.Repository); err != nil {
			return nil, err
		}
	}
	return newListingSession(g, listing, request), nil
}

func (g *GitHub) refListingForOpenedRepository(ctx context.Context, repositoryName string) (*refListing, error) {
	fallback, _ := ctx.Value(refListingOfRESTFallbackKey{}).(*refListingOfRESTFallback)
	if fallback != nil && fallback.knownUnavailable {
		fallback.unavailableToResolver.Store(true)
		return nil, errors.New("GitHub reference listing is unavailable")
	}
	listing, missing, err := g.listings.get(ctx, g, repositoryName, requiredRefListing)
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
