package github

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/integrations/network"
)

// nativeResolver selects GitHub references using the repository observations
// supplied by git-remote-refs. It does not apply generic Git DWIM precedence.
type nativeResolver struct{}

func (nativeResolver) NewSession() references.Resolver {
	return references.NewCachedResolver(nativeResolver{})
}

func (nativeResolver) Resolve(ctx context.Context, request references.Request) (references.ResolutionRecord, error) {
	defer accounting.RecordResolverCall(ctx, &accounting.RequestReport{AllRequestsReported: true}, false)
	workflow := request.Kind == "workflow"
	if !workflow && request.Kind != "action" {
		return references.ResolutionRecord{}, fmt.Errorf("unknown reference consumer %q", request.Kind)
	}
	raw := request.Ref
	if raw == "" || strings.ContainsAny(raw, "~^:?*[\\") || strings.Contains(raw, "@{") || strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return references.ResolutionRecord{}, errors.New("unsupported GitHub reference syntax")
	}
	if workflow && (raw == "HEAD" || strings.HasPrefix(raw, "refs/")) {
		return references.ResolutionRecord{}, errors.New("unsupported GitHub workflow reference spelling")
	}
	access := references.RepositoryAccessFromContext(ctx)
	if access == nil {
		return references.ResolutionRecord{}, errors.New("GitHub repository access is unavailable")
	}
	session, err := access.Open(ctx, request)
	if err != nil {
		return references.ResolutionRecord{}, err
	}
	git, ok := session.(*listingSession)
	if !ok {
		return references.ResolutionRecord{}, errors.New("expected GitHub repository session")
	}
	identity := git.Repository()
	result := references.ResolutionRecord{Version: 1, Repository: identity.Name, RepositoryID: identity.ID, ObservedAt: identity.ObservedAt}
	var alternatives []struct{ name, id string }
	if objectIDMatchesFormat(raw, git.listing.objectFormat) {
		if workflow && raw != strings.ToLower(raw) {
			return references.ResolutionRecord{}, errors.New("unsupported GitHub workflow object ID spelling")
		}
		result.SelectedObject = strings.ToLower(raw)
	} else {
		// Commitish's measured GitHub profiles differ for actions and workflows.
		// Actions try the literal and refs/ prefixes before tag and branch names.
		var names []string
		if !workflow {
			if raw == "HEAD" || strings.HasPrefix(raw, "refs/") {
				names = append(names, raw)
			}
			names = append(names, "refs/"+raw)
		}
		names = append(names, "refs/tags/"+raw, "refs/heads/"+raw)
		for _, name := range names {
			id, found, err := git.Reference(ctx, name)
			if err != nil {
				return references.ResolutionRecord{}, err
			}
			if !found {
				continue
			}
			if result.SelectedObject == "" {
				result.SelectedRef, result.SelectedObject = name, id
			} else {
				alternatives = append(alternatives, struct{ name, id string }{name, id})
			}
		}
	}
	if result.SelectedObject == "" {
		return references.ResolutionRecord{}, errors.New("GitHub reference not found")
	}
	object, found, err := git.Object(ctx, result.SelectedObject)
	if err != nil {
		return references.ResolutionRecord{}, err
	}
	if !found {
		return references.ResolutionRecord{}, errors.New("GitHub object not found")
	}
	switch object := object.(type) {
	case references.RepositoryCommit:
		result.Commit = result.SelectedObject
	case references.RepositoryTree:
		if !workflow || result.SelectedRef == "" {
			return references.ResolutionRecord{}, errors.New("unsupported GitHub tree selection")
		}
		result.Tree = result.SelectedObject
	case references.RepositoryPeeledTag:
		if workflow && result.SelectedRef == "" {
			return references.ResolutionRecord{}, errors.New("unsupported GitHub workflow tag object ID")
		}
		target, found, err := git.Object(ctx, object.Commit)
		if err != nil {
			return references.ResolutionRecord{}, err
		}
		if _, commit := target.(references.RepositoryCommit); !found || !commit {
			return references.ResolutionRecord{}, errors.New("GitHub tag target is not a commit")
		}
		result.Commit = object.Commit
	case references.RepositoryPeeledTreeTag:
		if !workflow || result.SelectedRef == "" {
			return references.ResolutionRecord{}, errors.New("unsupported GitHub tree tag selection")
		}
		target, found, err := git.Object(ctx, object.Tree)
		if err != nil {
			return references.ResolutionRecord{}, err
		}
		if _, tree := target.(references.RepositoryTree); !found || !tree {
			return references.ResolutionRecord{}, errors.New("GitHub tag target is not a tree")
		}
		result.Tree = object.Tree
	default:
		return references.ResolutionRecord{}, errors.New("unsupported GitHub object type")
	}
	selectedTarget := result.Commit
	if selectedTarget == "" {
		selectedTarget = result.Tree
	}
	var warnings []string
	for _, alternate := range alternatives {
		if alternate.id == result.SelectedObject {
			continue
		}
		object, found, err := git.Object(ctx, alternate.id)
		if err != nil || !found {
			// An unavailable alternative does not change the selected revision.
			continue
		}
		target := alternate.id
		switch object := object.(type) {
		case references.RepositoryPeeledTag:
			target = object.Commit
		case references.RepositoryPeeledTreeTag:
			target = object.Tree
		}
		if target != selectedTarget {
			warnings = append(warnings, fmt.Sprintf("Ambiguous GitHub reference %s@%s: %s resolves to %s and takes precedence over %s (%s)", request.Repository, raw, result.SelectedRef, selectedTarget, alternate.name, target))
		}
	}
	result.FetchLog, err = git.Finish(ctx)
	if err != nil {
		return references.ResolutionRecord{}, err
	}
	if err := references.ValidateResult(request, result); err != nil {
		return references.ResolutionRecord{}, err
	}
	for _, warning := range warnings {
		network.Warn(ctx, warning)
	}
	return result, nil
}
