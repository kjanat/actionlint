package github

import (
	"context"
	"sync"

	"actionlint.kjanat.dev/v2/internal/model/availability"
	"actionlint.kjanat.dev/v2/internal/model/repository"
)

const maxRememberedVerifiedCommits = 64

type commitOfRepository struct {
	repository repository.ID
	commit     string
}

type pendingCommitVerification struct {
	done           chan struct{}
	transferReady  chan struct{}
	cancel         context.CancelFunc
	waitingLookups int
	missing        *availability.Unavailability
	err            error
}

type verifiedCommitsOfRepositories struct {
	mu         sync.Mutex
	remembered map[commitOfRepository]struct{}
	pending    map[commitOfRepository]*pendingCommitVerification
}

func (v *verifiedCommitsOfRepositories) rememberedAsVerified(key commitOfRepository) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	_, remembered := v.remembered[key]
	return remembered
}

func (v *verifiedCommitsOfRepositories) rememberAsVerified(key commitOfRepository) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.remembered == nil {
		v.remembered = make(map[commitOfRepository]struct{})
	}
	if _, remembered := v.remembered[key]; !remembered && len(v.remembered) >= maxRememberedVerifiedCommits {
		for evicted := range v.remembered {
			delete(v.remembered, evicted)
			break
		}
	}
	v.remembered[key] = struct{}{}
}

func (v *verifiedCommitsOfRepositories) verifyOnceForConcurrentLookups(ctx context.Context, key commitOfRepository, read func(context.Context, chan<- struct{}) (*availability.Unavailability, error)) (*availability.Unavailability, error) {
	v.mu.Lock()
	call, joined := v.pending[key]
	if !joined {
		if v.pending == nil {
			v.pending = make(map[commitOfRepository]*pendingCommitVerification)
		}
		shared, cancel := context.WithCancel(context.WithoutCancel(ctx))
		call = &pendingCommitVerification{done: make(chan struct{}), transferReady: make(chan struct{}), cancel: cancel}
		v.pending[key] = call
		go func() {
			defer cancel()
			missing, err := read(shared, call.transferReady)
			v.mu.Lock()
			call.missing, call.err = missing, err
			if v.pending[key] == call {
				delete(v.pending, key)
			}
			v.mu.Unlock()
			close(call.done)
		}()
	}
	call.waitingLookups++
	v.mu.Unlock()
	if waitForTransferResult(ctx, call.transferReady, call.done) == nil {
		return call.missing, call.err
	}
	v.mu.Lock()
	call.waitingLookups--
	abandoned := call.waitingLookups == 0
	if abandoned && v.pending[key] == call {
		delete(v.pending, key)
	}
	v.mu.Unlock()
	if abandoned {
		call.cancel()
		<-call.done
	}
	return nil, ctx.Err()
}
