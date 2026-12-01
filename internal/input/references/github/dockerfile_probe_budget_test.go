package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/gitwire"
)

func TestDockerfileCommitProbeLeavesTimeForAnnotatedTag(t *testing.T) {
	t.Parallel()
	for _, cancelAfter := range []time.Duration{0, time.Second, 6 * time.Second} {
		t.Run(fmt.Sprintf("cancel-after=%v", cancelAfter), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				ctx, cancelLookup := context.WithCancel(t.Context())
				defer cancelLookup()
				const repo = "api.github.com/repos/example/action"
				const git = "github.com/example/action.git/info/refs?service=git-upload-pack"
				tagRaw := "raw.githubusercontent.com/example/action/" + tagObject + "/"
				manifest := "raw.githubusercontent.com/example/action/" + sha + "/action.yml"
				start := time.Now()
				hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
					switch r.URL.Host + r.URL.RequestURI() {
					case tagRaw + "action.yml", tagRaw + "action.yaml":
						time.Sleep(10 * time.Second)
						return respond(r, 404, rawText, ""), nil
					case repo:
						if cancelAfter != 0 {
							timer := time.AfterFunc(cancelAfter, cancelLookup)
							defer timer.Stop()
						}
						<-r.Context().Done()
						return nil, r.Context().Err()
					case git:
						if got := time.Since(start); got != 25*time.Second {
							t.Errorf("Git started after %v, want 25s", got)
						}
						select {
						case <-time.After(2 * time.Second):
							return respond(r, 200, gitwire.ContentType, actionListing()), nil
						case <-r.Context().Done():
							return nil, r.Context().Err()
						}
					case manifest:
						time.Sleep(2 * time.Second)
						return respond(r, 200, rawText, actionSource), nil
					default:
						t.Errorf("unexpected request %s", r.URL)
						return nil, errors.New("unexpected request")
					}
				}}
				client := newListingClient(t, Options{Transport: hosts}, &listingResolver{})
				result, err := client.Lookup(ctx, ref(t, "example/action@"+tagObject))
				want := []string{tagRaw + "action.yml", tagRaw + "action.yaml", repo}
				if cancelAfter != 0 {
					if cancelAfter > 5*time.Second {
						want = append(want, git)
					}
					if !errors.Is(err, context.Canceled) {
						t.Errorf("lookup cancellation = %v", err)
					}
				} else {
					want = append(want, git, manifest)
					if err != nil || !result.Available() || result.Identity().Commit() != sha || result.Selection().Object() != tagObject || time.Since(start) != 29*time.Second {
						t.Errorf("peeled manifest = %+v, %v", result, err)
					}
				}
				if !slices.Equal(hosts.recorded(), want) {
					t.Errorf("requests = %v, want %v", hosts.recorded(), want)
				}
			})
		})
	}
}

func TestSlowDockerfileProbeCompletesWhenGitHasNoMatchingTag(t *testing.T) {
	t.Parallel()
	for _, resolver := range []bool{false, true} {
		t.Run(fmt.Sprintf("resolver=%t", resolver), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				const repo = "api.github.com/repos/example/action"
				const git = "github.com/example/action.git/info/refs?service=git-upload-pack"
				raw := "raw.githubusercontent.com/example/action/" + sha + "/"
				commit := repo + "/git/commits/" + sha
				treeSHA := strings.Repeat("d", 40)
				tree := repo + "/git/trees/" + treeSHA
				start := time.Now()
				repoReads := 0
				hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
					switch r.URL.Host + r.URL.RequestURI() {
					case raw + "action.yml", raw + "action.yaml":
						time.Sleep(6 * time.Second)
						return respond(r, 404, rawText, ""), nil
					case repo:
						repoReads++
						if repoReads == 1 {
							select {
							case <-time.After(12 * time.Second):
							case <-r.Context().Done():
								return nil, r.Context().Err()
							}
						}
						return respond(r, 200, "", `{"id":42,"full_name":"example/action"}`), nil
					case git:
						if elapsed := time.Since(start); elapsed != 21*time.Second {
							t.Errorf("Git started after %v, want 21s", elapsed)
						}
						return respond(r, 200, gitwire.ContentType, actionListing()), nil
					case commit:
						return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, sha, treeSHA)), nil
					case tree:
						return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"Dockerfile","type":"blob","mode":"100644"}]}`, treeSHA)), nil
					default:
						t.Errorf("unexpected request %s", r.URL)
						return nil, errors.New("unexpected request")
					}
				}}
				options := Options{Transport: hosts}
				var client *GitHub
				if resolver {
					client = newListingClient(t, options, &listingResolver{})
				} else {
					var err error
					client, err = New(options)
					if err != nil {
						t.Fatal(err)
					}
				}

				result, err := client.Lookup(t.Context(), ref(t, "example/action@"+sha))
				want := []string{raw + "action.yml", raw + "action.yaml", repo}
				if resolver {
					want = append(want, git)
				}
				want = append(want, commit, tree, repo)
				if err != nil || !result.IsDockerfileOnly() || result.Identity().Commit() != sha ||
					!slices.Equal(hosts.recorded(), want) || time.Since(start) != 24*time.Second {
					t.Fatalf("result=%+v err=%v requests=%v, want %v after 24s, elapsed=%v", result, err, hosts.recorded(), want, time.Since(start))
				}
			})
		})
	}
}
