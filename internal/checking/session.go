// Package checking selects inputs, runs rules and analyzers, and returns a report.Analysis.
package checking

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"actionlint.kjanat.dev/v2/internal/model/commands"
	"actionlint.kjanat.dev/v2/internal/model/scriptengine"
	"actionlint.kjanat.dev/v2/internal/results"

	"actionlint.kjanat.dev/v2/internal/base/files"
	"actionlint.kjanat.dev/v2/internal/checking/rules/security"
	"actionlint.kjanat.dev/v2/internal/checking/scriptanalysis/backends"
	"actionlint.kjanat.dev/v2/internal/checking/scriptanalysis/contract"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/configuration/configreport"
	"actionlint.kjanat.dev/v2/internal/input/configuration/configsource"
	"actionlint.kjanat.dev/v2/internal/input/configuration/document"
	"actionlint.kjanat.dev/v2/internal/input/discovery"
	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/input/references/reusableworkflows"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/integrations/hostprocess"
	"actionlint.kjanat.dev/v2/internal/model/checkinputs"
	"actionlint.kjanat.dev/v2/internal/model/repository"
	"actionlint.kjanat.dev/v2/internal/results/policy"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

type Options struct {
	ExecutionEnvironment
	Processes     *hostprocess.ProcessPool
	RemoteActions actions.Provider
	// If RemoteWorkflows is nil, RemoteActions supplies reusable workflows
	// when it also implements workflows.Provider.
	RemoteWorkflows reusableworkflows.Provider
	// A nil Repository leaves facts unknown.
	Repository        func(context.Context, string) repository.Settings
	Tools             []contract.Registration
	Resolver          references.Resolver
	SuggestCommitPins bool
	WorkingDir        string
	// ConfigFile resolves relative to WorkingDir unless it is absolute or remote.
	ConfigFile        string
	ConfigConnections acquisitionhttp.Connections
	ConfigOverlays    []configuration.Overlay
	// EnforcePolicies lists explicitly trusted lifecycle policy files or HTTPS URLs.
	EnforcePolicies      []string
	enforcedPolicyInputs []string
	// ConfigSources is ignored when ReadFile or SourceOverlays supply bytes
	// other than the files on disk.
	ConfigSources     *document.Files
	SkipProjectConfig bool
	// NoIgnore disables Git ignore rules and configured file filters.
	NoIgnore                     bool
	Analyzers                    []results.AnalyzerRegistration
	ReadFile                     func(string) ([]byte, error)
	SourceOverlays               []SourceOverlay
	OnConfigLoaded               func(configreport.Report)
	OnFilesSelected              func([]string)
	LoadScriptEngine             func(context.Context, string) (scriptengine.Backend, error)
	Presets                      configuration.Presets
	IgnorePatterns               []string
	IgnoreSelectors              policy.IgnoreSelectors
	LogWriter                    io.Writer
	Verbose, Debug, LogSelection bool
	SuppressWarnings             bool
	LegacyErrors                 bool
	// AllowConfigProcesses authorizes repository-selected executable invocations.
	AllowConfigProcesses bool
}

func (options Options) WarningWriter() io.Writer {
	if options.SuppressWarnings || options.LogWriter == nil {
		return io.Discard
	}
	return options.LogWriter
}

func (options Options) sharedConfigSources() *document.Files {
	if options.ReadFile != nil || len(options.SourceOverlays) != 0 {
		return nil
	}
	return options.ConfigSources
}

// SourceOverlay supplies bytes without selecting the document as an entry.
type SourceOverlay struct {
	Path    string
	Content []byte
}

func PrepareInvocation(ctx context.Context, options Options) (Options, error) {
	options, err := prepareEnforcedLifecycle(ctx, options)
	if err != nil {
		return options, err
	}
	options.ExecutionEnvironment = options.captureDate(time.Now)
	return options, nil
}

