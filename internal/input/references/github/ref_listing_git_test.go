package github

import (
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/integrations/gitcommand"
)

func TestGitAdvertisementDoesNotIdentifyTagTargetTypes(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	git := func(input string, args ...string) string {
		t.Helper()
		command := gitcommand.Command(t.Context(), "git", directory, append([]string{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "-c", "tag.gpgsign=false"}, args...)...)
		command.Stdin = strings.NewReader(input)
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
		return string(output)
	}
	git("", "init", "--initial-branch=main")
	blob := strings.TrimSpace(git("contents", "hash-object", "-w", "--stdin"))
	tree := strings.TrimSpace(git("100644 blob "+blob+"\tfile\n", "mktree"))
	commit := strings.TrimSpace(git("initial\n", "commit-tree", tree))
	git("", "update-ref", "refs/heads/main", commit)
	for _, target := range []struct{ name, id string }{{"tree", tree}, {"blob", blob}} {
		git("", "tag", target.name, target.id)
		git("", "tag", "-a", target.name+"-annotated", target.id, "-m", target.name)
	}
	parsed, err := refListingOfAdvertisement(t, "001e# service=git-upload-pack\n0000"+git("", "upload-pack", "--advertise-refs", "."))
	if err != nil {
		t.Fatal(err)
	}
	if parsed.objects[commit] != (references.RepositoryCommit{}) {
		t.Fatalf("branch tip was not recognized as a commit: %v", parsed.objects[commit])
	}
	for _, name := range []string{"tree", "blob", "tree-annotated", "blob-annotated"} {
		id := parsed.refs["refs/tags/"+name]
		if object, exists := parsed.objects[id]; exists {
			t.Errorf("Git tag %s points to %s, but the advertisement was interpreted as %T: %+v", name, strings.TrimSpace(git("", "cat-file", "-t", id)), object, object)
		}
	}
}
