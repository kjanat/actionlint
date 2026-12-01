package github

import (
	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/input/references/actions"
)

func (g *GitHub) ResolverEnabled() bool { return g.mode == Online }

func (g *GitHub) WithResolver(resolver references.Resolver) actions.Provider {
	configured := *g
	configured.resolver = func() references.Resolver { return resolver }
	configured.listings = newRefListings()
	configured.selections = &namedSelections{}
	configured.immutable = &immutableGitObjects{}
	return &configured
}
