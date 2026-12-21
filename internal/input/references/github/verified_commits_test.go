package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/integrations/network"
	"actionlint.kjanat.dev/v2/internal/model/availability"
)

func TestRESTFallbackVerifiesACommitOnceForEveryDirectoryOfTheRepository(t *testing.T) {
	t.Parallel()
	const repo = "api.github.com/repos/example/action"
	var commitReads atomic.Int64
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host + r.URL.RequestURI() {
		case "raw.githubusercontent.com/example/action/" + sha + "/one/action.yml", "raw.githubusercontent.com/example/action/" + sha + "/one/action.yaml",
			"raw.githubusercontent.com/example/action/" + sha + "/two/action.yml", "raw.githubusercontent.com/example/action/" + sha + "/two/action.yaml":
			return respond(r, http.StatusNotFound, rawText, ""), nil
		case "github.com/example/action.git/info/refs?service=git-upload-pack":
			return respond(r, http.StatusServiceUnavailable, "", ""), nil
		case "api.github.com/rate_limit":
			return respond(r, http.StatusOK, "", `{"resources":{"core":{"remaining":60,"reset":4102444800}}}`), nil
		case repo:
			return respond(r, http.StatusOK, "", `{"id":42,"full_name":"example/action"}`), nil
		case repo + "/git/commits/" + sha:
			commitReads.Add(1)
			return respond(r, http.StatusOK, "", fmt.Sprintf(`{"sha":%q}`, sha)), nil
		case repo + "/contents/one/action.yml?ref=" + sha, repo + "/contents/two/action.yml?ref=" + sha:
			return respond(r, http.StatusOK, "", actionSource), nil
		}
		t.Errorf("unexpected request %s", r.URL)
		return nil, errors.New("unexpected request")
	}}
	client, err := New(Options{Transport: hosts})
	if err != nil {
		t.Fatal(err)
	}
	ctx, _ := accounting.TrackRequests(t.Context())
	for _, directory := range []string{"one", "two"} {
		manifest, err := client.Lookup(ctx, ref(t, "example/action/"+directory+"@"+sha))
		if err != nil || !manifest.Available() || manifest.Identity().Commit() != sha {
			t.Fatalf("%s: manifest = %v, %v", directory, manifest, err)
		}
	}
	if reads := commitReads.Load(); reads != 1 {
		t.Fatalf("commit reads = %d, want 1; requests = %v", reads, hosts.recorded())
	}
}

func TestConcurrentLookupsShareOneCommitVerification(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		verified := &verifiedCommitsOfRepositories{}
		key := commitOfRepository{repository: knownRepositoryID(t, 42), commit: sha}
		release := make(chan struct{})
		var reads atomic.Int64
		read := func(context.Context, chan<- struct{}) (*availability.Unavailability, error) {
			reads.Add(1)
			<-release
			return nil, nil
		}
		results := make(chan error, 2)
		for range 2 {
			go func() {
				missing, err := verified.verifyOnceForConcurrentLookups(t.Context(), key, read)
				if missing != nil {
					err = fmt.Errorf("missing %v", missing)
				}
				results <- err
			}()
		}
		synctest.Wait()
		close(release)
		for range 2 {
			if err := <-results; err != nil {
				t.Fatal(err)
			}
		}
		if got := reads.Load(); got != 1 {
			t.Fatalf("reads = %d, want 1", got)
		}
	})
}

func TestTheLastCancelledLookupCancelsTheSharedCommitVerification(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		verified := &verifiedCommitsOfRepositories{}
		key := commitOfRepository{repository: knownRepositoryID(t, 42), commit: sha}
		var reads, cancelledReads atomic.Int64
		read := func(ctx context.Context, _ chan<- struct{}) (*availability.Unavailability, error) {
			reads.Add(1)
			<-ctx.Done()
			cancelledReads.Add(1)
			return nil, ctx.Err()
		}
		ctx, cancel := context.WithCancel(t.Context())
		go cancel()
		if _, err := verified.verifyOnceForConcurrentLookups(ctx, key, read); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if reads.Load() != 1 || cancelledReads.Load() != 1 || len(verified.pending) != 0 {
			t.Fatalf("reads = %d, cancelled reads = %d, pending = %d", reads.Load(), cancelledReads.Load(), len(verified.pending))
		}
	})
}

