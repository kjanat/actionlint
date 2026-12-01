package composites

import (
	"errors"
	"fmt"
	"strings"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/workflowvisit"
	"actionlint.kjanat.dev/v2/internal/input/configuration/rulebinding"
	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/input/references/actions/localactions"
	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/parsing"
	"actionlint.kjanat.dev/v2/internal/results/finding"
)

type remoteDocument struct {
	parsing.SourceSnapshot
	parsed           *parsing.ParsedSource
	result           localactions.MetadataResult
	identity         actions.Identity
	metadataChecked  bool
	metadataFindings []*finding.Finding
}

func (analysis *compositeAnalyzer) checkRemoteMetadata(address string, meta *actionmeta.Metadata, snapshot parsing.SourceSnapshot, bindings *rulebinding.Scope, actions *localactions.Resolver) error {
	document, remote := analysis.remoteDocuments[address]
	if !remote {
		return nil
	}
	if !document.metadataChecked {
		for _, pass := range analysis.passes {
			participant, checksMetadata := pass.(workflowvisit.MetadataParticipant)
			if !checksMetadata {
				continue
			}
			validation := participant.ForMetadata(actions)
			err := validation.CheckStandaloneMetadata(meta, snapshot, actionmeta.ReferencedFiles{})
			if err != nil {
				return err
			}
			document.metadataFindings = append(document.metadataFindings, validation.Errs()...)
		}
		document.metadataChecked = true
		analysis.remoteDocuments[address] = document
	}
	for _, template := range document.metadataFindings {
		finding := analysis.metadataCopies.Clone(template)
		finding.Binding = bindings.Rule(finding.Rule).ID()
		analysis.metadataFindings = append(analysis.metadataFindings, finding)
	}
	return nil
}

var errRemoteMetadataLookupLimit = errors.New("remote action metadata lookup limit exceeded")

func (d remoteDocument) Parsed() *parsing.ParsedSource { return d.parsed }

func (analysis *compositeAnalyzer) reserveRemoteLookup(spec string) (bool, error) {
	reference, err := actions.ParseReference("github.com", spec)
	if err != nil {
		return false, analysis.cancelled()
	}
	if _, reserved := analysis.remoteLookups[reference]; reserved {
		return false, nil
	}
	if len(analysis.remoteLookups) >= analysis.budget.MaxCalls {
		return false, fmt.Errorf("%w (maximum %d per entry)", errRemoteMetadataLookupLimit, analysis.budget.MaxCalls)
	}
	analysis.remoteLookups[reference] = struct{}{}
	return true, nil
}

func (analysis *compositeAnalyzer) prepareDependencies(snapshot parsing.SourceSnapshot, depth int) error {
	if analysis.prepareSource == nil {
		return nil
	}
	var references []string
	var limitErr error
	if depth < analysis.budget.MaxDepth {
		_, dependencies := snapshot.BoundDocument().Declarations()
		for _, dependency := range dependencies {
			if dependency.Kind != "action" {
				continue
			}
			reserved, err := analysis.reserveRemoteLookup(dependency.Uses)
			if err != nil {
				limitErr = err
				break
			}
			if reserved {
				references = append(references, dependency.Uses)
			}
		}
	}
	return errors.Join(analysis.prepareSource(snapshot, references), limitErr)
}

func (analysis *compositeAnalyzer) resolveRemoteMetadata(spec string) (localactions.MetadataResult, error) {
	if _, err := analysis.reserveRemoteLookup(spec); err != nil {
		return localactions.MetadataResult{}, err
	}
	result, err := analysis.remoteActions.Inspect(analysis.ctx, spec)
	if err != nil {
		return localactions.MetadataResult{}, err
	}
	if result.DockerfileOnly() {
		return localactions.DockerfileOnlyMetadata(), nil
	}
	manifest, available := result.Manifest()
	if !available {
		return localactions.UnavailableRepositoryMetadata(result.Availability().Reason()), nil
	}
	if analysis.captures == nil {
		return localactions.MetadataResult{}, errors.New("remote action analysis requires source captures")
	}
	address := manifest.URL()
	document, found := analysis.remoteDocuments[address]
	if !found {
		captured, err := analysis.captures.CaptureRemote(analysis.ctx, address, []byte(manifest.Content()), sourcetext.YAML)
		if err != nil {
			return localactions.MetadataResult{}, err
		}
		parsed := parsing.Action(address, captured.Bytes())
		if analysis.onRemoteDocument != nil {
			analysis.onRemoteDocument(captured, parsed)
		}
		snapshot, err := analysis.sourceSnapshots.Admit(captured, parsed.Parsed)
		if err != nil {
			return localactions.MetadataResult{}, err
		}
		var metadata localactions.MetadataResult
		if result.Availability().State() == actions.MetadataInvalid {
			metadata = localactions.InvalidRepositoryManifest(snapshot, parsed)
		} else {
			metadata = localactions.CapturedRepositoryManifest(snapshot, parsed)
		}
		document = remoteDocument{SourceSnapshot: snapshot, parsed: parsed.Parsed, result: metadata, identity: manifest.Identity()}
		analysis.remoteDocuments[address] = document
	}
	return document.result, nil
}

func (analysis *compositeAnalyzer) repositorySource(identity actions.Identity) func(string) localactions.MetadataResult {
	return func(local string) localactions.MetadataResult {
		spec := identity.Repository() + "/" + strings.TrimPrefix(local, "./") + "@" + identity.Commit()
		result, err := analysis.resolveRemoteMetadata(spec)
		if err != nil {
			return localactions.MetadataReadFailure(err)
		}
		return result
	}
}
