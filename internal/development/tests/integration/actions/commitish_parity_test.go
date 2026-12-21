package actions_test

import (
	"context"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/input/references/github"
	"actionlint.kjanat.dev/v2/internal/plugins/pluginexecution/component"
)

// Release v1.17.1 of kjanat/actionlint is immutable, and beepboop-by-kjanat/git-ref-fixtures is archived; its README lists every ref and object below.
func TestNativeGitHubResolverMatchesCommitishOnImmutableRepositories(t *testing.T) {
	t.Parallel()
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
	const (
		releaseTag, releaseCommit = "31ecd61e72413d638cd1a0d9b7b2fc62ba02086c", "220b76cfa568e00ed8b3c476898f849a722b88e2"
		fixtureMasterCommit       = "2395d0efbd7ba19d2915ec68e938242ce9cab7ee"
	)
	for _, repository := range []struct {
		name string
		refs []string
	}{
		{"kjanat/actionlint", []string{"v1.17.1", "tags/v1.17.1", "refs/tags/v1.17.1", releaseTag, releaseCommit, strings.ToUpper(releaseCommit), "v1.17.1~1", "no-such-release"}},
		{"beepboop-by-kjanat/git-ref-fixtures", []string{
			"v1", "tags/v1", "refs/tags/v1", "heads/v1", "refs/heads/v1", "v1-annotated", "v1-nested",
			"shared", "heads/shared", "refs/heads/shared", "tags/heads/shared", "refs/tags/heads/shared",
			"master", "HEAD", "off-branch", "off-branch-commit", "tree", "tree-tag", "blob",
			fixtureMasterCommit, strings.ToUpper(fixtureMasterCommit),
			"3d2ca921ed82b69c5158b29c46d3b432f2989a15", "ab1fe59f35a58a2dc6d2182fcfb7609a01e8cb79",
			"e13557601f594c57f72e535337be264c3b057fbd", "4bb73b6b2bca87cb53be6686bbd05e258ee94d40", "9bc60df0ce33b02cebc1534c182776846ca36b82",
			"939e7cae49d34a050bda7609240289efd88670be", "c1fa092fbbbd2a7426537836f2b0e494603a8fef", "8317915be64e63e7b986cfe75979d8061b63cd81",
			strings.Repeat("0", 40), "no-such-ref", "v1~1",
		}},
	} {
		for _, kind := range []string{"action", "workflow"} {
			for _, ref := range repository.refs {
				t.Run(repository.name+"/"+kind+"/"+ref, func(t *testing.T) {
					t.Parallel()
					request := references.Request{Version: 1, Repository: repository.name, Kind: kind, Ref: ref}
					got, err := native.Resolve(t.Context(), request)
					want, wantErr := bundled.Resolve(t.Context(), request)
					if (err != nil) != (wantErr != nil) || err == nil && (got.Commit != want.Commit || got.Tree != want.Tree || got.SelectedObject != want.SelectedObject || got.SelectedRef != want.SelectedRef) {
						t.Fatalf("native = %+v, %v; Commitish = %+v, %v", got, err, want, wantErr)
					}
					if err == nil && repository.name == "kjanat/actionlint" && got.Commit != releaseCommit {
						t.Fatalf("native commit = %s, want %s", got.Commit, releaseCommit)
					}
				})
			}
		}
	}
}