func TestAWaitingLookupKeepsTheSharedCommitVerificationAfterAnotherCancels(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		verified := &verifiedCommitsOfRepositories{}
		key := commitOfRepository{repository: knownRepositoryID(t, 42), commit: sha}
		release := make(chan struct{})
		var cancelledReads atomic.Int64
		read := func(ctx context.Context, _ chan<- struct{}) (*availability.Unavailability, error) {
			select {
			case <-release:
				return nil, nil
			case <-ctx.Done():
				cancelledReads.Add(1)
				return nil, ctx.Err()
			}
		}
		leaving, leave := context.WithCancel(t.Context())
		left := make(chan error, 1)
		go func() {
			_, err := verified.verifyOnceForConcurrentLookups(leaving, key, read)
			left <- err
		}()
		synctest.Wait()
		staying := make(chan error, 1)
		go func() {
			_, err := verified.verifyOnceForConcurrentLookups(t.Context(), key, read)
			staying <- err
		}()
		synctest.Wait()
		leave()
		if err := <-left; !errors.Is(err, context.Canceled) {
			t.Fatalf("leaving lookup err = %v, want context.Canceled", err)
		}
		close(release)
		if err := <-staying; err != nil || cancelledReads.Load() != 0 {
			t.Fatalf("staying lookup err = %v, cancelled reads = %d", err, cancelledReads.Load())
		}
	})
}

func TestRememberedVerifiedCommitsStayWithinTheirLimit(t *testing.T) {
	t.Parallel()
	verified := &verifiedCommitsOfRepositories{}
	id := knownRepositoryID(t, 42)
	for i := range maxRememberedVerifiedCommits + 1 {
		verified.rememberAsVerified(commitOfRepository{repository: id, commit: fmt.Sprintf("%040x", i)})
	}
	latest := commitOfRepository{repository: id, commit: fmt.Sprintf("%040x", maxRememberedVerifiedCommits)}
	if len(verified.remembered) != maxRememberedVerifiedCommits || !verified.rememberedAsVerified(latest) {
		t.Fatalf("remembered %d commits, latest remembered = %t", len(verified.remembered), verified.rememberedAsVerified(latest))
	}
	if verified.rememberedAsVerified(commitOfRepository{repository: knownRepositoryID(t, 43), commit: latest.commit}) {
		t.Fatal("a commit verified for repository 42 counts for repository 43")
	}
}

func TestEveryLookupWaitingForASharedCommitVerificationExcludesTheTransferQueueFromItsBudget(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		client, err := New(Options{})
		if err != nil {
			t.Fatal(err)
		}
		if err := client.requests.Acquire(t.Context(), concurrentTransfers); err != nil {
			t.Fatal(err)
		}
		verified := &verifiedCommitsOfRepositories{}
		key := commitOfRepository{repository: knownRepositoryID(t, 42), commit: sha}
		read := func(ctx context.Context, transferReady chan<- struct{}) (*availability.Unavailability, error) {
			if err := client.acquireTransfer(ctx, transferReady); err != nil {
				return nil, err
			}
			client.requests.Release(1)
			return nil, nil
		}
		results := make(chan error, 2)
		for range 2 {
			go func() {
				ctx, stop := network.StartLookupBudget(t.Context(), time.Second)
				defer stop()
				_, err := verified.verifyOnceForConcurrentLookups(ctx, key, read)
				results <- err
			}()
		}
		synctest.Wait()
		time.Sleep(10 * time.Second)
		client.requests.Release(concurrentTransfers)
		for range 2 {
			if err := <-results; err != nil {
				t.Fatalf("lookup waiting in the transfer queue failed: %v", err)
			}
		}
	})
}
