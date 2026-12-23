package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"actionlint.kjanat.dev/v2/internal/input/checkrequest"

	"actionlint.kjanat.dev/v2/internal/assembly"
	"actionlint.kjanat.dev/v2/internal/base/files"
	"actionlint.kjanat.dev/v2/internal/cli/exitcode"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/integrations/gitcommand"
	"actionlint.kjanat.dev/v2/internal/integrations/network"
	"actionlint.kjanat.dev/v2/internal/model/availability"
	"actionlint.kjanat.dev/v2/internal/model/pluginreference"
	"actionlint.kjanat.dev/v2/internal/output"
	"actionlint.kjanat.dev/v2/internal/plugins/pluginexecution"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/edits"
	"actionlint.kjanat.dev/v2/internal/results/policy"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

func executeCheck(ctx context.Context, streams Command, inv checkRequest) (status int, err error) {
	c, r := inv.Check, inv.Render
	ignoreSelectors, err := policy.CompileIgnoreSelectors(c.IgnoreSelectors)
	if err != nil {
		return 0, exitcode.UsageError{Cause: err}
	}
	overwrite, err := selectReportDestination(ctx, streams, r.OutputFile, inv.Yes, slices.Contains(c.Paths, "-"))
	if err != nil {
		return 0, err
	}
	r, err = resolveTemplate(r)
	if err != nil {
		return 0, err
	}

	workingDir, err := os.Getwd()
	if err != nil {
		return 0, err
	}
	var fixes fixOutcome
	fixesReported := false
	// Once a rename succeeds the operator needs the list of written files, even
	// if a later rename, fresh discovery, rendering or report publication fails.
	defer func() {
		if err != nil && len(fixes.Written) > 0 && !fixesReported && c.LogLevel.PermitsFatalErrorMessages() {
			err = errors.Join(err, writeFixOutcome(streams.Stderr, workingDir, fixes, inv.JSON))
		}
	}()
	destination, err := openReportDestination(streams.Stdout, r.OutputFile, overwrite)
	if err != nil {
		return 0, err
	}
	defer func() { err = destination.finish(err) }()
	out := destination.writer
	if destination.file != nil && r.Color == output.ColorAuto {
		r.Color = output.ColorNever
	}
	log := streams.Stderr
	if inv.JSON {
		log = &commandJSONLogWriter{out: log}
	}
	log = &synchronizedLogWriter{out: log}
	writeCheckBuildIdentity(log, c)
	for _, warning := range c.deprecationWarnings() {
		_, _ = fmt.Fprintln(log, "warning: "+warning)
	}
	options, err := c.checkingOptions(workingDir, streams.Acquisition, log, inv.Legacy)
	if err != nil {
		return 0, err
	}
	options.NoIgnore = c.NoIgnore
	options.IgnorePatterns, options.IgnoreSelectors = c.IgnoreRegex, ignoreSelectors
	options.Verbose, options.Debug = c.Verbose, c.Debug
	options.SuppressWarnings = !c.LogLevel.PermitsWarningMessages()
	options.LogSelection, options.LegacyErrors = inv.Legacy, inv.Legacy
	options.Presets = configuration.Presets{Strict: c.Strict}
	if c.ExperimentalSet {
		options.Presets.Experimental = &c.Experimental
	}
	renderers, err := newResultRenderers(r)
	if err != nil {
		return 0, err
	}
	input := checkrequest.Request{Kind: checkrequest.Files, Paths: c.Paths}
	if len(c.Paths) == 0 {
		input.Kind, input.AllowEmptyRepository = checkrequest.Repository, c.PreCommit
	} else if len(c.Paths) == 1 && c.Paths[0] == "-" {
		input.Kind, input.Reader, input.Name, input.NormalizePath = checkrequest.Stdin, streams.Stdin, c.StdinFilename, !inv.Legacy
	}
	var baseRevision assembly.BaseRevision
	if c.NewFromRevision != "" {
		if input.Kind == checkrequest.Stdin {
			return 0, exitcode.UsageError{Cause: errors.New("--new-from-rev requires files from a Git work tree; stdin has no base revision")}
		}
		baseRevision, err = assembly.ResolveBaseRevision(ctx, workingDir, c.NewFromRevision)
		if errors.Is(err, gitcommand.ErrDirectoryOutsideWorkTree) || errors.Is(err, gitcommand.ErrRevisionDoesNotNameACommit) {
			return 0, exitcode.UsageError{Cause: fmt.Errorf("--new-from-rev: %w", err)}
		}
		if err != nil {
			return 0, err
		}
	}
	result, err := assembly.CheckProjects(ctx, options, input, c.pluginSelection(streams.Acquisition))
	if err != nil {
		if _, ok := errors.AsType[*pluginexecution.LoadError](err); ok && len(c.Plugins) != 0 {
			return 0, exitcode.UsageError{Cause: err}
		}
		if _, ok := errors.AsType[*assembly.UnknownToolError](err); ok {
			return 0, exitcode.UsageError{Cause: err}
		}
		if result != nil {
			err = &checkAnalysisError{result: result, err: err}
		}
		return 0, err
	}
	inputs := append([]string{c.Config.Path, r.TemplateFile, c.RunnerSnapshot}, result.Inputs...)
	for _, source := range c.Plugins {
		_, local, err := pluginreference.NormalizeSource(source, workingDir)
		if err != nil {
			return 0, exitcode.UsageError{Cause: err}
		}
		if local != "" {
			inputs = append(inputs, local)
		}
	}
	inputs = append(inputs, c.Paths...)
	if len(c.Paths) == 1 && c.Paths[0] == "-" {
		inputs = append(inputs, c.StdinFilename)
	}
	if r.OutputFile != "" && r.OutputFile != "-" {
		for _, path := range inputs {
			if path != "" && sameCommandFile(path, r.OutputFile) {
				return 0, fmt.Errorf("output file %q is also an input", r.OutputFile)
			}
		}
	}
	if result.FileCount == 0 && !c.PreCommit {
		return 0, errors.New("no workflow or action files were selected; check files.includes and files.excludes")
	}
	for _, item := range result.ActionMetadata {
		reason := item.Availability.Reason()
		if c.Offline && (reason == availability.OfflineReason || reason == availability.CacheMissReason) {
			network.Warn(ctx, "Skipping unavailable metadata for "+item.Reference+" because it is not cached. Run actionlint cache warm while online.")
		}
		if c.WarmCache && item.Availability.State() != "available" && reason != availability.DockerfileOnlyReason {
			return 0, &checkAnalysisError{result: result, err: fmt.Errorf("could not load metadata for %s: %s", item.Reference, reason)}
		}
	}
	if c.WarmCache {
		if err := network.CacheError(ctx); err != nil {
			return 0, &checkAnalysisError{result: result, err: err}
		}
		if inv.JSON {
			return 0, output.WriteJSONRecord(out, struct {
				CacheDirectory string `json:"cache_directory"`
			}{network.Settings(ctx).CacheDirectory})
		}
		_, err := fmt.Fprintln(out, "Dependencies cached in "+network.Settings(ctx).CacheDirectory)
		return 0, err
	}
	if c.Fix {
		if input.Kind == checkrequest.Stdin {
			return 0, exitcode.UsageError{Cause: errors.New("fix requires files; stdin is read-only")}
		}
		targets := linkedFixTargets(result.LintedFiles)
		reader := targets.reader(ctx, result.Inputs)
		plan, planErr := edits.BuildWithTargets(ctx, results.Diagnostics(result.Diagnostics), reader, c.IncludeSuggestedFixes, targets.target)
		if planErr != nil {
			return 0, planErr
		}
		if c.PreviewFixes {
			return exitcode.AnalysisResult(*result, c.Strict).ExitCode, previewFixes(out, streams.Stderr, workingDir, plan, inv.JSON, c.LogLevel.PermitsInformationalMessages())
		}
		written, applyErr := output.ApplyEdits(ctx, plan, reader, targets.destination)
		for _, change := range plan.Changes[:len(written)] {
			fixes.Written = append(fixes.Written, change.Path)
		}
		if applyErr != nil {
			return 0, fmt.Errorf("fix stopped after writing %d files: %w", len(written), applyErr)
		}
		if len(written) > 0 {
			result, err = assembly.CheckProjects(ctx, options, input, c.pluginSelection(streams.Acquisition))
			if err != nil {
				return 0, err
			}
			targets = linkedFixTargets(result.LintedFiles)
			plan, planErr = edits.BuildWithTargets(ctx, results.Diagnostics(result.Diagnostics), targets.reader(ctx, result.Inputs), c.IncludeSuggestedFixes, targets.target)
			if planErr != nil {
				return 0, planErr
			}
		}
		fixes.Skipped = plan.Skipped
	}
	if c.NewFromRevision != "" {
		removed, err := assembly.RemoveFindingsPresentAtBaseRevision(ctx, baseRevision, options, c.pluginSelection(streams.Acquisition), result)
		if err != nil {
			return 0, fmt.Errorf("check base revision %s: %w", baseRevision.Commit, err)
		}
		if options.Verbose {
			_, _ = fmt.Fprintf(log, "verbose: base revision %s: %d existing findings not reported\n", baseRevision.Commit, removed)
		}
	}
	if options.Verbose {
		run := assembly.NewRunContext(ctx, assembly.RunContextInputs{Options: options, IgnoreSelectors: c.IgnoreSelectors, Getenv: os.Getenv, Result: result})
		if err := writeRunContext(log, run); err != nil {
			return 0, err
		}
	}
	presentation := output.FromAnalysis(*result)
	presentation.CheckResult = exitcode.AnalysisResult(*result, c.Strict)
	if err := renderCheckResult(ctx, out, r, inv.Legacy, renderers, presentation); err != nil {
		return 0, err
	}
	if inv.Legacy && options.Verbose && result.FileCount > 1 {
		counts := report.NewCheckSummary(*result)
		_, _ = fmt.Fprintf(log, "verbose: Found %d project findings and %d dependency findings in %d files\n", counts.ProjectFindings, counts.DependencyFindings, result.FileCount)
	}
	status = presentation.ExitCode
	if c.Fix && c.LogLevel.PermitsInformationalMessages() {
		fixesReported = true
		if err := writeFixOutcome(streams.Stderr, workingDir, fixes, inv.JSON); err != nil {
			return status, err
		}
	}
	if r.Summary && c.LogLevel.PermitsInformationalMessages() {
		summary := report.NewCheckSummary(*result)
		if inv.JSON {
			err = output.WriteJSONRecord(streams.Stderr, map[string]report.CheckSummary{"summary": summary})
		} else {
			err = writeCheckSummary(streams.Stderr, inv.Render.Color, summary)
		}
	}
	return status, err
}

func (targets fixTargets) reader(ctx context.Context, inputs []string) *files.Reader {
	allowed := newCommandFiles(inputs)
	disk := files.New(ctx, nil, nil)
	return files.New(ctx, func(path string) ([]byte, error) {
		if !allowed.contains(path) {
			return nil, fmt.Errorf("fix target %s was not an analysis input", path)
		}
		if file, ok := targets[absPath(path)]; ok {
			return file.LinkedWorkflow.Read(ctx)
		}
		return disk.ReadFile(path)
	}, nil)
}

func writeCheckBuildIdentity(log io.Writer, c checkInvocation) {
	if c.Verbose {
		build := commandBuild()
		_, _ = fmt.Fprintf(log,
			"verbose: actionlint version: %s\n"+
				"verbose: installed: %s\n"+
				"verbose: Go version: %s\n"+
				"verbose: operating system: %s\n"+
				"verbose: architecture: %s\n",
			build.Version, build.InstalledFrom, build.GoVersion, build.OS, build.GOARCH)
	}
}

type checkAnalysisError struct {
	result *report.Analysis
	err    error
}

func (e *checkAnalysisError) Error() string { return e.err.Error() }
func (e *checkAnalysisError) Unwrap() error { return e.err }
