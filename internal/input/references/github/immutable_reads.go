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
	commits immutableReads[commitTreeObservation]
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
	cancel        context.CancelFunc
	consumers     int
	complete      bool
	result        immutableReadResult[T]
}

type immutableReadResult[T any] struct {
	value    T
	verified bool
	missing  *availability.Unavailability
	err      error
}

// A lease keeps a validated response reachable until the caller finishes its
// own repository identity check, even after the transfer has ended.
type immutableReadLease[T any] struct {
	reads *immutableReads[T]
	key   gitObjectKey
	entry *immutableRead[T]
}

func (r *immutableReads[T]) read(ctx context.Context, key gitObjectKey, fetch func(context.Context, chan<- struct{}) immutableReadResult[T]) (immutableReadResult[T], *immutableReadLease[T]) {
	for {
		r.mu.Lock()
		if err := ctx.Err(); err != nil {
			r.mu.Unlock()
			return immutableReadResult[T]{err: err}, nil
		}
		if value, ok := r.known[key]; ok {
			r.mu.Unlock()
			return immutableReadResult[T]{value: value, verified: true}, nil
		}
		entry, joined := r.pending[key]
		if !joined {
			if r.pending == nil {
				r.pending = make(map[gitObjectKey]*immutableRead[T])
			}
			// Requests keep the initiating caller's accounting. The consumers
			// control cancellation and track their own transfer wait.
			shared, cancel := context.WithCancel(context.WithoutCancel(ctx))
			entry = &immutableRead[T]{ready: make(chan struct{}), transferReady: make(chan struct{}), cancel: cancel}
			r.pending[key] = entry
			go r.load(shared, key, entry, fetch)
		}
		entry.consumers++
		r.mu.Unlock()

		lease := &immutableReadLease[T]{reads: r, key: key, entry: entry}
		if err := waitForTransferResult(ctx, entry.transferReady, entry.ready); err != nil {
			lease.release()
			return immutableReadResult[T]{err: err}, nil
		}
		if entry.result.verified {
			return entry.result, lease
		}
		lease.release()
		if !joined || !isQuotaRejection(entry.result.err) {
			return entry.result, nil
		}
		// Accounting rejected the request before it was sent. Retry with
		// this caller's quota and remaining work.
	}
}

func (r *immutableReads[T]) load(ctx context.Context, key gitObjectKey, entry *immutableRead[T], fetch func(context.Context, chan<- struct{}) immutableReadResult[T]) {
	defer entry.cancel()
	result := fetch(ctx, entry.transferReady)
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		result = immutableReadResult[T]{err: err}
	}
	if !result.verified && r.pending[key] == entry {
		delete(r.pending, key)
	}
	entry.result, entry.complete = result, true
	close(entry.ready)
}

func (l *immutableReadLease[T]) release() {
	if l == nil {
		return
	}
	r := l.reads
	r.mu.Lock()
	l.entry.consumers--
	last := l.entry.consumers == 0
	if last && r.pending[l.key] == l.entry {
		delete(r.pending, l.key)
	}
	cancel := last && !l.entry.complete
	if cancel {
		l.entry.cancel()
	}
	r.mu.Unlock()
	if cancel {
		<-l.entry.ready
	}
}

func (l *immutableReadLease[T]) remember() {
	if l == nil {
		return
	}
	r := l.reads
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.known[l.key]; ok {
		return
	}
	if len(r.known) == maxRememberedGitObjects {
		clear(r.known)
	}
	if r.known == nil {
		r.known = make(map[gitObjectKey]T)
	}
	r.known[l.key] = l.entry.result.value
}

type commitTreeObservation struct {
	tree    string
	outcome commitProbeOutcome
}

type verifiedGitObjects struct {
	commit *immutableReadLease[commitTreeObservation]
	trees  []*immutableReadLease[map[string]directoryEntry]
}

func (o *verifiedGitObjects) release() {
	o.commit.release()
	for _, tree := range o.trees {
		tree.release()
	}
}

func (o *verifiedGitObjects) remember() {
	o.commit.remember()
	for _, tree := range o.trees {
		tree.remember()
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
	err = session.CheckBatchQuota(request, count)
	if isQuotaRejection(err) {
		return nil, err
	}
	return unavailableBatch(ctx, err)
}

func (g *GitHub) readCommitTree(ctx context.Context, ref actions.Reference, id repository.ID, commit string, followingReads uint64, objects *verifiedGitObjects) (string, commitProbeOutcome, *availability.Unavailability, error) {
	result, lease := g.immutable.commits.read(ctx, gitObjectKey{id, commit}, func(ctx context.Context, transferReady chan<- struct{}) immutableReadResult[commitTreeObservation] {
		if followingReads != 0 {
			missing, err := g.admitMetadataReads(ctx, ref, followingReads+1)
			if missing != nil || err != nil {
				return immutableReadResult[commitTreeObservation]{missing: missing, err: err}
			}
		}
		tree, outcome, missing, err := g.verifiedCommitTree(ctx, ref, commit, transferReady)
		return immutableReadResult[commitTreeObservation]{
			value: commitTreeObservation{tree: tree, outcome: outcome}, verified: outcome == commitVerified && fullSHA1(tree), missing: missing, err: err,
		}
	})
	objects.commit = lease
	if result.verified && followingReads != 0 {
		// A remembered commit costs no request. Its remaining reads still need quota.
		if missing, err := g.admitMetadataReads(ctx, ref, followingReads); missing != nil || err != nil {
			missing, err = restReadUnavailability(ctx, missing, err)
			return "", commitUnverified, missing, err
		}
	}
	missing, err := restReadUnavailability(ctx, result.missing, result.err)
	return result.value.tree, result.value.outcome, missing, err
}

func (g *GitHub) readDirectory(ctx context.Context, ref actions.Reference, id repository.ID, treeSHA string, remainingReads uint64, objects *verifiedGitObjects) (map[string]directoryEntry, *availability.Unavailability, error) {
	result, lease := g.immutable.trees.read(ctx, gitObjectKey{id, treeSHA}, func(ctx context.Context, transferReady chan<- struct{}) immutableReadResult[map[string]directoryEntry] {
		// Include the remaining directory walk and final identity check before
		// spending quota. The caller has already traversed any remembered prefix.
		missing, err := g.admitMetadataReads(ctx, ref, remainingReads)
		if missing != nil || err != nil {
			return immutableReadResult[map[string]directoryEntry]{missing: missing, err: err}
		}
		data, missing, err := g.getWithTransferReady(ctx, repositoryURL(ref)+"/git/trees/"+treeSHA, false, transferReady)
		if missing != nil || err != nil {
			return immutableReadResult[map[string]directoryEntry]{missing: missing, err: err}
		}
		entries := verifiedDirectoryEntries(data, treeSHA)
		return immutableReadResult[map[string]directoryEntry]{value: entries, verified: entries != nil}
	})
	if lease != nil {
		if len(objects.trees) < maxRememberedGitObjects {
			objects.trees = append(objects.trees, lease)
		} else {
			// Retain the shared prefix. Beyond it the walk only needs the current map.
			lease.release()
		}
	}
	missing, err := restReadUnavailability(ctx, result.missing, result.err)
	return result.value, missing, err
}
