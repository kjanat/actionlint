package github

import (
	"context"
	"fmt"

	"actionlint.kjanat.dev/v2/internal/input/references"
)

// ReferenceCollisionPolicy controls reporting, not GitHub ref precedence.
type ReferenceCollisionPolicy uint8

const (
	// ReferenceCollisionWarnDifferent reports matching refs with different terminal objects.
	// It is the default.
	ReferenceCollisionWarnDifferent ReferenceCollisionPolicy = iota
	// ReferenceCollisionIgnore disables collision reporting.
	ReferenceCollisionIgnore
	// ReferenceCollisionWarnAll also reports matching refs with the same terminal object.
	ReferenceCollisionWarnAll
)

type refCandidate struct{ name, id string }

// referenceCollision records terminal object IDs rather than tag object IDs.
// Keep the observation separate from diagnostic formatting.
type referenceCollision struct {
	selected, alternate refCandidate
}

func (c referenceCollision) message(request references.Request) string {
	return fmt.Sprintf("Ambiguous GitHub reference %s@%s: %s resolves to %s and takes precedence over %s (%s)", request.Repository, request.Ref, c.selected.name, c.selected.id, c.alternate.name, c.alternate.id)
}

func (p ReferenceCollisionPolicy) collisions(ctx context.Context, session *listingSession, result references.ResolutionRecord, alternatives []refCandidate) []referenceCollision {
	if p == ReferenceCollisionIgnore {
		return nil
	}
	selected := refCandidate{result.SelectedRef, result.Commit}
	if selected.id == "" {
		selected.id = result.Tree
	}
	var collisions []referenceCollision
	for _, alternate := range alternatives {
		if alternate.id == result.SelectedObject {
			alternate.id = selected.id
		} else {
			object, found, err := session.Object(ctx, alternate.id)
			if err != nil || !found {
				// An unavailable alternative does not change the selected revision.
				continue
			}
			switch object := object.(type) {
			case references.RepositoryPeeledTag:
				alternate.id = object.Commit
			case references.RepositoryPeeledTreeTag:
				alternate.id = object.Tree
			}
		}
		if p == ReferenceCollisionWarnAll || alternate.id != selected.id {
			collisions = append(collisions, referenceCollision{selected, alternate})
		}
	}
	return collisions
}
