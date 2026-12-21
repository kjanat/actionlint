package github

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/model/availability"
	"actionlint.kjanat.dev/v2/internal/model/repository"
	gitremoterefs "github.com/kjanat/git-remote-refs"
)

type commitProbeOutcome uint8

const (
	commitUnverified commitProbeOutcome = iota
	commitVerified
	commitEvidenceInvalid
	commitObjectNotFound
)

const (
	gitTreeMode           = 0o40000
	gitRegularFileMode    = 0o100644
	gitExecutableFileMode = 0o100755
)

type restFallbackAfterListingError struct{ cause error }

func (f restFallbackAfterListingError) Error() string { return f.cause.Error() }
func (f restFallbackAfterListingError) Unwrap() error { return f.cause }

type verifiedActionRepository struct {
	id   repository.ID
	name string
}

// Two raw 404s identify a candidate. Only the complete action directory at the selected
// commit can prove that neither manifest exists and the Dockerfile is regular.
func (g *GitHub) confirmDockerfileAfterRawManifestMisses(ctx context.Context, ref actions.Reference, commit string, expectedID repository.ID, tagEligible bool) (string, repository.ID, *refListing, *availability.Unavailability, error) {
	failed, unresolved := availability.Failed(), availability.Inaccessible()
	peeled, found, err := g.peelRepositoryObject(ctx, ref.Repository(), commit)
	switch {
	case ctx.Err() != nil:
		return "", expectedID, nil, nil, ctx.Err()
	case err != nil:
		missing, err := gitObjectReadUnavailability(err)
		return "", expectedID, nil, missing, err
	case !found:
		return "", expectedID, nil, &unresolved, nil
	}
	if _, tagObject := peeled.Chain[0].(*gitremoterefs.Tag); tagObject {
		if !tagEligible {
			return "", expectedID, nil, &unresolved, nil
		}
		listing, missing, err := g.listings.getForRef(ctx, g, ref.Repository(), requiredRefListing, commit)
		return "", expectedID, listing, missing, err
	}
	root, isCommit := peeled.Target.(*gitremoterefs.Commit)
	if !isCommit {
		return "", expectedID, nil, &unresolved, nil
	}
	filename, missing, err := g.dockerfileOfActionDirectory(ctx, ref, root.Tree)
	if err != nil || missing != nil {
		return "", expectedID, nil, missing, err
	}
	if expectedID.IsZero() {
		return g.bindDockerfileEvidenceToObservedRepository(ctx, ref, commit, filename)
	}
	verified, missing, err := g.admittedRESTRepositoryIdentity(withRESTMetadataRequestOptions(ctx, "action"), ref)
	if err != nil || missing != nil {
		return "", expectedID, nil, missing, err
	}
	if expectedID.Conflicts(verified.id) || g.selections.repository(ref.Repository()).isReplaced() {
		return "", verified.id, nil, &failed, nil
	}
	return filename, verified.id, nil, nil, nil
}

func (g *GitHub) bindDockerfileEvidenceToObservedRepository(ctx context.Context, ref actions.Reference, commit, filename string) (string, repository.ID, *refListing, *availability.Unavailability, error) {
	ctx = withRESTMetadataRequestOptions(ctx, "action")
	observed, missing, err := g.admittedRESTRepositoryIdentity(ctx, ref)
	if err != nil || missing != nil {
		return "", repository.ID{}, nil, missing, err
	}
	if missing, err := g.admitMetadataReads(ctx, ref, 1); missing != nil || err != nil {
		missing, err = restReadUnavailability(ctx, missing, err)
		return "", observed.id, nil, missing, err
	}
	failed := availability.Failed()
	_, found, err := g.peelRepositoryObject(ctx, ref.Repository(), commit)
	switch {
	case ctx.Err() != nil:
		return "", observed.id, nil, nil, ctx.Err()
	case err != nil:
		missing, err := gitObjectReadUnavailability(err)
		return "", observed.id, nil, missing, err
	}
	if !found {
		return "", observed.id, nil, &failed, nil
	}
	if missing, err := g.recheckRepository(ctx, ref, observed); missing != nil || err != nil {
		return "", observed.id, nil, missing, err
	}
	return filename, observed.id, nil, nil, nil
}

func (g *GitHub) dockerfileOfActionDirectory(ctx context.Context, ref actions.Reference, rootTree string) (string, *availability.Unavailability, error) {
	owner, name, ok := splitRepository(ref.Repository())
	failed, unresolved := availability.Failed(), availability.Inaccessible()
	if !ok {
		return "", &failed, nil
	}
	ctx = g.withGitSmartHTTPRequestOptions(ctx)
	if err := g.acquireTransfer(ctx, nil); err != nil {
		return "", nil, err
	}
	defer g.requests.Release(1)
	filename := ""
	err := g.gitRemoteRefs.WithSession(ctx, gitSmartHTTPRepositoryURL(owner, name), func(session *gitremoterefs.Session) error {
		tree, directory := rootTree, ref.Directory()
		for {
			object, err := session.GetObject(tree)
			if err != nil {
				return err
			}
			entries, isTree := object.(*gitremoterefs.Tree)
			if !isTree {
				return nil
			}
			if directory == "" {
				filename = dockerfileWithoutManifest(entries.Entries)
				return nil
			}
			next, rest, _ := strings.Cut(directory, "/")
			entry, exists := treeEntryNamed(entries.Entries, next)
			if !exists || entry.Mode != gitTreeMode {
				return nil
			}
			tree, directory = entry.OID, rest
		}
	})
	switch {
	case ctx.Err() != nil:
		return "", nil, ctx.Err()
	case err != nil:
		return "", &failed, nil
	case filename == "":
		return "", &unresolved, nil
	}
	return filename, nil, nil
}

func gitObjectReadUnavailability(err error) (*availability.Unavailability, error) {
	failure, answered := errors.AsType[*gitremoterefs.Error](err)
	switch {
	case !answered:
		return nil, restFallbackAfterListingError{cause: fmt.Errorf("%w: %w", errEnvironment, err)}
	case failure.Status == 0:
		failed := availability.Failed()
		return &failed, nil
	case environmentStatus(failure.Status) != nil:
		return nil, restFallbackAfterListingError{cause: environmentStatus(failure.Status)}
	}
	return unavailableStatus(failure.Status), nil
}

func dockerfileWithoutManifest(entries []gitremoterefs.TreeEntry) string {
	for _, manifest := range []string{"action.yml", "action.yaml"} {
		if _, exists := treeEntryNamed(entries, manifest); exists {
			return ""
		}
	}
	for _, name := range []string{"Dockerfile", "dockerfile"} {
		if entry, exists := treeEntryNamed(entries, name); exists && (entry.Mode == gitRegularFileMode || entry.Mode == gitExecutableFileMode) {
			return name
		}
	}
	return ""
}

func treeEntryNamed(entries []gitremoterefs.TreeEntry, name string) (gitremoterefs.TreeEntry, bool) {
	for _, entry := range entries {
		if entry.Name == name {
			return entry, true
		}
	}
	return gitremoterefs.TreeEntry{}, false
}

func listingIdentifiesTagObject(listing *refListing, object string) bool {
	if !objectIDMatchesFormat(object, listing.objectFormat) {
		return listing.refs["refs/tags/"+object] != "" || listing.refs["refs/heads/"+object] != ""
	}
	_, tag := listing.peeled[object]
	return tag
}
