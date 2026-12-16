package checking

import (
	"context"

	"actionlint.kjanat.dev/v2/internal/checking/executor"
	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/input/references/actions/remote"
	"actionlint.kjanat.dev/v2/internal/input/references/reusableworkflows"
	"actionlint.kjanat.dev/v2/internal/model/calls/callreferences"
	"actionlint.kjanat.dev/v2/internal/model/checkinputs"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/model/workflows/facts"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/finding"
)

// admittedDependencySelections reads only the metadata already checked for this
// document. Dependencies without admitted metadata can still be resolved separately.
func admittedDependencySelections(dependencies []facts.Dependency, sources map[string]facts.SourceIndex, remoteActions *remote.ResolvedActions, workflows *reusableworkflows.ResolvedWorkflows) []facts.ResolvedDependency {
	var resolved []facts.ResolvedDependency
	for _, dependency := range dependencies {
		switch dependency.Kind {
		case "action":
			inspection := remoteActions.Inspect(dependency.Uses)
			rejected := inspection.Availability().State() == actions.MetadataInvalid
			if !inspection.DockerfileOnly() && !rejected {
				manifest, _ := inspection.Manifest()
				if _, admitted := sources[manifest.URL()]; !admitted || inspection.Availability().State() != actions.MetadataAvailable {
					continue
				}
			}
			selection := inspection.Availability().Selection()
			resolved = append(resolved, facts.ResolvedDependency{
				Dependency: dependency, Ref: selection.Request().Ref(), RepositoryID: selection.Identity().RepositoryID(),
				Commit: selection.Identity().Commit(), ObservedAt: selection.ObservedAt(), MetadataRejected: rejected,
			})
		case "workflow":
			revision, rejected := workflows.RemoteRevision(dependency.Uses)
			if revision.Commit == "" {
				continue
			}
			target, ok := callreferences.ParseRepositoryUses(dependency.Uses)
			if ok {
				resolved = append(resolved, facts.ResolvedDependency{
					Dependency: dependency, Ref: target.Ref, RepositoryID: revision.RepositoryID,
					Commit: revision.Commit, ObservedAt: revision.ObservedAt, MetadataRejected: rejected,
				})
			}
		}
	}
	return resolved
}

func runDocumentAnalyzers(ctx context.Context, registrations []results.AnalyzerRegistration, input checkinputs.AnalyzerInput, metadataSources map[string][]byte, usedRules *[]rule.Descriptor) ([]*finding.Finding, error) {
	var all []*finding.Finding
	var analysisErr error
	if len(registrations) != 0 {
		findings, err := executor.Run(ctx, input, registrations)
		analysisErr = err
		for _, registration := range registrations {
			if !results.IsNilAnalyzer(registration.Analyzer) {
				*usedRules = append(*usedRules, registration.Analyzer.Descriptor().Descriptor.Clone())
			}
		}
		for _, item := range findings {
			legacy := finding.FromDiagnostic(item)
			if legacy.Path != "" && legacy.Path != input.Path {
				if source, ok := metadataSources[legacy.Path]; ok {
					legacy.Source.Content = source
				}
			}
			all = append(all, legacy)
		}
	}

	return all, analysisErr
}
