package assets

import (
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/integrations/gitcommand"
)

func TestResolveActionGitRef(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	repo := filepath.Join(root, "owner", "action.git")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := gitcommand.Command(t.Context(), "git", repo, append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "--initial-branch=main")
	git("commit", "-q", "--allow-empty", "-m", "tagged")
	tagged := git("rev-parse", "HEAD")
	git("tag", "-a", "v1", "-m", "release")
	git("tag", "light")
	git("tag", "tree", "HEAD^{tree}")
	git("commit", "-q", "--allow-empty", "-m", "branch")
	head := git("rev-parse", "HEAD")
	git("branch", "v1")
	git("branch", "feature/slash")
	git("config", "uploadpack.allowFilter", "true")
	bin, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(&cgi.Handler{Path: bin, Args: []string{"http-backend"}, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}})
	defer server.Close()
	s := Store{GitBaseURL: server.URL}
	resolve := func(name string) (string, error) {
		t.Helper()
		r, err := actions.ParseReference("github.com", "owner/action@"+name)
		if err != nil {
			t.Fatal(err)
		}
		return s.commit(t.Context(), r)
	}
	for ref, want := range map[string]string{"v1": tagged, "light": tagged, "refs/tags/v1": tagged, "feature/slash": head, "HEAD": head} {
		if got, err := resolve(ref); err != nil || got != want {
			t.Errorf("%s: got %q, %v, want %q", ref, got, err, want)
		}
	}
	for _, ref := range []string{"missing", "tree"} {
		if _, err := resolve(ref); err == nil {
			t.Errorf("accepted %s", ref)
		}
	}
	server.Close()
	if got, err := resolve(strings.ToUpper(tagged)); err != nil || got != tagged {
		t.Errorf("SHA pin requires a network lookup: got %q, %v", got, err)
	}
}