func Check(ctx context.Context, options Options, input checkrequest.Request) (result *report.Analysis, err error) {
	options, err = PrepareInvocation(ctx, options)
	if err != nil {
		return nil, err
	}
	defer func() {
		if result != nil {
			result.Inputs = slices.Compact(slices.Sorted(slices.Values(append(result.Inputs, options.enforcedPolicyInputs...))))
		}
	}()
	if err := validateAnalyzerRegistrations(options.Analyzers); err != nil {
		return nil, err
	}
	var definitions []commands.Definition
	for _, registration := range options.Analyzers {
		if !results.IsNilAnalyzer(registration.Analyzer) {
			definitions = append(definitions, registration.Analyzer.Descriptor().InvocationDefinitions...)
		}
	}
	for _, registration := range options.Tools {
		definitions = append(definitions, registration.InvocationDefinitions...)
	}
	registry, err := commands.NewWithShells(definitions)
	if err != nil {
		return nil, err
	}
	ctx = commands.WithRegistry(ctx, registry)
	ctx, _ = accounting.TrackRequests(ctx)
	options, err = ConfigureToolIntegrations(options)
	if err != nil {
		return nil, err
	}
	if options.Resolver != nil {
		if factory, ok := options.Resolver.(references.SessionFactory); ok {
			options.Resolver = factory.NewSession()
		}
		if provider, ok := options.RemoteActions.(interface {
			WithResolver(references.Resolver) actions.Provider
		}); ok {
			options.RemoteActions = provider.WithResolver(options.Resolver)
		}
	}
	if options.Resolver != nil && options.SuggestCommitPins {
		resolver := options.Resolver
		if access, ok := options.RemoteActions.(references.RepositoryAccess); ok {
			resolver = references.BindRepositoryAccess(resolver, access)
		}
		resolutions := references.NewResolutionSession(resolver)
		options.Analyzers = append(slices.Clone(options.Analyzers), results.AnalyzerRegistration{
			Analyzer: security.NewResolvedReferenceCheck(),
			Prepare: func(ctx context.Context, input checkinputs.AnalyzerInput) (checkinputs.AnalyzerInput, error) {
				resolved, err := resolutions.ResolveDependencies(ctx, input.Dependencies, input.ResolvedDependencies...)
				input.ResolvedDependencies = resolved
				return input, err
			},
		})
	}
	checks, err := registerChecks(options.Analyzers, options.Tools)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	selectionReader := options.ReadFile
	overlays := make([]SourceOverlay, len(options.SourceOverlays))
	if len(overlays) != 0 {
		base, err := filepath.Abs(options.WorkingDir)
		if err != nil {
			return nil, err
		}
		byAlias := make(map[string]int, len(overlays))
		for index, overlay := range options.SourceOverlays {
			path := overlay.Path
			if path != "<stdin>" && !filepath.IsAbs(path) {
				path = filepath.Join(base, path)
			}
			if path != "<stdin>" {
				path = filepath.Clean(path)
			}
			overlays[index] = SourceOverlay{Path: path, Content: bytes.Clone(overlay.Content)}
			previous, exists := byAlias[path]
			if !exists || bytes.Compare(overlays[index].Content, overlays[previous].Content) < 0 {
				byAlias[path] = index
			}
		}
		backing := configsource.New(ctx, options.ReadFile, options.ConfigConnections)
		selectionReader = func(path string) ([]byte, error) {
			if configsource.IsRemoteAddress(path) {
				return backing.ReadFile(path)
			}
			alias := path
			if path != "<stdin>" {
				var err error
				alias, err = filepath.Abs(path)
				if err != nil {
					return nil, err
				}
			}
			if index, exists := byAlias[alias]; exists {
				return bytes.Clone(overlays[index].Content), nil
			}
			return backing.ReadFile(path)
		}
	}
	log := options.LogWriter
	if log == nil {
		log = io.Discard
	}

	processes := options.Processes
	if processes == nil {
		processes = hostprocess.NewProcessPool(ctx, runtime.NumCPU())
	}
	engines := backends.NewScriptEngines(options.LoadScriptEngine)
	defer func() { processes.Wait(); err = errors.Join(err, engines.Close(context.WithoutCancel(ctx))) }()
	request := analysisRequest{
		ExecutionEnvironment: options.ExecutionEnvironment,
		Processes:            processes,
		Checks:               checks,
		ReadFile:             options.ReadFile,
		RulePresets:          options.Presets,
		LogWriter:            log,
		AllowConfigProcesses: options.AllowConfigProcesses,
		SourceOverlays:       overlays,
		NoIgnore:             options.NoIgnore,
		RemoteActions:        options.RemoteActions,
		RemoteWorkflows:      options.RemoteWorkflows,
		Repository:           options.Repository,
		DiskSources:          input.Kind == checkrequest.Files || input.Kind == checkrequest.Repository,
	}
	if request.RemoteWorkflows == nil {
		request.RemoteWorkflows, _ = options.RemoteActions.(reusableworkflows.Provider)
	}

	if options.LoadScriptEngine != nil {
		request.LoadScriptEngine = engines.LoadModuleBackend
	}
	request.LogVerbose, request.LogDebug, request.SuppressWarnings = options.Verbose, options.Debug, options.SuppressWarnings
	request.IgnorePatterns, err = configuration.CompileIgnorePatterns(options.IgnorePatterns)
	request.IgnoreSelectors = options.IgnoreSelectors
	if err != nil {
		return nil, err
	}
	if input.Kind == checkrequest.Prepared {
		request.Sources, request.WorkingDir = slices.Clone(input.Sources), options.WorkingDir
		policy, err := configuration.LoadNetworkPolicy(ctx, options.ConfigConnections)
		if err != nil {
			return nil, err
		}
		for i := range request.Sources {
			request.Sources[i].Config, err = policy.Apply(request.Sources[i].Config)
			if err != nil {
				return nil, err
			}
		}
		if options.WorkingDir != "" {
			request.LocalDependencyRoot, err = filepath.Abs(options.WorkingDir)
			if err != nil {
				return nil, err
			}
		}
		result, err := analyzePrepared(ctx, request)
		if result != nil {
			result.Inputs = append(result.Inputs, policy.Files()...)
		}
		return result, err
	}
	selectionLog := func(args ...any) {
		if options.LogSelection && options.Verbose {
			_, _ = io.WriteString(log, "verbose: "+fmt.Sprintln(args...))
		}
	}
	session, err := workspace.New(ctx, workspace.Options{
		Rules:      checks.rules,
		WorkingDir: options.WorkingDir, StdinFileName: input.Name,
		ConfigFile: options.ConfigFile, ConfigOverlays: options.ConfigOverlays, ConfigSources: options.sharedConfigSources(), OnConfigLoaded: options.OnConfigLoaded, OnFilesSelected: options.OnFilesSelected, SkipProjectConfig: options.SkipProjectConfig,
		ReadFile: selectionReader, ConfigConnections: options.ConfigConnections, RuleNames: checks.names, Log: selectionLog, LogWriter: log, SuppressWarnings: options.SuppressWarnings,
		NoIgnore: options.NoIgnore,
	})
	if err != nil {
		return nil, err
	}
	var selection *workspace.PreparedBatch
	switch input.Kind {
	case checkrequest.Files:
		if input.Selection != nil {
			selection, err = session.SelectedFiles(*input.Selection, nil)
		} else {
			selection, err = session.Files(input.Paths, nil)
		}
	case checkrequest.Stdin:
		if input.Reader == nil {
			return nil, errors.New("stdin source requires a reader")
		}
		selection, err = session.ReadStdin(input.Reader, input.NormalizePath)
	case checkrequest.Repository:
		if input.Selection != nil && len(input.Selection.Files) != 0 {
			selection, err = session.SelectedFiles(*input.Selection, nil)
			break
		}
		var listed []string
		empty := false
		if input.AllowEmptyRepository {
			empty, listed, err = emptyRepository(ctx, options.WorkingDir)
			if err != nil {
				return nil, err
			}
		}
		if empty {
			if options.Verbose {
				_, _ = fmt.Fprintf(log, "verbose: No workflow files to check from %q\n", options.WorkingDir)
			}
			selection, err = session.Empty()
		} else {
			selection, err = session.Repository(input.Directory)
		}
		if selection != nil {
			selection.Inputs = slices.Compact(slices.Sorted(slices.Values(append(selection.Inputs, listed...))))
		}
	case checkrequest.Prepared:
		fallthrough
	default:
		return nil, fmt.Errorf("unknown input kind %d", input.Kind)
	}
	var failedEvidence []report.ConfiguredIgnoreEvidence
	if selection != nil {
		request.Sources = selection.Sources
		request.WorkingDir = session.WorkingDir()
		if len(options.SourceOverlays) == 0 && (input.Kind == checkrequest.Files || input.Kind == checkrequest.Repository) {
			request.configuredIgnoreFiles = configuredIgnoreFiles(ctx, selection.Sources, input, options.NoIgnore)
		}
		var analysisErr error
		if len(selection.Sources) != 0 || err == nil {
			result, analysisErr = analyzePrepared(ctx, request)
		}
		err = errors.Join(err, analysisErr)
		failed := selection.FailedSourceConfigs
		if result == nil {
			for _, source := range selection.Sources {
				failed = append(failed, source.Config)
			}
			failedEvidence = policy.UncheckedConfiguredIgnores(failed...)
		}
		if result != nil {
			result.RecordConfiguredIgnores(policy.UncheckedConfiguredIgnores(failed...))
			result.Configurations = selection.Configurations
			result.Inputs = slices.Compact(slices.Sorted(slices.Values(append(result.Inputs, selection.Inputs...))))
		}
	}
	if options.LegacyErrors && err != nil {
		err = LegacyAnalysisError(err)
	}
	if err != nil && result == nil && selection != nil {
		err = &report.ConfiguredIgnoreCheckFailureError{Err: err, Evidence: failedEvidence}
	}
	return result, err
}

func emptyRepository(ctx context.Context, directory string) (bool, []string, error) {
	var listed []string
	reader := files.New(ctx, nil, func(path string) { listed = append(listed, path) })
	hasWorkflows := false
	var err error
	if root := discovery.RepositoryRoot(directory); root != "" {
		hasWorkflows, err = discovery.HasWorkflowFiles(root, reader)
		if err != nil {
			return false, nil, err
		}
	}
	typo, _ := discovery.WorkflowTypo(directory, reader)
	return typo == "" && !hasWorkflows, listed, nil
}

// Analyze callers must load each source's Config with ConfigurationRules plus
// the rules of the options' analyzers and tools.
func Analyze(ctx context.Context, options Options, sources []workspace.InputFile) (*report.Analysis, error) {
	ctx, _ = accounting.TrackRequests(ctx)
	return Check(ctx, options, checkrequest.Request{Kind: checkrequest.Prepared, Sources: sources})
}

func analyzePrepared(ctx context.Context, request analysisRequest) (*report.Analysis, error) {
	analyzed, err := runAnalysis(ctx, request)
	if analyzed == nil {
		return nil, err
	}
	return &analyzed.Analysis, err
}
