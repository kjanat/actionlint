package discovery

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/files"
	"actionlint.kjanat.dev/v2/internal/integrations/gitcommand"
)

func TestPathsMatchedByGitIgnoreRules(t *testing.T) {
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := t.TempDir()
	git := gitFixture(t, root)
	writeFixture(t, root, ".gitignore", "dist/\nbuild/\n*.log\n!important.log\n")
	writeFixture(t, root, ".git/info/exclude", "private/\n")
	writeFixture(t, root, "action/.gitignore", "*.gen.js\n")
	writeFixture(t, root, "action/action.yml", "name: fixture\n")
	writeFixture(t, root, "dist/tracked.mjs", "")
	git("add", "--force", "--", "dist/tracked.mjs")
	if err := os.Remove(filepath.Join(root, "dist", "tracked.mjs")); err != nil {
		t.Fatal(err)
	}
	physical, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	recorded := map[string]bool{}
	reader := files.New(t.Context(), nil, func(path string) { recorded[path] = true })
	got, err := PathsMatchedByGitIgnoreRules(t.Context(), filepath.Join(root, "action"), []string{
		"../dist/main.mjs", "../build/", "./out.gen.js", "lib/typo.mjs", "../dist/tracked.mjs", "../../outside.mjs",
		"../global/main.mjs", "../private/main.mjs", "../debug.log", "../important.log",
	}, reader, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]bool{"../dist/main.mjs": true, "../build/": true, "./out.gen.js": true, "../debug.log": true}; !maps.Equal(got, want) {
		t.Fatalf("PathsMatchedByGitIgnoreRules = %v, want %v", got, want)
	}
	for _, path := range []string{filepath.Join(physical, ".gitignore"), filepath.Join(physical, "action", ".gitignore"), filepath.Join(physical, ".git", "config"), filepath.Join(filepath.Dir(os.Getenv("GIT_CONFIG_GLOBAL")), "gitconfig"), filepath.Join(filepath.Dir(os.Getenv("GIT_CONFIG_GLOBAL")), "excludes")} {
		if !recorded[path] {
			t.Errorf("PathsMatchedByGitIgnoreRules did not report the ignore rule source %s in %v", path, recorded)
		}
	}
}

func TestPathsMatchedByGitIgnoreRulesOutsideRepository(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFixture(t, root, ".gitignore", "dist/\n")
	got, err := PathsMatchedByGitIgnoreRules(t.Context(), root, []string{"dist/main.mjs"}, files.New(t.Context(), nil, nil), nil)
	if err != nil || got != nil {
		t.Fatalf("PathsMatchedByGitIgnoreRules = %v, %v; want no matches outside a repository", got, err)
	}
}

func TestPathsMatchedByGitIgnoreRulesWithoutPathsRunsNoGit(t *testing.T) {
	t.Parallel()
	query := func(context.Context, string, ...string) (gitcommand.Output, error) {
		t.Fatal("git ran without paths to check")
		return gitcommand.Output{}, nil
	}
	got, err := PathsMatchedByGitIgnoreRules(t.Context(), filepath.Join(t.TempDir(), "absent"), nil, files.New(t.Context(), nil, nil), query)
	if err != nil || got != nil {
		t.Fatalf("PathsMatchedByGitIgnoreRules = %v, %v; want no matches", got, err)
	}
}

func TestPathsMatchedByGitIgnoreRulesErrors(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, root string) context.Context
		want  error
	}{
		{"git unavailable", func(t *testing.T, root string) context.Context {
			t.Helper()
			gitFixture(t, root)
			t.Setenv("PATH", t.TempDir())
			return t.Context()
		}, nil},
		{"check-ignore failure", func(t *testing.T, root string) context.Context {
			t.Helper()
			gitFixture(t, root)
			seal(t, filepath.Join(root, ".gitignore"))
			return t.Context()
		}, nil},
		{"cancelled", func(t *testing.T, root string) context.Context {
			t.Helper()
			gitFixture(t, root)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			return ctx
		}, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
			root := t.TempDir()
			writeFixture(t, root, ".gitignore", "dist/\n")
			ctx := tc.setup(t, root)
			got, err := PathsMatchedByGitIgnoreRules(ctx, root, []string{"dist/main.mjs"}, files.New(t.Context(), nil, nil), nil)
			if err == nil || tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("PathsMatchedByGitIgnoreRules = %v, %v; want an error matching %v", got, err, tc.want)
			}
		})
	}
}

