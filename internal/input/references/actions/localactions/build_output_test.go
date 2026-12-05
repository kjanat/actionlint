package localactions

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/integrations/gitcommand"
	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
)

func gitIgnoreFixture(t *testing.T, root, ignore string) func(...string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git required")
	}
	git := func(args ...string) {
		t.Helper()
		if out, err := gitcommand.Command(t.Context(), "git", root, args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "--quiet")
	writeFixture(t, root, ".gitignore", ignore)
	return git
}

func TestInspectReferencedFilesMarksIgnoredMissingFilesAsBuildOutput(t *testing.T) {
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	root := t.TempDir()
	git := gitIgnoreFixture(t, root, "dist/\nbuild/\n")
	writeFixture(t, root, "dist/tracked.mjs", "")
	git("add", "--force", "--", "dist/tracked.mjs")
	if err := os.Remove(filepath.Join(root, "dist", "tracked.mjs")); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, root, "dist/built.mjs", "")
	for _, tc := range []struct {
		name string
		runs actionmeta.Runs
		want map[string]actionmeta.FileAvailability
	}{
		{
			"javascript",
			actionmeta.Runs{Using: "node24", Main: "dist/main.mjs", Pre: "lib/typo.mjs", Post: "dist/tracked.mjs"},
			map[string]actionmeta.FileAvailability{"dist/main.mjs": actionmeta.FileMissingMatchedByGitIgnoreRules, "lib/typo.mjs": actionmeta.FileMissing, "dist/tracked.mjs": actionmeta.FileMissing},
		},
		{
			"built javascript",
			actionmeta.Runs{Using: "node24", Main: "dist/built.mjs", Post: "./dist/post.mjs"},
			map[string]actionmeta.FileAvailability{"dist/built.mjs": actionmeta.FilePresent, "./dist/post.mjs": actionmeta.FileMissingMatchedByGitIgnoreRules},
		},
		{
			"docker",
			actionmeta.Runs{Using: "docker", Image: "build/Dockerfile"},
			map[string]actionmeta.FileAvailability{"build/Dockerfile": actionmeta.FileMissingMatchedByGitIgnoreRules},
		},
	} {
		facts, err := InspectReferencedFiles(t.Context(), &actionmeta.Metadata{Directory: root, Runs: tc.runs}, nil)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		for file, want := range tc.want {
			if got := facts.Lookup(file); got != want {
				t.Errorf("%s: Lookup(%q) = %d, want %d", tc.name, file, got, want)
			}
		}
	}
}

func TestInspectReferencedFilesKeepsMissingFilesWhenGitFails(t *testing.T) {
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	root := t.TempDir()
	gitIgnoreFixture(t, root, "dist/\n")
	t.Setenv("PATH", t.TempDir())
	facts, err := InspectReferencedFiles(t.Context(), &actionmeta.Metadata{Directory: root, Runs: actionmeta.Runs{Using: "node24", Main: "dist/main.mjs"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := facts.Lookup("dist/main.mjs"); got != actionmeta.FileMissing {
		t.Fatalf("Lookup = %d, want FileMissing", got)
	}
}

func TestMissingLocalActionInIgnoredDirectoryIsBuildOutput(t *testing.T) {
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	root := t.TempDir()
	gitIgnoreFixture(t, root, "dist/\n")
	const buildOutput = `local action "./dist/generated" is build output absent from the checkout: it has no action.yml, action.yaml, Dockerfile or dockerfile, and the repository's Git ignore rules match it. add a local-actions entry that maps "./dist/generated" to the checked-in directory that holds its action.yml`
	for _, tc := range []struct {
		folded     bool
		spec, want string
	}{
		{false, "./dist/generated", buildOutput},
		{true, "./dist/generated", buildOutput},
		{false, "./dist", strings.ReplaceAll(buildOutput, "./dist/generated", "./dist")},
		{true, "./dist/", strings.ReplaceAll(buildOutput, "./dist/generated", "./dist/")},
		{false, "./missing", `local action "./missing" has no action.yml, action.yaml, Dockerfile or dockerfile; check the path and ensure the action is available when linting`},
		{true, "./missing", `cannot resolve local action "./missing": its path is missing or ambiguous under case-insensitive lookup`},
	} {
		view := &Resolver{base: newCapturedActionCache(t, root, nil), caseInsensitive: tc.folded}
		_, _, err := view.FindMetadata(tc.spec)
		if _, unresolved := errors.AsType[UnresolvedError](err); !unresolved {
			t.Fatalf("folded=%t %s: expected missing-local-action: %v", tc.folded, tc.spec, err)
		}
		if err.Error() != tc.want {
			t.Errorf("folded=%t %s: got %q; want %q", tc.folded, tc.spec, err, tc.want)
		}
	}
}
