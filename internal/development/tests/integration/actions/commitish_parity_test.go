package actions_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/input/references/github"
	"actionlint.kjanat.dev/v2/internal/plugins/pluginexecution/component"
)

type commitishParityTransport func(*http.Request) (*http.Response, error)

func (f commitishParityTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNativeGitHubResolverMatchesCommitish(t *testing.T) {
	t.Parallel()
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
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
			width := 40
			if format == "sha256" {
				width = 64
			}
			commit, other, tag, tree, treeTag := strings.Repeat("a", width), strings.Repeat("b", width), strings.Repeat("c", width), strings.Repeat("d", width), strings.Repeat("e", width)
			packet := func(payload string) string { return fmt.Sprintf("%04x%s", len(payload)+4, payload) }
			advertisement := packet("# service=git-upload-pack\n") + "0000" +
				packet(commit+" HEAD\x00object-format="+format+"\n") +
				packet(commit+" refs/heads/shared\n") +
				packet(other+" refs/heads/main\n") +
				packet(other+" refs/tags/heads/shared\n") +
				packet(other+" refs/heads/v1\n") +
				packet(tag+" refs/tags/v1\n") +
				packet(commit+" refs/tags/v1^{}\n") +
				packet(other+" refs/tags/refs/heads/shared\n") +
				packet(tree+" refs/tags/tree\n") +
				packet(treeTag+" refs/tags/tree-tag\n") +
				packet(tree+" refs/tags/tree-tag^{}\n") + "0000"
			provider, err := github.New(github.Options{Transport: commitishParityTransport(func(r *http.Request) (*http.Response, error) {
				status, body, contentType := http.StatusOK, "", "application/json"
				switch {
				case r.URL.Host == "github.com" && r.Method == http.MethodGet:
					body, contentType = advertisement, "application/x-git-upload-pack-advertisement"
				case r.URL.Path == "/repos/example/action/git/commits/"+tree:
					status = http.StatusNotFound
				case r.URL.Path == "/repos/example/action/git/trees/"+tree:
					body = fmt.Sprintf(`{"sha":%q}`, tree)
				default:
					return nil, fmt.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{contentType}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			native := references.BindRepositoryAccess(provider.DefaultResolver(), provider)
			bundled := references.BindRepositoryAccess(plugin, provider)
			for _, tc := range []struct {
				kind, ref, selected, commit, tree string
				fail                              bool
			}{
				{"action", "v1", "refs/tags/v1", commit, "", false},
				{"workflow", "v1", "refs/tags/v1", commit, "", false},
				{"action", "heads/shared", "refs/heads/shared", commit, "", false},
				{"workflow", "heads/shared", "refs/tags/heads/shared", other, "", false},
				{"action", "refs/heads/shared", "refs/heads/shared", commit, "", false},
				{"workflow", "refs/heads/shared", "", "", "", true},
				{"action", "HEAD", "HEAD", commit, "", false},
				{"workflow", "HEAD", "", "", "", true},
				{"action", strings.ToUpper(commit), "", commit, "", false},
				{"workflow", strings.ToUpper(commit), "", "", "", true},
				{"workflow", commit, "", commit, "", false},
				{"action", tag, "", commit, "", false},
				{"workflow", tag, "", "", "", true},
				{"workflow", "tree", "refs/tags/tree", "", tree, false},
				{"workflow", "tree-tag", "refs/tags/tree-tag", "", tree, false},
				{"action", "tree", "", "", "", true},
				{"action", "tree-tag", "", "", "", true},
				{"workflow", tree, "", "", "", true},
				{"workflow", treeTag, "", "", "", true},
				{"action", "shared~1", "", "", "", true},
			} {
				t.Run(tc.kind+"/"+tc.ref, func(t *testing.T) {
					// The bundled plugin session is shared within each format.
					request := references.Request{Version: 1, Repository: "example/action", Kind: tc.kind, Ref: tc.ref}
					got, err := native.Resolve(t.Context(), request)
					if (err != nil) != tc.fail || !tc.fail && (got.Commit != tc.commit || got.Tree != tc.tree || got.SelectedRef != tc.selected) {
						t.Fatalf("native = %+v, %v; expected %+v", got, err, tc)
					}
					// Compare SHA-1 against the bundled plugin.
					if format == "sha1" {
						old, oldErr := bundled.Resolve(t.Context(), request)
						if (oldErr != nil) != (err != nil) || err == nil && (old.Commit != got.Commit || old.Tree != got.Tree || old.SelectedObject != got.SelectedObject || old.SelectedRef != got.SelectedRef) {
							t.Fatalf("Commitish = %+v, %v; native = %+v, %v", old, oldErr, got, err)
						}
					}
				})
			}
		})
	}
}