func TestGitCheckIgnoreExitStatus(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		output  gitcommand.Output
		err     error
		pattern gitIgnorePattern
		found   bool
		fails   bool
	}{
		{"ignored", gitcommand.Output{Stdout: []byte(".gitignore:1:dist/\tdist/main.mjs\n")}, nil, gitIgnorePattern{sourceFile: ".gitignore", pattern: "dist/"}, true, false},
		{"pattern with colons from a drive path", gitcommand.Output{Stdout: []byte("C:/Users/me/excludes:12:a:b\tdist/main.mjs\n")}, nil, gitIgnorePattern{sourceFile: "C:/Users/me/excludes", pattern: "a:b"}, true, false},
		{"output without a pattern source", gitcommand.Output{}, nil, gitIgnorePattern{}, false, true},
		{"not ignored", gitcommand.Output{}, gitExitStatusError(1), gitIgnorePattern{}, false, false},
		{"fatal", gitcommand.Output{Stderr: []byte("fatal: bad path\n")}, gitExitStatusError(128), gitIgnorePattern{}, false, true},
		{"exit 1 with a message", gitcommand.Output{Stderr: []byte("warning: unreadable\n")}, gitExitStatusError(1), gitIgnorePattern{}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var args []string
			git := gitRunner{ctx: t.Context(), root: "/repository", query: func(_ context.Context, _ string, arguments ...string) (gitcommand.Output, error) {
				args = arguments
				return tc.output, tc.err
			}}
			pattern, found, err := git.checkIgnore("dist/main.mjs")
			if pattern != tc.pattern || found != tc.found || (err != nil) != tc.fails {
				t.Fatalf("checkIgnore = %+v, %t, %v; want %+v, %t, failure %t", pattern, found, err, tc.pattern, tc.found, tc.fails)
			}
			if want := []string{"check-ignore", "-v", "--", "dist/main.mjs"}; !slices.Equal(args, want) {
				t.Fatalf("git arguments = %q, want %q", args, want)
			}
		})
	}
}

type gitExitStatusError int

func (e gitExitStatusError) Error() string { return "git exited" }
func (e gitExitStatusError) ExitCode() int { return int(e) }

func TestGitIgnorePatternSource(t *testing.T) {
	t.Parallel()
	top := filepath.Join(t.TempDir(), "repository")
	for _, tc := range []struct {
		name         string
		pattern      gitIgnorePattern
		ignores      bool
		fromWorkTree bool
	}{
		{"top-level .gitignore", gitIgnorePattern{sourceFile: ".gitignore", pattern: "dist/"}, true, true},
		{"nested .gitignore", gitIgnorePattern{sourceFile: "action/.gitignore", pattern: "*.gen.js"}, true, true},
		{"absolute .gitignore in the work tree", gitIgnorePattern{sourceFile: filepath.ToSlash(filepath.Join(top, ".gitignore")), pattern: "dist/"}, true, true},
		{"negated pattern", gitIgnorePattern{sourceFile: ".gitignore", pattern: "!important.log"}, false, true},
		{"info/exclude", gitIgnorePattern{sourceFile: ".git/info/exclude", pattern: "private/"}, true, false},
		{"core.excludesFile", gitIgnorePattern{sourceFile: filepath.ToSlash(filepath.Join(filepath.Dir(top), "excludes")), pattern: "global/"}, true, false},
		{".gitignore outside the work tree", gitIgnorePattern{sourceFile: filepath.ToSlash(filepath.Join(filepath.Dir(top), ".gitignore")), pattern: "global/"}, true, false},
	} {
		if got := tc.pattern.ignoresPath(); got != tc.ignores {
			t.Errorf("%s: ignoresPath = %t, want %t", tc.name, got, tc.ignores)
		}
		if got := tc.pattern.comesFromGitignoreFileInWorkTree(top); got != tc.fromWorkTree {
			t.Errorf("%s: comesFromGitignoreFileInWorkTree = %t, want %t", tc.name, got, tc.fromWorkTree)
		}
	}
}
