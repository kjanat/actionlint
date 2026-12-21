package github

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/integrations/network"
)

func TestPinnedCommitStillVerifiedWhenQuotaUnknownAndListingTimesOut(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const repo = "api.github.com/repos/example/action"
		const git = "github.com/example/action.git/info/refs?service=git-upload-pack"
		const rateLimit = "api.github.com/rate_limit"
		raw := "raw.githubusercontent.com/example/action/" + sha + "/"
		commit := repo + "/git/commits/" + sha
		treeSHA := strings.Repeat("d", 40)
		tree := repo + "/git/trees/" + treeSHA
		start := time.Now()
		hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
			switch r.URL.Host + r.URL.RequestURI() {
			case raw + "action.yml", raw + "action.yaml":
				return respond(r, 404, rawText, ""), nil
			case rateLimit:
				return respond(r, 200, "", "{}"), nil
			case git:
				<-r.Context().Done()
				return nil, r.Context().Err()
			case repo:
				return respond(r, 200, "", `{"id":42,"full_name":"example/action"}`), nil
			case repo + "/contents/action.yml?ref=" + sha, repo + "/contents/action.yaml?ref=" + sha:
				return respond(r, 404, "", ""), nil
			case commit:
				return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, sha, treeSHA)), nil
			case tree:
				return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"Dockerfile","type":"blob","mode":"100644"}]}`, treeSHA)), nil
			default:
				t.Errorf("unexpected request %s", r.URL)
				return nil, errors.New("unexpected request")
			}
		}}
		client := newListingClient(t, Options{Transport: hosts}, &listingResolver{})
		ctx, _ := accounting.TrackRequests(t.Context())
		result, err := client.Lookup(ctx, ref(t, "example/action@"+sha))
		if err != nil || !result.IsDockerfileOnly() || result.Identity().Commit() != sha || time.Since(start) != client.client.Timeout {
			t.Errorf("verified commit after listing timeout = %+v, %v, elapsed %v", result, err, time.Since(start))
		}
		before := []string{raw + "action.yml", raw + "action.yaml"}
		rest := []string{rateLimit, repo, commit}
		after := []string{repo + "/contents/action.yml?ref=" + sha, repo + "/contents/action.yaml?ref=" + sha, tree, repo}
		if !matchesPinnedProbeRequests(hosts.recorded(), before, rest, after, true, false) {
			t.Errorf("unexpected requests: %v", hosts.recorded())
		}
	})
}

func TestPinnedProbesPauseWhileTransfersAreQueued(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const repo = "api.github.com/repos/example/action"
		const git = "github.com/example/action.git/info/refs?service=git-upload-pack"
		treeSHA := strings.Repeat("d", 40)
		hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
			switch r.URL.Host + r.URL.RequestURI() {
			case repo:
				return respond(r, 200, "", `{"id":42,"full_name":"example/action"}`), nil
			case repo + "/git/commits/" + sha:
				return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"tree":{"sha":%q}}`, sha, treeSHA)), nil
			case repo + "/git/trees/" + treeSHA:
				return respond(r, 200, "", fmt.Sprintf(`{"sha":%q,"truncated":false,"tree":[{"path":"Dockerfile","type":"blob","mode":"100644"}]}`, treeSHA)), nil
			case git:
				return respond(r, 404, "", ""), nil
			default:
				t.Errorf("unexpected request %s", r.URL)
				return nil, errors.New("unexpected request")
			}
		}}
		client := newListingClient(t, Options{Transport: hosts}, &listingResolver{})
		if err := client.requests.Acquire(t.Context(), concurrentTransfers); err != nil {
			t.Fatal(err)
		}
		ctx, stop := network.StartLookupBudget(t.Context(), 5*time.Second)
		defer stop()
		result := make(chan error, 1)
		request := ref(t, "example/action@"+sha)
		repositoryID := knownRepositoryID(t, 42)
		go func() {
			filename, id, listing, missing, err := client.confirmDockerfileAfterRawManifestMisses(ctx, request, sha, repositoryID, true)
			if filename != "Dockerfile" || id != repositoryID || listing != nil || missing != nil || err != nil {
				result <- fmt.Errorf("verification = %q, %v, listing=%t, missing=%v, error=%w", filename, id, listing != nil, missing, err)
				return
			}
			result <- nil
		}()
		synctest.Wait()
		time.Sleep(time.Minute)
		if ctx.Err() != nil || len(hosts.recorded()) != 0 {
			t.Errorf("queued probes consumed the budget or issued requests: %v, %v", ctx.Err(), hosts.recorded())
		}
		client.requests.Release(concurrentTransfers)
		if err := <-result; err != nil {
			t.Fatal(err)
		}
	})
}
