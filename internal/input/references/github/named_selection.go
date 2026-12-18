package github

import (
	"strings"
	"sync"

	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/model/availability"
	"actionlint.kjanat.dev/v2/internal/model/repository"
)

// Named selections outlive the bounded cache of decoded Git advertisements.
// Keep the resolver's request kind, which can affect its ref selection.
type namedSelectionKey struct {
	repository string
	ref        string
	kind       string
}

type namedSelection struct {
	resolverRepositoryID       repository.ID
	restConfirmedRepositoryID  repository.ID
	commit, object, observedAt string
	route                      actions.Route
}

type namedSelections struct {
	mu           sync.Mutex
	pinned       map[namedSelectionKey]namedSelection
	repositories map[string]*repositoryEvidence
}

func selectionKey(ref actions.Reference, kind string) namedSelectionKey {
	return namedSelectionKey{repository: strings.ToLower(ref.Repository()), ref: ref.Ref(), kind: kind}
}

func (s *namedSelections) lookup(ref actions.Reference, kind string) (namedSelection, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	selection, ok := s.pinned[selectionKey(ref, kind)]
	return selection, ok
}

func (s *namedSelections) pin(ref actions.Reference, kind string, candidate namedSelection) (namedSelection, bool) {
	if fullObjectID(ref.Ref()) && candidate.route.Object() {
		return candidate, true
	}
	key := selectionKey(ref, kind)
	s.mu.Lock()
	defer s.mu.Unlock()
	if chosen, ok := s.pinned[key]; ok {
		if chosen.resolverRepositoryID.Conflicts(candidate.resolverRepositoryID) {
			return namedSelection{}, false
		}
		if chosen.resolverRepositoryID.IsZero() && !candidate.resolverRepositoryID.IsZero() {
			chosen.resolverRepositoryID = candidate.resolverRepositoryID
			s.pinned[key] = chosen
		}
		return chosen, true
	}
	if s.pinned == nil {
		s.pinned = make(map[namedSelectionKey]namedSelection)
	}
	s.pinned[key] = candidate
	return candidate, true
}

func (s *namedSelections) bindRESTConfirmedRepositoryToSelectedCommit(ref actions.Reference, kind, commit string, id repository.ID) {
	key := selectionKey(ref, kind)
	s.mu.Lock()
	defer s.mu.Unlock()
	chosen, ok := s.pinned[key]
	if !ok || chosen.commit != commit || chosen.resolverRepositoryID.Conflicts(id) || chosen.restConfirmedRepositoryID.Conflicts(id) {
		return
	}
	chosen.restConfirmedRepositoryID = id
	s.pinned[key] = chosen
}

func (s *namedSelections) repository(name string) *repositoryEvidence {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := strings.ToLower(name)
	if s.repositories == nil {
		s.repositories = make(map[string]*repositoryEvidence)
	}
	if s.repositories[key] == nil {
		s.repositories[key] = &repositoryEvidence{}
	}
	return s.repositories[key]
}

type repositoryEvidence struct {
	mu       sync.Mutex
	observed repository.ID
	replaced bool
}

func (e *repositoryEvidence) observe(id repository.ID, sameName bool) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.replaced = e.replaced || !sameName || e.observed.Conflicts(id)
	if e.replaced {
		return false
	}
	e.observed = id
	return true
}

func (e *repositoryEvidence) compatible(id repository.ID) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.matches(id)
}

func (e *repositoryEvidence) hasObservedIdentity() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return !e.observed.IsZero()
}

func (e *repositoryEvidence) isReplaced() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.replaced
}

func (e *repositoryEvidence) accept(file repositoryFile, err error) (repositoryFile, error) {
	if err == nil && file.Available() && !e.compatible(file.identity.RepositoryID()) {
		return unavailableFile(availability.Failed()), nil
	}
	return file, err
}

// matches runs with e.mu held.
func (e *repositoryEvidence) matches(id repository.ID) bool {
	return !e.replaced && !e.observed.Conflicts(id)
}
