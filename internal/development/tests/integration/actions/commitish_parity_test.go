package actions_test

import (
	"context"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/input/references/github"
	"actionlint.kjanat.dev/v2/internal/plugins/pluginexecution/component"
)

type expectedResolutionOfReference struct {
	rejected                      bool
	commit, selectedObject, route string
}

type expectedResolutionsOfReferenceByKind struct {
	ref              string
	action, workflow expectedResolutionOfReference
}

var rejectedReference = expectedResolutionOfReference{rejected: true}

func resolvesTo(commit, selectedObject, route string) expectedResolutionOfReference {
	return expectedResolutionOfReference{commit: commit, selectedObject: selectedObject, route: route}
}

// Release v1.17.1 of kjanat/actionlint is immutable, and beepboop-by-kjanat/git-ref-fixtures is archived; its README lists every ref and object below.
func TestNativeGitHubResolverMatchesCommitishOnImmutableRepositories(t *testing.T) {
	t.Parallel()
	liveGitHub := testutil.RequireLiveGitHubAccessOrSkip(t)
	plugin, err := component.LoadArtifact(t.Context(), component.BuiltinCommitishArtifact(), component.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := plugin.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	provider, err := github.New(github.Options{Transport: liveGitHub.Transport})
	if err != nil {
		t.Fatal(err)
	}
	native := references.BindRepositoryAccess(provider.DefaultResolver(), provider)
	bundled := references.BindRepositoryAccess(plugin, provider)
	const (
		releaseTag, releaseCommit = "31ecd61e72413d638cd1a0d9b7b2fc62ba02086c", "220b76cfa568e00ed8b3c476898f849a722b88e2"
		masterCommit              = "2395d0efbd7ba19d2915ec68e938242ce9cab7ee"
		branchCommit              = "3d2ca921ed82b69c5158b29c46d3b432f2989a15"
		offBranchCommit           = "ab1fe59f35a58a2dc6d2182fcfb7609a01e8cb79"
		annotatedTag              = "e13557601f594c57f72e535337be264c3b057fbd"
		nestedAnnotatedTag        = "4bb73b6b2bca87cb53be6686bbd05e258ee94d40"
		offBranchTag              = "9bc60df0ce33b02cebc1534c182776846ca36b82"
		rootTree                  = "939e7cae49d34a050bda7609240289efd88670be"
		rootTreeTag               = "c1fa092fbbbd2a7426537836f2b0e494603a8fef"
		readmeBlob                = "8317915be64e63e7b986cfe75979d8061b63cd81"
	)
	release := resolvesTo(releaseCommit, releaseTag, "refs/tags/v1.17.1")
	for _, repository := range []struct {
		name  string
		cases []expectedResolutionsOfReferenceByKind
	}{
		{"kjanat/actionlint", []expectedResolutionsOfReferenceByKind{
			{"v1.17.1", release, release},
			{"tags/v1.17.1", release, rejectedReference},
			{"refs/tags/v1.17.1", release, rejectedReference},
			{releaseTag, resolvesTo(releaseCommit, releaseTag, ""), rejectedReference},
			{releaseCommit, resolvesTo(releaseCommit, releaseCommit, ""), resolvesTo(releaseCommit, releaseCommit, "")},
			{strings.ToUpper(releaseCommit), resolvesTo(releaseCommit, releaseCommit, ""), rejectedReference},
			{"v1.17.1~1", rejectedReference, rejectedReference},
			{"no-such-release", rejectedReference, rejectedReference},
		}},
		{"beepboop-by-kjanat/git-ref-fixtures", []expectedResolutionsOfReferenceByKind{
			{"v1", resolvesTo(masterCommit, masterCommit, "refs/tags/v1"), resolvesTo(masterCommit, masterCommit, "refs/tags/v1")},
			{"tags/v1", resolvesTo(masterCommit, masterCommit, "refs/tags/v1"), rejectedReference},
			{"refs/tags/v1", resolvesTo(masterCommit, masterCommit, "refs/tags/v1"), rejectedReference},
			{"heads/v1", resolvesTo(branchCommit, branchCommit, "refs/heads/v1"), rejectedReference},
			{"refs/heads/v1", resolvesTo(branchCommit, branchCommit, "refs/heads/v1"), rejectedReference},
			{"v1-annotated", resolvesTo(masterCommit, annotatedTag, "refs/tags/v1-annotated"), resolvesTo(masterCommit, annotatedTag, "refs/tags/v1-annotated")},
			{"v1-nested", resolvesTo(masterCommit, nestedAnnotatedTag, "refs/tags/v1-nested"), resolvesTo(masterCommit, nestedAnnotatedTag, "refs/tags/v1-nested")},
			{"shared", resolvesTo(masterCommit, masterCommit, "refs/heads/shared"), resolvesTo(masterCommit, masterCommit, "refs/heads/shared")},
			{"heads/shared", resolvesTo(masterCommit, masterCommit, "refs/heads/shared"), resolvesTo(branchCommit, branchCommit, "refs/tags/heads/shared")},
			{"refs/heads/shared", resolvesTo(masterCommit, masterCommit, "refs/heads/shared"), rejectedReference},
			{"tags/heads/shared", resolvesTo(branchCommit, branchCommit, "refs/tags/heads/shared"), rejectedReference},
			{"refs/tags/heads/shared", resolvesTo(branchCommit, branchCommit, "refs/tags/heads/shared"), rejectedReference},
			{"master", resolvesTo(masterCommit, masterCommit, "refs/heads/master"), resolvesTo(masterCommit, masterCommit, "refs/heads/master")},
			{"HEAD", resolvesTo(masterCommit, masterCommit, "HEAD"), rejectedReference},
			{"off-branch", resolvesTo(offBranchCommit, offBranchTag, "refs/tags/off-branch"), resolvesTo(offBranchCommit, offBranchTag, "refs/tags/off-branch")},
			{"off-branch-commit", resolvesTo(offBranchCommit, offBranchCommit, "refs/tags/off-branch-commit"), resolvesTo(offBranchCommit, offBranchCommit, "refs/tags/off-branch-commit")},
			{"tree", rejectedReference, resolvesTo("", rootTree, "refs/tags/tree")},
			{"tree-tag", rejectedReference, resolvesTo("", rootTreeTag, "refs/tags/tree-tag")},
			{"blob", rejectedReference, rejectedReference},
			{masterCommit, resolvesTo(masterCommit, masterCommit, ""), resolvesTo(masterCommit, masterCommit, "")},
			{strings.ToUpper(masterCommit), resolvesTo(masterCommit, masterCommit, ""), rejectedReference},
			{branchCommit, resolvesTo(branchCommit, branchCommit, ""), resolvesTo(branchCommit, branchCommit, "")},
			{offBranchCommit, resolvesTo(offBranchCommit, offBranchCommit, ""), resolvesTo(offBranchCommit, offBranchCommit, "")},
			{annotatedTag, resolvesTo(masterCommit, annotatedTag, ""), rejectedReference},
			{nestedAnnotatedTag, resolvesTo(masterCommit, nestedAnnotatedTag, ""), rejectedReference},
			{offBranchTag, resolvesTo(offBranchCommit, offBranchTag, ""), rejectedReference},
			{rootTree, rejectedReference, rejectedReference},
			{rootTreeTag, rejectedReference, rejectedReference},
			{readmeBlob, rejectedReference, rejectedReference},
			{strings.Repeat("0", 40), rejectedReference, rejectedReference},
			{"no-such-ref", rejectedReference, rejectedReference},
			{"v1~1", rejectedReference, rejectedReference},
		}},
	} {
		for _, tc := range repository.cases {
			for kind, expected := range map[string]expectedResolutionOfReference{"action": tc.action, "workflow": tc.workflow} {
				t.Run(repository.name+"/"+kind+"/"+tc.ref, func(t *testing.T) {
					t.Parallel()
					request := references.Request{Version: 1, Repository: repository.name, Kind: kind, Ref: tc.ref}
					got, err := native.Resolve(t.Context(), request)
					if expected.rejected != (err != nil) || err == nil && (got.Commit != expected.commit || got.SelectedObject != expected.selectedObject || got.SelectedRef != expected.route) {
						t.Fatalf("native = %+v, %v; want %+v", got, err, expected)
					}
					want, wantErr := bundled.Resolve(t.Context(), request)
					if (err != nil) != (wantErr != nil) || err == nil && (got.Commit != want.Commit || got.Tree != want.Tree || got.SelectedObject != want.SelectedObject || got.SelectedRef != want.SelectedRef) {
						t.Fatalf("native = %+v, %v; Commitish = %+v, %v", got, err, want, wantErr)
					}
				})
			}
		}
	}
}
