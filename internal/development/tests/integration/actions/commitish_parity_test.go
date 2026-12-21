package actions_test

import (
	"context"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/input/references/github"
	"actionlint.kjanat.dev/v2/internal/plugins/pluginexecution/component"
)

// Release v1.17.1 of kjanat/actionlint is immutable: its annotated tag 31ecd61e72413d638cd1a0d9b7b2fc62ba02086c points to commit 220b76cfa568e00ed8b3c476898f849a722b88e2 on no branch.
func TestNativeGitHubResolverMatchesCommitishOnImmutableRelease(t *testing.T) {
	t.Parallel()
	const tag, commit = "31ecd61e72413d638cd1a0d9b7b2fc62ba02086c", "220b76cfa568e00ed8b3c476898f849a722b88e2"
	plugin, err := component.LoadArtifact(t.Context(), component.BuiltinCommitishArtifact(), component.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := plugin.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	provider, err := github.New(github.Options{})
	if err != nil {
		t.Fatal(err)
	}
	native := references.BindRepositoryAccess(provider.DefaultResolver(), provider)
	bundled := references.BindRepositoryAccess(plugin, provider)
	for _, kind := range []string{"action", "workflow"} {
		for _, ref := range []string{"v1.17.1", "tags/v1.17.1", "refs/tags/v1.17.1", tag, commit, strings.ToUpper(commit), "v1.17.1~1", "no-such-release"} {
			t.Run(kind+"/"+ref, func(t *testing.T) {
				t.Parallel()
				request := references.Request{Version: 1, Repository: "kjanat/actionlint", Kind: kind, Ref: ref}
				got, err := native.Resolve(t.Context(), request)
				want, wantErr := bundled.Resolve(t.Context(), request)
				if (err != nil) != (wantErr != nil) || err == nil && (got.Commit != want.Commit || got.Tree != want.Tree || got.SelectedObject != want.SelectedObject || got.SelectedRef != want.SelectedRef) {
					t.Fatalf("native = %+v, %v; Commitish = %+v, %v", got, err, want, wantErr)
				}
				if err == nil && got.Commit != commit {
					t.Fatalf("native commit = %s, want %s", got.Commit, commit)
				}
			})
		}
	}
}
