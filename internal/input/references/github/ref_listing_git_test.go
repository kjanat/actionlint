package github

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/gitwire"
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

func TestListingSessionFetchesNonBranchObjectsOverGit(t *testing.T) {
	t.Parallel()
	blob := gitwire.Blob("contents")
	tree := gitwire.Tree(gitwire.TreeEntry{Mode: "100644", Name: "file", Object: blob})
	commit := gitwire.Commit(tree, "initial")
	for _, target := range []struct {
		kind   string
		target gitwire.Object
		served bool
		object references.RepositoryObject
		peeled references.RepositoryObject
	}{
		{"commit", commit, true, references.RepositoryCommit{}, references.RepositoryPeeledTag{Commit: commit.ID}},
		{"tree", tree, true, references.RepositoryTree{}, references.RepositoryPeeledTreeTag{Tree: tree.ID}},
		{"blob", blob, true, nil, nil},
		{"missing", gitwire.Blob("absent"), false, nil, nil},
	} {
		for _, annotated := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/annotated=%t", target.kind, annotated), func(t *testing.T) {
				t.Parallel()
				repository := gitwire.Repository{Head: branchTip, Symref: "refs/heads/main"}
				if target.served {
					repository.Objects = append(repository.Objects, target.target)
				}
				selected, want := target.target.ID, target.object
				tag := gitwire.Ref{Name: "refs/tags/example", Object: selected}
				if annotated {
					annotation := gitwire.Tag(target.target, "example")
					repository.Objects = append(repository.Objects, annotation)
					selected, tag.Object, tag.Peeled, want = annotation.ID, annotation.ID, target.target.ID, target.peeled
				}
				parsed, err := refListingOfAdvertisement(t, listing(branchTip, gitwire.Ref{Name: "refs/heads/main", Object: branchTip}, tag))
				if err != nil {
					t.Fatal(err)
				}
				hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
					if r.URL.Host != "github.com" || !strings.HasPrefix(r.URL.Path, "/example/action.git/") {
						t.Fatalf("object lookup contacted %s", r.URL)
					}
					return respondGitRepository(t, r, repository), nil
				}}
				client, err := New(Options{Transport: hosts})
				if err != nil {
					t.Fatal(err)
				}
				session := newListingSession(client, parsed, references.Request{Version: 1, Repository: "example/action", Ref: "example", Kind: "action"})
				object, found, err := session.Object(t.Context(), selected)
				switch {
				case target.kind == "missing" && !annotated:
					if err != nil || found || object != nil {
						t.Fatalf("missing object=%v found=%t error=%v", object, found, err)
					}
				case want == nil:
					if err == nil || found || object != nil {
						t.Fatalf("%s accepted as %T: %v, found=%t error=%v", target.kind, object, object, found, err)
					}
				case err != nil || !found || object != want:
					t.Fatalf("object=%T %+v found=%t error=%v, want %T %+v", object, object, found, err, want, want)
				}
				fetches := []string{"github.com/example/action.git/info/refs?service=git-upload-pack", "github.com/example/action.git/git-upload-pack"}
				if annotated && !target.served {
					fetches = append(fetches, "github.com/example/action.git/git-upload-pack")
				}
				if requests := hosts.recorded(); !slices.Equal(requests, fetches) {
					t.Fatalf("requests=%v, want %v", requests, fetches)
				}
				if want == nil {
					return
				}
				if annotated {
					peeled, found, err := session.Object(t.Context(), target.target.ID)
					if err != nil || !found || peeled != target.object {
						t.Fatalf("peeled target=%T %+v found=%t error=%v, want %T %+v", peeled, peeled, found, err, target.object, target.object)
					}
				}
				if requests := hosts.recorded(); len(requests) != len(fetches) {
					t.Fatalf("an object of the fetched tag chain was fetched again: %v", requests)
				}
				log, err := session.Finish(t.Context())
				if err != nil || !strings.Contains(string(log), "git "+target.kind+" "+target.target.ID) {
					t.Fatalf("fetched object was not recorded: %s, error=%v", log, err)
				}
			})
		}
	}
}
