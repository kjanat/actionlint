package github

import (
	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/input/references/actions"
)

func (g *GitHub) DefaultResolver() references.Resolver {
	return nativeResolver{collisionPolicy: g.referenceCollisionPolicy}
}

func (g *GitHub) ResolverEnabled() bool { return g.mode == Online }

func (g *GitHub) WithResolver(resolver references.Resolver) actions.Provider {
	configured := *g
	configured.listings = newRefListings()
	configured.selections = &namedSelections{}
	configured.verifiedCommits = &verifiedCommitsOfRepositories{}
	if resolver != nil {
		resolver = references.BindRepositoryAccess(resolver, &configured)
		configured.resolver = func() references.Resolver { return resolver }
	} else {
		configured.resolver = nil
	}
	return &configured
}
