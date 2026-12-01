package github

import (
	"context"
	"sync"

	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/model/availability"
	"actionlint.kjanat.dev/v2/internal/model/repository"
)

const maxRememberedGitObjects = 64

type gitObjectKey struct {
	repository repository.ID
	sha        string
}

type immutableGitObjects struct {
	commits immutableReads[string]
	trees   immutableReads[map[string]directoryEntry]
}

type immutableReads[T any] struct {
	mu      sync.Mutex
	known   map[gitObjectKey]T
	pending map[gitObjectKey]*immutableRead[T]
}

type immutableRead[T any] struct {
	ready         chan struct{}
	transferReady chan struct{}
	value         T
	verified      bool
}

// Concurrent callers can share a validated object response. A caller still
// has to confirm its own repository identity before remembering the response.
func (r *immutableReads[T]) read(ctx context.Context, key gitObjectKey, fetch func(chan<- struct{}) (T, bool)) (T, bool, error) {
	for {
		r.mu.Lock()
		if err := ctx.Err(); err != nil {
			r.mu.Unlock()
			var zero T
			return zero, false, err
		}
		if value, ok := r.known[key]; ok {
			r.mu.Unlock()
			return value, true, nil
		}
		if pending := r.pending[key]; pending != nil {
			r.mu.Unlock()
			if err := waitForTransferResult(ctx, pending.transferReady, pending.ready); err != nil {
				var zero T
				return zero, false, err
			}
			if pending.verified {
				return pending.value, true, nil
			}
			continue
		}
		pending := &immutableRead[T]{ready: make(chan struct{}), transferReady: make(chan struct{})}
		if r.pending == nil {
			r.pending = make(map[gitObjectKey]*immutableRead[T])
		}
		r.pending[key] = pending
		r.mu.Unlock()

		value, verified := fetch(pending.transferReady)
		r.mu.Lock()
		pending.value, pending.verified = value, verified && ctx.Err() == nil
		delete(r.pending, key)
		close(pending.ready)
		r.mu.Unlock()
		return value, verified, ctx.Err()
	}
}

func (r *immutableReads[T]) remember(key gitObjectKey, value T) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.known[key]; ok {
		return
	}
	if len(r.known) == maxRememberedGitObjects {
		clear(r.known)
	}
	if r.known == nil {
		r.known = make(map[gitObjectKey]T)
	}
	r.known[key] = value
}

type verifiedGitObjects struct {
	repository       repository.ID
	commit, rootTree string
	trees            map[string]map[string]directoryEntry
}

func (g *GitHub) rememberGitObjects(objects verifiedGitObjects) {
	if fullSHA1(objects.rootTree) {
		g.immutable.commits.remember(gitObjectKey{objects.repository, objects.commit}, objects.rootTree)
	}
	for sha, entries := range objects.trees {
		g.immutable.trees.remember(gitObjectKey{objects.repository, sha}, entries)
	}
}

func (g *GitHub) admitMetadataReads(ctx context.Context, ref actions.Reference, count uint64) (*availability.Unavailability, error) {
	session := accounting.RequestTrackerFromContext(ctx)
	if session == nil {
		return nil, nil
	}
	request, err := g.request(ctx, repositoryURL(ref), false)
	if err != nil {
		return nil, err
	}
	return admitBatch(ctx, session, request, count)
}

func (g *GitHub) readCommitTree(ctx context.Context, ref actions.Reference, id repository.ID, commit string, followingReads uint64) (string, commitProbeOutcome, *availability.Unavailability, error) {
	var outcome commitProbeOutcome
	var missing *availability.Unavailability
	var err error
	tree, verified, waitErr := g.immutable.commits.read(ctx, gitObjectKey{id, commit}, func(transferReady chan<- struct{}) (string, bool) {
		if followingReads != 0 {
			missing, err = g.admitMetadataReads(ctx, ref, followingReads+1)
			if missing != nil || err != nil {
				return "", false
			}
		}
		var tree string
		tree, outcome, missing, err = g.verifiedCommitTree(ctx, ref, commit, transferReady)
		return tree, outcome == commitVerified && fullSHA1(tree)
	})
	if waitErr != nil {
		return "", commitUnverified, nil, waitErr
	}
	if !verified {
		return tree, outcome, missing, err
	}
	if followingReads != 0 {
		// A remembered commit costs no request. Its remaining reads still need quota.
		if missing, err := g.admitMetadataReads(ctx, ref, followingReads); missing != nil || err != nil {
			return "", commitUnverified, missing, err
		}
	}
	return tree, commitVerified, nil, nil
}

func (g *GitHub) readDirectory(ctx context.Context, ref actions.Reference, id repository.ID, treeSHA string, remainingReads uint64) (map[string]directoryEntry, *availability.Unavailability, error) {
	var missing *availability.Unavailability
	var err error
	entries, _, waitErr := g.immutable.trees.read(ctx, gitObjectKey{id, treeSHA}, func(transferReady chan<- struct{}) (map[string]directoryEntry, bool) {
		// Include the remaining directory walk and final identity check before
		// spending quota. The caller has already traversed any remembered prefix.
		missing, err = g.admitMetadataReads(ctx, ref, remainingReads)
		if missing != nil || err != nil {
			return nil, false
		}
		var data []byte
		data, missing, err = g.getWithTransferReady(ctx, repositoryURL(ref)+"/git/trees/"+treeSHA, false, transferReady)
		if missing != nil || err != nil {
			return nil, false
		}
		entries := verifiedDirectoryEntries(data, treeSHA)
		return entries, entries != nil
	})
	if waitErr != nil {
		return nil, nil, waitErr
	}
	return entries, missing, err
}
