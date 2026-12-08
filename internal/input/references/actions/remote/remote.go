// Package remote shares provider metadata within one analysis request.
package remote

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"

	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/input/references/remotecontent"
	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/availability"
	"actionlint.kjanat.dev/v2/internal/model/calls/callreferences"
	"actionlint.kjanat.dev/v2/internal/model/repository"
)

type (
	repositoryKey struct {
		host string
		id   uint64
	}
	location struct{ host, name string }
)

type Service struct {
	provider actions.Provider
	store    *remotecontent.Store[actions.Reference, ActionInspection, actionmeta.DefinitionInspection]
	// mu guards the repository names, IDs, and display references seen during this request.
	mu         sync.Mutex
	names      map[repositoryKey]string
	identities map[location]repository.ID
	specs      map[actions.Reference]string
}

func New(provider actions.Provider) *Service {
	return &Service{
		provider:   provider,
		store:      remotecontent.New[actions.Reference, ActionInspection](actionmeta.InspectDefinition),
		names:      make(map[repositoryKey]string),
		identities: make(map[location]repository.ID),
		specs:      make(map[actions.Reference]string),
	}
}

type ActionInspection struct {
	manifest     actions.Manifest
	definition   actionmeta.Definition
	availability actions.MetadataAvailability
}

func (r ActionInspection) DockerfileOnly() bool                       { return r.manifest.IsDockerfileOnly() }
func (r ActionInspection) Definition() actionmeta.Definition          { return r.definition }
func (r ActionInspection) Availability() actions.MetadataAvailability { return r.availability }
func (r ActionInspection) Manifest() (actions.Manifest, bool)         { return r.manifest.Value() }

// Lookup validates references even when metadata fetching is disabled.
func (s *Service) Lookup(ctx context.Context, spec string) (actionmeta.Definition, error) {
	result, err := s.Inspect(ctx, spec)
	return result.definition, err
}

func (s *Service) Inspect(ctx context.Context, spec string) (ActionInspection, error) {
	if err := ctx.Err(); err != nil {
		return ActionInspection{}, err
	}
	reference, err := actions.ParseReference("github.com", spec)
	if err != nil {
		// Syntax rules own malformed references.
		return ActionInspection{}, ctx.Err()
	}
	if s == nil {
		return ActionInspection{availability: actions.MissingMetadata(availability.LookupDisabled())}, nil
	}
	if _, hostedURL := callreferences.ParseRepositoryURL(spec); hostedURL {
		s.mu.Lock()
		if existing, exists := s.specs[reference]; !exists || spec < existing {
			s.specs[reference] = spec
		}
		s.mu.Unlock()
	}
	return s.store.Acquire(ctx, reference, func(ctx context.Context) (ActionInspection, error) {
		return s.fetch(ctx, reference)
	})
}

func (s *Service) fetch(ctx context.Context, reference actions.Reference) (ActionInspection, error) {
	if s.provider == nil {
		return ActionInspection{availability: actions.MissingMetadata(availability.LookupDisabled())}, nil
	}
	result, err := s.provider.Lookup(ctx, reference)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return ActionInspection{}, context.Canceled
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return ActionInspection{}, context.DeadlineExceeded
		}
		// Provider failures mean unavailable metadata, and cancellation stays fatal.
		return ActionInspection{availability: actions.MissingMetadata(availability.Failed())}, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return ActionInspection{}, err
	}
	if missing, unavailable := result.Unavailability(); unavailable && missing.Reason() != availability.DockerfileOnlyReason {
		return ActionInspection{availability: actions.MissingMetadata(missing)}, nil
	}
	manifest := result
	identity := manifest.Identity()
	if identity.Commit() == "" || identity.Host() != reference.Host() || !strings.EqualFold(identity.Repository(), reference.Repository()) || identity.Directory() != reference.Directory() {
		return ActionInspection{}, errors.New("remote action provider returned a foreign manifest identity")
	}
	if manifest.Selection().Request() != reference {
		return ActionInspection{}, errors.New("remote action provider returned a selection for another request")
	}
	if err := s.admitRepository(identity); err != nil {
		return ActionInspection{}, err
	}
	location := remotecontent.Location{Host: identity.Host(), Repository: identity.Repository(), Commit: identity.Commit(), Path: identity.Directory()}
	if manifest.IsDockerfileOnly() {
		if !s.store.ConfirmAbsent(location) {
			return ActionInspection{}, errors.New("remote action provider changed content for one immutable identity")
		}
		return ActionInspection{manifest: manifest, definition: actionmeta.DockerfileOnlyDefinition(), availability: actions.ManifestMetadataAvailability(manifest)}, nil
	}
	inspection, unchanged := s.store.Parse(remotecontent.Content{Location: location, Name: manifest.Filename(), Bytes: manifest.Content()})
	if !unchanged {
		return ActionInspection{}, errors.New("remote action provider changed content for one immutable identity")
	}
	return inspected(manifest, inspection), nil
}

func (s *Service) admitRepository(identity actions.Identity) error {
	id, known := identity.RepositoryID().Value()
	if !known {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	name := location{host: identity.Host(), name: strings.ToLower(identity.Repository())}
	repository := repositoryKey{host: identity.Host(), id: id}
	if previous, exists := s.names[repository]; exists && !strings.EqualFold(previous, identity.Repository()) {
		return errors.New("remote action repository name changed during analysis")
	}
	if previous, exists := s.identities[name]; exists && previous.Conflicts(identity.RepositoryID()) {
		return errors.New("remote action repository identity changed during analysis")
	}
	s.names[repository], s.identities[name] = identity.Repository(), identity.RepositoryID()
	return nil
}

func inspected(manifest actions.Manifest, inspection actionmeta.DefinitionInspection) ActionInspection {
	if definition, valid := inspection.Definition(); valid {
		return ActionInspection{manifest: manifest, definition: allowReviewedAdditionalInputs(manifest, definition), availability: actions.ManifestMetadataAvailability(manifest)}
	}
	var problems []actionmeta.MetadataProblem
	manifestPath := manifest.Filename()
	if manifest.Identity().Directory() != "" {
		manifestPath = manifest.Identity().Directory() + "/" + manifestPath
	}
	for _, problem := range inspection.Problems() {
		problem.Path = manifestPath
		problems = append(problems, problem)
	}
	return ActionInspection{manifest: manifest, availability: actions.InvalidMetadata(manifest, problems)}
}

func (s *Service) Coverage() []actions.Coverage {
	if s == nil {
		return nil
	}
	results := s.store.Results()
	s.mu.Lock()
	specs := make(map[actions.Reference]string, len(s.specs))
	maps.Copy(specs, s.specs)
	s.mu.Unlock()
	coverage := make([]actions.Coverage, 0, len(results))
	for ref, result := range results {
		display := specs[ref]
		if display == "" {
			display = ref.Repository()
			if ref.Directory() != "" {
				display += "/" + ref.Directory()
			}
			display += "@" + ref.Ref()
		}
		coverage = append(coverage, actions.Coverage{Reference: display, Availability: result.availability})
	}
	slices.SortFunc(coverage, func(a, b actions.Coverage) int { return strings.Compare(a.Reference, b.Reference) })
	return coverage
}
