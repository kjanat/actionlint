package results

import (
	"cmp"
	"slices"
	"strings"
)

type Artifact struct {
	ID, Name, Filename, ContentType, Digest string
	Size                                    int
	Location                                string
}

// Publish visits finalized artifacts after the jobs have ended. The host returns
// the local file path or browser object URL for the workflow report.
func (s *Service) Publish(write func(Artifact, []byte) (string, error)) ([]Artifact, error) {
	var published []Artifact
	for _, e := range s.entries {
		if e.kind != "artifact" || !e.committed {
			continue
		}
		name := e.name
		if e.mimeType == "application/zip" && !strings.HasSuffix(strings.ToLower(name), ".zip") {
			name += ".zip"
		}
		a := Artifact{ID: e.id, Name: e.name, Filename: name, ContentType: e.mimeType, Digest: "sha256:" + e.digest, Size: len(e.data)}
		location, err := write(a, e.data)
		if err != nil {
			return nil, err
		}
		a.Location = location
		published = append(published, a)
	}
	slices.SortFunc(published, func(a, b Artifact) int { return cmp.Compare(a.Name, b.Name) })
	return published, nil
}
