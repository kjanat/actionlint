package github

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"

	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/model/repository"
	gitremoterefs "github.com/kjanat/git-remote-refs"
)

type directoryRevision struct {
	name, commit string
	expected     repository.ID
}

type directoryBatches struct {
	mu      sync.Mutex
	pending map[directoryRevision]*directoryBatch
}

type directoryBatch struct {
	transferReady, done chan struct{}
	cancel              context.CancelFunc
	paths               map[*directoryLookup]struct{}
	err                 error
	tag                 bool
}

type directoryLookup struct {
	directory   string
	filename    string
	failed, tag bool
}

// Join only while the commit is being read. Later lookups, including the
// post-identity probe, must observe the repository again.
func (g *GitHub) lookupDirectory(ctx context.Context, ref actions.Reference, commit string, expected repository.ID) (directoryLookup, error) {
	if err := ctx.Err(); err != nil {
		return directoryLookup{}, err
	}
	key := directoryRevision{ref.Repository(), commit, expected}
	path := &directoryLookup{directory: ref.Directory()}
	batches := g.directories
	batches.mu.Lock()
	batch := batches.pending[key]
	if batch == nil {
		shared, cancel := context.WithCancel(context.WithoutCancel(ctx))
		batch = &directoryBatch{transferReady: make(chan struct{}), done: make(chan struct{}), cancel: cancel, paths: make(map[*directoryLookup]struct{})}
		batches.pending[key] = batch
		go g.readDirectories(shared, key, batch)
	}
	batch.paths[path] = struct{}{}
	if len(batch.paths) >= concurrentTransfers {
		delete(batches.pending, key)
	}
	batches.mu.Unlock()

	err := waitForTransferResult(ctx, batch.transferReady, batch.done)
	batches.mu.Lock()
	delete(batch.paths, path)
	if len(batch.paths) == 0 {
		batches.remove(key, batch)
		batch.cancel()
	}
	batches.mu.Unlock()
	if err != nil {
		return directoryLookup{}, err
	}
	path.tag = batch.tag
	return *path, batch.err
}

// remove runs under b.mu. A replacement batch may already own the same key.
func (b *directoryBatches) remove(key directoryRevision, batch *directoryBatch) {
	if b.pending[key] == batch {
		delete(b.pending, key)
	}
}

func (g *GitHub) readDirectories(ctx context.Context, key directoryRevision, batch *directoryBatch) {
	defer close(batch.done)
	defer batch.cancel()
	defer func() {
		b := g.directories
		b.mu.Lock()
		b.remove(key, batch)
		b.mu.Unlock()
	}()
	owner, name, ok := splitRepository(key.name)
	if !ok {
		batch.err = errors.New("invalid GitHub repository request")
		return
	}
	ctx = g.withGitSmartHTTPRequestOptions(ctx)
	if err := g.acquireTransfer(ctx, batch.transferReady); err != nil {
		batch.err = err
		return
	}
	defer g.requests.Release(1)
	batch.err = g.gitRemoteRefs.WithSession(ctx, gitSmartHTTPRepositoryURL(owner, name), func(session *gitremoterefs.Session) error {
		peeled, err := session.Peel(key.commit)
		if err != nil {
			if notOurRef(err, key.commit) {
				return nil
			}
			return err
		}

		if _, tag := peeled.Chain[0].(*gitremoterefs.Tag); tag {
			batch.tag = true
			return nil
		}
		if root, ok := peeled.Target.(*gitremoterefs.Commit); ok {
			b := g.directories
			b.mu.Lock()
			b.remove(key, batch)
			paths := slices.Collect(maps.Keys(batch.paths))
			b.mu.Unlock()
			walkDirectories(ctx, session.GetObjects, root.Tree, paths)
		}
		return nil
	})
}

type getTrees func(...string) ([]gitremoterefs.Object, error)

// Each level depends on the previous trees. Paths sharing a tree need one want.
func walkDirectories(ctx context.Context, get getTrees, root string, paths []*directoryLookup) {
	level := map[string][]*directoryLookup{root: paths}
	for len(level) > 0 && ctx.Err() == nil {
		next := make(map[string][]*directoryLookup)
		ids := slices.Sorted(maps.Keys(level))
		objects, err := get(ids...)
		split := len(ids) > 1 && retryTreesSeparately(err, ids)
		for i, id := range ids {
			var object gitremoterefs.Object
			if err == nil {
				object = objects[i]
			} else if split && ctx.Err() == nil {
				// A missing tree or an oversized combined pack need not hide a sibling.
				if one, readErr := get(id); readErr == nil {
					object = one[0]
				}
			}
			tree, ok := object.(*gitremoterefs.Tree)
			for _, path := range level[id] {
				if !ok {
					path.failed = object == nil
					continue
				}
				if path.directory == "" {
					path.filename = dockerfileWithoutManifest(tree.Entries)
					continue
				}
				name, rest, _ := strings.Cut(path.directory, "/")
				entry, exists := treeEntryNamed(tree.Entries, name)
				if exists && entry.Mode == gitTreeMode {
					path.directory = rest
					next[entry.OID] = append(next[entry.OID], path)
				}
			}
		}
		level = next
	}
}

// Retrying each path cannot repair a transport, authentication or framing failure.
func retryTreesSeparately(err error, ids []string) bool {
	failure, ok := errors.AsType[*gitremoterefs.Error](err)
	if !ok {
		return false
	}
	switch failure.Code {
	case gitremoterefs.CodeMissingObject, gitremoterefs.CodeLimitExceeded:
		return true
	case gitremoterefs.CodeRemote:
		return slices.ContainsFunc(ids, func(id string) bool { return notOurRef(err, id) })
	default:
		return false
	}
}
