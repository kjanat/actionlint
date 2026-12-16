package assembly

import (
	"context"
	"errors"
	"path/filepath"
	"slices"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
	"actionlint.kjanat.dev/v2/internal/input/configuration/document"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
	"actionlint.kjanat.dev/v2/internal/plugins/pluginselection"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/policy"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

// CheckProjects applies explicit --config and --plugin selections to every repository batch.
func CheckProjects(ctx context.Context, options checking.Options, input checkrequest.Request, selection pluginselection.PluginSelection) (*report.Analysis, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if options.ConfigConnections.Transport == nil {
		options.ConfigConnections.Transport = selection.Acquisition.Connections.Transport
	}
	if options.ConfigConnections.Resolver == nil {
		options.ConfigConnections.Resolver = selection.Acquisition.Connections.Resolver
	}
	options, err := checking.PrepareInvocation(ctx, options)
	if err != nil {
		return nil, err
	}
	if input.Kind == checkrequest.Repository && input.Selection == nil {
		directory := input.Directory
		if directory == "" {
			directory = options.WorkingDir
		} else if !filepath.IsAbs(directory) {
			directory = filepath.Join(options.WorkingDir, directory)
		}
		found, err := workspace.FindRepositoryFiles(ctx, directory, options.NoIgnore)
		if err != nil {
			return nil, err
		}
		input.Selection = &found
		if len(found.Files) == 0 {
			selection.DefaultTools = nil
		}
	}
	check := func(input checkrequest.Request) (*report.Analysis, error) {
		selection, options := selection, options
		// Share parsed configuration when selection and analysis use the same disk files.
		if options.ReadFile == nil && len(options.SourceOverlays) == 0 {
			if options.ConfigSources == nil {
				options.ConfigSources = document.NewFiles()
			}
			selection.ConfigSources = options.ConfigSources
		}
		sources, err := selection.Resolve(ctx, options.WorkingDir, input)
		if err != nil {
			return nil, configuredPluginFailure(err, sources)
		}
		result, err := CheckWithPlugins(ctx, options, input, sources)
		if result == nil && err != nil {
			err = configuredPluginFailure(err, sources)
		}
		return result, err
	}
	if input.Kind != checkrequest.Files || len(input.Paths) == 0 {
		return check(input)
	}
	found, err := workspace.FindFiles(ctx, input.Paths, options.NoIgnore)
	if err != nil {
		return nil, err
	}
	batches := workspace.PartitionFiles(found)
	if len(batches) == 1 {
		result, err := check(checkrequest.FromFiles(batches[0]))
		if result != nil {
			result.Inputs = slices.Compact(slices.Sorted(slices.Values(append(result.Inputs, found.Inputs...))))
		}
		return result, err
	}
	combined := &report.Analysis{Inputs: found.Inputs, Diagnostics: []results.PublishedDiagnostic{}}
	var failures []error
	for _, batch := range batches {
		if err := ctx.Err(); err != nil {
			combined.RecordConfiguredIgnores([]report.ConfiguredIgnoreEvidence{report.UnknownConfiguredIgnoreScope{}})
			return combined, errors.Join(append(failures, err)...)
		}
		result, err := check(checkrequest.FromFiles(batch))
		if err != nil {
			failures = append(failures, err)
			if result == nil {
				if failure, ok := errors.AsType[*report.ConfiguredIgnoreCheckFailureError](err); ok {
					combined.RecordConfiguredIgnores(failure.Evidence)
				} else {
					combined.RecordConfiguredIgnores([]report.ConfiguredIgnoreEvidence{report.UnknownConfiguredIgnoreScope{}})
				}
			}
		}
		if result != nil {
			merged, mergeErr := report.Merge(*combined, *result)
			if mergeErr != nil {
				combined.RecordUnmergedConfiguredIgnores(*result)
				failures = append(failures, mergeErr)
				continue
			}
			*combined = merged
		}
	}
	combined.Inputs = slices.Compact(slices.Sorted(slices.Values(combined.Inputs)))
	return combined, errors.Join(failures...)
}

func configuredPluginFailure(err error, sources pluginselection.Sources) error {
	if _, ok := errors.AsType[*report.ConfiguredIgnoreCheckFailureError](err); ok || len(sources.Configurations) == 0 {
		return err
	}
	return &report.ConfiguredIgnoreCheckFailureError{Err: err, Evidence: policy.UncheckedConfiguredIgnores(sources.Configurations...)}
}
