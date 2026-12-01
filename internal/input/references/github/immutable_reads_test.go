package github

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/model/availability"
)

func TestSiblingDockerfileActionsShareImmutableReads(t *testing.T) {
	t.Parallel()
	for _, concurrent := range []bool{false, true} {
		t.Run(fmt.Sprintf("concurrent=%t", concurrent), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				const repo = "api.github.com/repos/example/action"
				const rateLimit = "api.github.com/rate_limit"
				raw := "raw.githubusercontent.com/example/action/" + sha + "/"
				commit := repo + "/git/commits/" + sha
				rootSHA, alphaSHA, betaSHA := strings.Repeat("d", 40), strings.Repeat("e", 40), strings.Repeat("f", 40)
				root, alpha, beta := repo+"/git/trees/"+rootSHA, repo+"/git/trees/"+alphaSHA, repo+"/git/trees/"+betaSHA
				hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
					switch address := r.URL.Host + r.URL.RequestURI(); address {
					case raw + "alpha/action.yml", raw + "alpha/action.yaml", raw + "beta/action.yml", raw + "beta/action.yaml":
						return respond(r, http.StatusNotFound, rawText, ""), nil
					case rateLimit:
						return respond(r, http.StatusOK, "", fmt.Sprintf(`{"resources":{"core":{"remaining":8,"reset":%d}}}`, time.Now().Add(time.Hour).Unix())), nil
					case repo:
						return respond(r, http.StatusOK, "", `{"id":42,"full_name":"example/action"}`), nil
					case commit:
						if concurrent {
							time.Sleep(time.Second)
						}
						return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, sha, rootSHA)), nil
					case root:
						if concurrent {
							time.Sleep(time.Second)
						}
						return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"alpha","type":"tree","mode":"040000","sha":%q},{"path":"beta","type":"tree","mode":"040000","sha":%q}]}`, rootSHA, alphaSHA, betaSHA)), nil
					case alpha, beta:
						treeSHA := strings.TrimPrefix(address, repo+"/git/trees/")
						return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"Dockerfile","type":"blob","mode":"100644"}]}`, treeSHA)), nil
					default:
						t.Errorf("unexpected request %s", r.URL)
						return nil, errors.New("unexpected request")
					}
				}}
				client, err := New(Options{Transport: hosts})
				if err != nil {
					t.Fatal(err)
				}
				ctx, tracker := accounting.TrackRequests(t.Context())
				lookup := func(reference actions.Reference) {
					result, err := client.Lookup(ctx, reference)
					if err != nil || !result.IsDockerfileOnly() || result.Identity().Commit() != sha ||
						result.Identity().RepositoryID() != knownRepositoryID(t, 42) || result.Identity().Directory() != reference.Directory() {
						t.Errorf("%s = %+v, %v", reference.Directory(), result, err)
					}
				}
				first := ref(t, "example/action/alpha@"+sha)
				second := ref(t, "example/action/beta@"+sha)
				if concurrent {
					done := make(chan struct{})
					go func() {
						defer close(done)
						lookup(first)
					}()
					lookup(second)
					<-done
				} else {
					lookup(first)
					lookup(second)
				}
				want := []string{
					raw + "alpha/action.yml", raw + "alpha/action.yaml", raw + "beta/action.yml", raw + "beta/action.yaml",
					rateLimit, repo, repo, repo, repo, commit, root, alpha, beta,
				}
				got := hosts.recorded()
				slices.Sort(want)
				slices.Sort(got)
				if !slices.Equal(got, want) {
					t.Errorf("requests = %v, want %v", got, want)
				}
				quotas := tracker.Statistics().Quotas
				if len(quotas) != 1 || quotas[0].Remaining == nil || *quotas[0].Remaining != 0 {
					t.Errorf("quota = %+v, want exactly eight core requests", quotas)
				}
			})
		})
	}
}

