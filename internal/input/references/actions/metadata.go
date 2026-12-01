package actions

import (
	"slices"

	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/availability"
	"actionlint.kjanat.dev/v2/internal/model/repository"
)

type MetadataState string

const (
	MetadataAvailable   MetadataState = "available"
	MetadataUnavailable MetadataState = "unavailable"
	MetadataInvalid     MetadataState = "invalid"
)

// MetadataAvailability zero value is unavailable and not fetched.
type MetadataAvailability struct {
	state     MetadataState
	selection ReferenceSelection
	filename  string
	missing   availability.Unavailability
	problems  []actionmeta.MetadataProblem
}

func ManifestMetadataAvailability(manifest Manifest) MetadataAvailability {
	if !manifest.Available() {
		return MetadataAvailability{selection: manifest.Selection(), missing: manifest.missing}
	}
	return MetadataAvailability{state: MetadataAvailable, selection: manifest.Selection(), filename: manifest.Filename()}
}

func InvalidMetadata(manifest Manifest, problems []actionmeta.MetadataProblem) MetadataAvailability {
	if !manifest.Available() || len(problems) == 0 {
		return MissingMetadata(availability.Failed())
	}
	return MetadataAvailability{state: MetadataInvalid, selection: manifest.Selection(), filename: manifest.Filename(), problems: slices.Clone(problems)}
}

func MissingMetadata(reason availability.Unavailability) MetadataAvailability {
	return MetadataAvailability{missing: reason}
}

func (m MetadataAvailability) State() MetadataState {
	if m.state == "" {
		return MetadataUnavailable
	}
	return m.state
}

func (m MetadataAvailability) Reason() availability.Reason {
	if m.State() != MetadataUnavailable {
		return ""
	}
	return m.missing.Reason()
}
func (m MetadataAvailability) Selection() ReferenceSelection { return m.selection }
func (m MetadataAvailability) Problems() []actionmeta.MetadataProblem {
	return slices.Clone(m.problems)
}

func (m MetadataAvailability) ManifestPath() string {
	if m.filename == "" {
		return ""
	}
	if directory := m.selection.Identity().Directory(); directory != "" {
		return directory + "/" + m.filename
	}
	return m.filename
}

type Coverage struct {
	Reference    string
	Availability MetadataAvailability
}

type MetadataReport struct {
	Reference      string                       `json:"reference"`
	State          MetadataState                `json:"state"`
	Reason         availability.Reason          `json:"reason,omitempty"`
	DockerfileOnly bool                         `json:"dockerfile_only,omitempty"`
	Host           string                       `json:"host,omitempty"`
	Repository     string                       `json:"repository,omitempty"`
	RepositoryID   repository.ID                `json:"repository_id,omitzero"`
	Commit         string                       `json:"commit,omitempty"`
	Directory      string                       `json:"directory,omitempty"`
	ObservedAt     string                       `json:"observed_at,omitempty"`
	Manifest       string                       `json:"manifest,omitempty"`
	SelectedObject string                       `json:"selected_object,omitempty"`
	SelectedRef    string                       `json:"selected_ref,omitempty"`
	Problems       []actionmeta.MetadataProblem `json:"problems,omitempty"`
}

func (c Coverage) Report() MetadataReport {
	a := c.Availability
	s := a.Selection()
	i := s.Identity()
	reason := a.Reason()
	dockerfileOnly := reason == availability.DockerfileOnlyReason && i.Commit() != ""
	if reason == availability.DockerfileOnlyReason {
		reason = availability.NotFoundReason
	}
	return MetadataReport{Reference: c.Reference, State: a.State(), Reason: reason, DockerfileOnly: dockerfileOnly, Host: i.Host(), Repository: i.Repository(), RepositoryID: i.RepositoryID(), Commit: i.Commit(), Directory: i.Directory(), ObservedAt: s.ObservedAt(), Manifest: a.ManifestPath(), SelectedObject: s.Object(), SelectedRef: s.Route().Reference(), Problems: a.Problems()}
}
