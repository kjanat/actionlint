package github

import (
	"strings"
	"sync"

	"actionlint.kjanat.dev/v2/internal/input/references/actions"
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
	repositoryID               repository.ID
	commit, object, observedAt string
	route                      actions.Route
	rest                       bool
}

type namedSelections struct {
	mu     sync.Mutex
	pinned map[namedSelectionKey]namedSelection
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
	if fullSHA1(ref.Ref()) {
		return candidate, true
	}
	key := selectionKey(ref, kind)
	s.mu.Lock()
	defer s.mu.Unlock()
	if chosen, ok := s.pinned[key]; ok {
		if chosen.repositoryID.Conflicts(candidate.repositoryID) {
			return namedSelection{}, false
		}
		if chosen.repositoryID.IsZero() && !candidate.repositoryID.IsZero() {
			chosen.repositoryID = candidate.repositoryID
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

// A cached manifest or a live Dockerfile check can supply a repository ID
// that the original named resolver did not know.
func (s *namedSelections) confirmRepository(ref actions.Reference, kind string, id repository.ID) bool {
	if id.IsZero() || fullSHA1(ref.Ref()) {
		return true
	}
	key := selectionKey(ref, kind)
	s.mu.Lock()
	defer s.mu.Unlock()
	if chosen, ok := s.pinned[key]; ok {
		if chosen.repositoryID.Conflicts(id) {
			return false
		}
		if chosen.repositoryID.IsZero() {
			chosen.repositoryID = id
			s.pinned[key] = chosen
		}
	}
	return true
}