func TestImmutableDockerfileReadsRespectRepositoryIdentityAndAnalysis(t *testing.T) {
	t.Parallel()
	const repo = "api.github.com/repos/example/action"
	const git = "github.com/example/action.git/info/refs?service=git-upload-pack"
	rootSHA := strings.Repeat("d", 40)
	commit, tree := repo+"/git/commits/"+sha, repo+"/git/trees/"+rootSHA
	raw := "raw.githubusercontent.com/example/action/" + sha + "/"
	id := uint64(42)
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host + r.URL.RequestURI() {
		case raw + "action.yml", raw + "action.yaml", git:
			return respond(r, http.StatusNotFound, rawText, ""), nil
		case repo:
			return respond(r, http.StatusOK, "", fmt.Sprintf(`{"id":%d,"full_name":"example/action"}`, id)), nil
		case commit:
			return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, sha, rootSHA)), nil
		case tree:
			return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"Dockerfile","type":"blob","mode":"100644"}]}`, rootSHA)), nil
		default:
			t.Errorf("unexpected request %s", r.URL)
			return nil, errors.New("unexpected request")
		}
	}}
	client, err := New(Options{Transport: hosts})
	if err != nil {
		t.Fatal(err)
	}
	spec := ref(t, "example/action@"+sha)
	var provider actions.Provider = client
	for _, scenario := range []string{"original repository", "same-name replacement", "new analysis"} {
		switch scenario {
		case "same-name replacement":
			id = 43
		case "new analysis":
			provider = client.WithResolver(&listingResolver{})
		}
		before := len(hosts.recorded())
		result, err := provider.Lookup(t.Context(), spec)
		if err != nil || !result.IsDockerfileOnly() || result.Identity().RepositoryID() != knownRepositoryID(t, id) {
			t.Errorf("%s: manifest = %+v, %v", scenario, result, err)
		}
		if requests := hosts.recorded()[before:]; !matchesPinnedProbeRequests(requests, []string{raw + "action.yml", raw + "action.yaml"}, []string{repo, commit}, []string{tree, repo}, false, false) {
			t.Errorf("%s: requests = %v", scenario, requests)
		}
	}
}

func TestInvalidImmutableReadsDoNotPoisonLaterEvidence(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		failure    string
		wantReason availability.Reason
		firstTrees int
	}{
		{failure: "wrong commit SHA", wantReason: availability.FailedReason},
		{failure: "wrong tree SHA", wantReason: availability.InaccessibleReason, firstTrees: 1},
		{failure: "failed tree read", wantReason: availability.DeniedReason, firstTrees: 1},
		{failure: "repository changed after tree read", wantReason: availability.FailedReason, firstTrees: 1},
	} {
		t.Run(tc.failure, func(t *testing.T) {
			t.Parallel()
			const repo = "api.github.com/repos/example/action"
			rootSHA := strings.Repeat("d", 40)
			commit, tree := repo+"/git/commits/"+sha, repo+"/git/trees/"+rootSHA
			raw := "raw.githubusercontent.com/example/action/" + sha + "/"
			first := true
			repoReads, commitReads, treeReads := 0, 0, 0
			hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
				switch r.URL.Host + r.URL.RequestURI() {
				case raw + "action.yml", raw + "action.yaml":
					return respond(r, http.StatusNotFound, rawText, ""), nil
				case repo:
					repoReads++
					id := 42
					if first && tc.failure == "repository changed after tree read" && repoReads == 2 {
						id = 43
					}
					return respond(r, http.StatusOK, "", fmt.Sprintf(`{"id":%d,"full_name":"example/action"}`, id)), nil
				case commit:
					commitReads++
					id := sha
					if first && tc.failure == "wrong commit SHA" {
						id = branchTip
					}
					return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, id, rootSHA)), nil
				case tree:
					treeReads++
					id := rootSHA
					if first {
						switch tc.failure {
						case "wrong tree SHA":
							id = branchTip
						case "failed tree read":
							return respond(r, http.StatusForbidden, "", ""), nil
						}
					}
					return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"Dockerfile","type":"blob","mode":"100644"}]}`, id)), nil
				default:
					t.Errorf("unexpected request %s", r.URL)
					return nil, errors.New("unexpected request")
				}
			}}
			client, err := New(Options{Transport: hosts})
			if err != nil {
				t.Fatal(err)
			}
			spec := ref(t, "example/action@"+sha)
			result, err := client.Lookup(t.Context(), spec)
			if err != nil || result.IsDockerfileOnly() || result.Reason() != tc.wantReason || commitReads != 1 || treeReads != tc.firstTrees {
				t.Errorf("first lookup = %+v, %v, requests = %v", result, err, hosts.recorded())
			}
			first = false
			result, err = client.Lookup(t.Context(), spec)
			if err != nil || !result.IsDockerfileOnly() || result.Identity().RepositoryID() != knownRepositoryID(t, 42) ||
				commitReads != 2 || treeReads != tc.firstTrees+1 {
				t.Errorf("second lookup = %+v, %v, requests = %v", result, err, hosts.recorded())
			}
		})
	}
}
