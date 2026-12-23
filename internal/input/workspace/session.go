// Package workspace prepares repository inputs and configuration without running analyzers.
package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"actionlint.kjanat.dev/v2/internal/base/displaypath"
	"actionlint.kjanat.dev/v2/internal/base/files"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/configuration/configreport"
	"actionlint.kjanat.dev/v2/internal/input/configuration/configsource"
	"actionlint.kjanat.dev/v2/internal/input/configuration/document"
	"actionlint.kjanat.dev/v2/internal/input/discovery"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp"
)

type InputFile struct {
	Path             string
	Content          []byte
	Config           *configuration.Config
	ConfigProvenance configuration.Provenance
	Project          *Project
	InputPath        string
	ExplicitFile     bool
	LinkedWorkflow   discovery.LinkedWorkflow
}

type PreparedBatch struct {
	Sources             []InputFile
	Inputs              []string
	Configurations      []configreport.Report
	FailedSourceConfigs []*configuration.Config
}

type Options struct {
	Rules                                 configuration.RuleSet
	WorkingDir, StdinFileName, ConfigFile string
	// When set, Config replaces the repository's configuration file for every
	// input. It cannot be combined with ConfigFile.
	Config            *configuration.Config
	ConfigConnections acquisitionhttp.Connections
	ConfigProvenance  configuration.Provenance
	ConfigOverlays    []configuration.Overlay
	// ConfigSources holds configuration files already parsed in this run. Nil
	// disables sharing.
	ConfigSources     *document.Files
	OnConfigLoaded    func(configreport.Report)
	SkipProjectConfig bool
	NoIgnore          bool
	OnFilesSelected   func([]string)
	ReadFile          func(string) ([]byte, error)
	RuleNames         []string
	Log               func(...any)
	LogWriter         io.Writer
	SuppressWarnings  bool
}

type InputPreparer struct {
	networkPolicy           *configuration.NetworkPolicy
	rules                   configuration.RuleSet
	projects                *Projects
	defaultConfig           *configuration.Config
	defaultConfigProvenance configuration.Provenance
	defaultConfigPath       string
	configState             *configState
	ctx                     context.Context
	cwd, stdin              string
	onFilesSelected         func([]string)
	readFile                func(string) ([]byte, error)
	customRead              bool
	log                     func(...any)
	logOut                  io.Writer
	suppressWarnings        bool
	ruleNames               []string
	noIgnore                bool
}

func New(ctx context.Context, opts Options) (*InputPreparer, error) {
	if opts.Config != nil && opts.ConfigFile != "" {
		return nil, errors.New("workspace options set both Config and ConfigFile")
	}
	policy, policyErr := configuration.LoadNetworkPolicy(ctx, opts.ConfigConnections)
	if policyErr != nil {
		return nil, policyErr
	}
	a := &InputPreparer{rules: opts.Rules, projects: NewProjects(opts.Rules), defaultConfig: opts.Config, ctx: ctx, cwd: opts.WorkingDir, stdin: opts.StdinFileName, onFilesSelected: opts.OnFilesSelected, readFile: configsource.New(ctx, opts.ReadFile, opts.ConfigConnections).ReadFile, log: opts.Log, logOut: opts.LogWriter, suppressWarnings: opts.SuppressWarnings, ruleNames: slices.Clone(opts.RuleNames)}
	a.defaultConfigProvenance = opts.ConfigProvenance
	a.networkPolicy = policy
	a.noIgnore = opts.NoIgnore
	if a.log == nil {
		a.log = func(...any) {}
	}
	if a.logOut == nil {
		a.logOut = io.Discard
	}
	a.customRead = opts.ReadFile != nil
	a.projects.ctx = ctx
	a.projects.readFile = a.readFile
	a.projects.ruleNames = a.ruleNames
	a.projects.configSources = opts.ConfigSources
	a.projects.skipConfig = opts.SkipProjectConfig
	a.configState = &configState{overlays: slices.Clone(opts.ConfigOverlays), onLoaded: opts.OnConfigLoaded, loaded: make(map[*Project]*configuration.Config), reports: make(map[*Project]configreport.Report)}
	var err error
	if a.cwd == "" {
		a.cwd, err = os.Getwd()
		if err != nil {
			a.cwd = "."
		}
	}
	a.cwd, err = filepath.Abs(a.cwd)
	if err != nil {
		return nil, err
	}
	if opts.ConfigFile != "" {
		path := opts.ConfigFile
		if !configsource.IsRemoteAddress(path) && !filepath.IsAbs(path) {
			path = filepath.Join(a.cwd, path)
		}
		source, err := a.rules.ReadContext(ctx, path, a.readFile, opts.ConfigSources, a.ruleNames...)
		if err != nil {
			return nil, err
		}
		a.defaultConfig = source.Config
		a.defaultConfigPath = opts.ConfigFile
		a.configState.source = source
	}
	for i, overlay := range a.configState.overlays {
		bound, err := overlay.BindPaths(a.cwd)
		if err != nil {
			return nil, err
		}
		a.configState.overlays[i] = bound
	}
	if a.stdin == "" {
		a.stdin = "<stdin>"
	}
	return a, nil
}
func (a *InputPreparer) WorkingDir() string                      { return a.cwd }
func (a *InputPreparer) ProjectAt(path string) (*Project, error) { return a.projects.At(path) }
func (a *InputPreparer) selectionLog(args ...any) {
	a.log(args...)
}

func (a *InputPreparer) Repository(dir string) (*PreparedBatch, error) {
	if dir == "" {
		dir = a.cwd
	}
	a.selectionLog("Linting workflows and actions in repository:", dir)
	project, err := a.projects.At(dir)
	if err != nil {
		return nil, err
	}
	if project == nil {
		if found, expected := discovery.WorkflowTypo(dir, files.New(a.ctx, nil, nil)); found != "" {
			return nil, fmt.Errorf("no workflows directory was found: %q looks misspelled; rename it to %q", found, expected)
		}
		return nil, fmt.Errorf("no project was found in any parent directories of %q. run actionlint inside a Git repository or provide explicit file paths", dir)
	}
	a.selectionLog("Detected project:", project.RootDir())
	if _, err := os.Stat(project.WorkflowsDir()); os.IsNotExist(err) {
		if found, expected := discovery.WorkflowTypo(dir, files.New(a.ctx, nil, nil)); found != "" {
			return nil, fmt.Errorf("no workflows directory was found: %q looks misspelled; rename it to %q", found, expected)
		}
	}
	metadata := &InputFiles{}
	linked := make(map[string]discovery.LinkedWorkflow)
	paths, err := discovery.Documents(a.ctx, project.RootDir(), files.New(a.ctx, nil, metadata.Add), discovery.Discovery{NoIgnore: a.noIgnore, LinkedWorkflows: linked})
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		a.filesSelected(paths)
		if found, expected := discovery.WorkflowTypo(dir, files.New(a.ctx, nil, nil)); found != "" {
			return nil, fmt.Errorf("no workflows directory was found: %q looks misspelled; rename it to %q", found, expected)
		}
		return nil, fmt.Errorf("no workflow or action files were found in %q", project.RootDir())
	}
	return a.discoveredFiles(paths, metadata.List(), project, linked)
}

func (a *InputPreparer) Directory(dir string, project *Project) (*PreparedBatch, error) {
	listed := &InputFiles{}
	paths, err := WorkflowPaths(files.New(a.ctx, nil, listed.Add), dir)
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		a.filesSelected(paths)
		return nil, fmt.Errorf("no YAML file was found in %q", dir)
	}
	return a.discoveredFiles(paths, listed.List(), project, nil)
}

func (a *InputPreparer) discoveredFiles(paths, metadata []string, project *Project, linked map[string]discovery.LinkedWorkflow) (*PreparedBatch, error) {
	a.selectionLog("Collected", len(paths), "YAML files")
	a.filesSelected(paths)
	result, err := a.readFiles(paths, project, nil, linked)
	if result != nil {
		inputs := &InputFiles{}
		for _, path := range result.Inputs {
			inputs.Add(path)
		}
		for _, path := range paths {
			inputs.Add(path)
		}
		for _, path := range metadata {
			inputs.Add(path)
		}
		result.Inputs = inputs.List()
	}
	return result, err
}

func (a *InputPreparer) filesSelected(paths []string) {
	if a.onFilesSelected != nil {
		a.onFilesSelected(slices.Clone(paths))
	}
}

// Files discovers each file's project when project is nil. Relative paths
// resolve from the process directory.
func (a *InputPreparer) Files(paths []string, project *Project) (*PreparedBatch, error) {
	selection, err := FindFiles(a.ctx, paths, a.noIgnore)
	if err != nil {
		return nil, err
	}
	return a.SelectedFiles(selection, project)
}

func (a *InputPreparer) SelectedFiles(selection FileSelection, project *Project) (*PreparedBatch, error) {
	paths := make([]string, 0, len(selection.Files))
	explicit := make(map[string]bool)
	for _, file := range selection.Files {
		paths = append(paths, file.Path)
		explicit[absPath(file.Path)] = file.Explicit
	}
	a.filesSelected(paths)
	if len(paths) == 0 {
		return &PreparedBatch{Sources: []InputFile{}, Inputs: selection.Inputs}, nil
	}
	result, err := a.readFiles(paths, project, explicit, selection.linkedWorkflows)
	if result != nil {
		result.Inputs = slices.Compact(slices.Sorted(slices.Values(append(result.Inputs, selection.Inputs...))))
	}
	return result, err
}

func (a *InputPreparer) Empty() (*PreparedBatch, error) {
	project, err := a.projects.At(a.cwd)
	if err != nil {
		return nil, err
	}
	result := &PreparedBatch{Sources: []InputFile{}}
	inputs := &InputFiles{}
	inputs.Add(a.defaultConfigPath)
	for _, path := range a.networkPolicy.Files() {
		inputs.Add(path)
	}
	if project != nil || a.defaultConfig != nil {
		if _, err := a.ConfigForProject(project); err != nil {
			return nil, err
		}
		a.configState.Lock()
		inputs.AddConfig(a.configState.loaded[project], a.configState.provenance[project], project, a.cwd)
		result.Configurations = append(result.Configurations, configurationSnapshot(a.configState.reports[project]))
		a.configState.Unlock()
	}
	result.Inputs = inputs.List()
	return result, nil
}

func (a *InputPreparer) ReadFiles(paths []string, project *Project) (*PreparedBatch, error) {
	return a.readFiles(paths, project, nil, nil)
}

func (a *InputPreparer) readFiles(paths []string, project *Project, explicit map[string]bool, linked map[string]discovery.LinkedWorkflow) (*PreparedBatch, error) {
	sources := make([]InputFile, 0, len(paths))
	configProjects := make([]*Project, 0, len(paths))
	var failedSourceConfigs []*configuration.Config
	var readErrors []error
	for _, path := range paths {
		link := linked[path]
		proj := project
		if proj == nil {
			var err error
			start := path
			if link.Repository != "" {
				start = link.Repository
			}
			proj, err = a.projects.At(start)
			if err != nil {
				return nil, err
			}
		}
		cfg, err := a.ConfigForProject(proj)
		if err != nil {
			return nil, err
		}
		configProjects = append(configProjects, proj)
		root := a.cwd
		if proj != nil {
			root = absPath(proj.RootDir())
		}
		if link.LogicalRoot != "" {
			root = link.LogicalRoot
		}
		fullPath := absPath(path)
		if !cfg.IncludesSelectedFile(fullPath, root, a.noIgnore || explicit[fullPath]) {
			continue
		}
		var content []byte
		switch {
		case link.Target == "":
			content, err = a.readFile(path)
		case a.customRead:
			content, err = link.ReadWith(path, a.readFile)
		default:
			content, err = link.Read(a.ctx)
		}
		if err != nil {
			failedSourceConfigs = append(failedSourceConfigs, cfg)
			readErrors = append(readErrors, fmt.Errorf("could not read %q: %w", path, err))
			continue
		}
		displayPath := displaypath.FromDirectory(a.cwd, fullPath)
		if !filepath.IsAbs(path) && filepath.Clean(path) == displayPath {
			displayPath = path
		}
		source := a.source(displayPath, content, proj)
		source.InputPath = fullPath
		source.LinkedWorkflow = link
		source.ExplicitFile = explicit[fullPath]
		sources = append(sources, source)
	}
	result, err := a.prepare(sources, configProjects...)
	if result != nil {
		result.FailedSourceConfigs = failedSourceConfigs
	}
	return result, errors.Join(errors.Join(readErrors...), err)
}

func (a *InputPreparer) ReadStdin(stdin io.Reader, normalizePath bool) (*PreparedBatch, error) {
	a.selectionLog("Reading the input from stdin")
	content, err := io.ReadAll(stdin)
	if err != nil {
		return nil, fmt.Errorf("could not read stdin: %w", err)
	}
	return a.Content(a.stdin, content, nil, normalizePath)
}

func (a *InputPreparer) Content(path string, content []byte, project *Project, normalizePath bool) (*PreparedBatch, error) {
	if project == nil && path != "<stdin>" {
		discoveryPath := path
		if !filepath.IsAbs(discoveryPath) {
			discoveryPath = filepath.Join(a.cwd, discoveryPath)
		}
		if _, err := os.Stat(discoveryPath); !errors.Is(err, os.ErrNotExist) {
			var err error
			project, err = a.projects.At(discoveryPath)
			if err != nil {
				return nil, err
			}
		}
	}
	source := a.source(path, content, project)
	source.InputPath = path
	if normalizePath {
		source.Path = displaypath.FromDirectory(a.cwd, path)
	}
	return a.prepare([]InputFile{source})
}

func (a *InputPreparer) source(path string, content []byte, project *Project) InputFile {
	cfg := a.defaultConfig
	if cfg == nil && project != nil {
		cfg = project.Config()
	}
	return InputFile{Path: path, Content: content, Config: cfg, Project: project}
}

func (a *InputPreparer) prepare(sources []InputFile, configProjects ...*Project) (*PreparedBatch, error) {
	for i := range sources {
		cfg, err := a.ConfigForProject(sources[i].Project)
		if err != nil {
			return nil, err
		}
		sources[i].Config = cfg
		sources[i].ConfigProvenance = a.ConfigProvenanceForProject(sources[i].Project)
	}
	projects := make([]*Project, 0, len(sources)+len(configProjects))
	projects = append(projects, configProjects...)
	for _, source := range sources {
		projects = append(projects, source.Project)
	}
	result := &PreparedBatch{Sources: sources}
	inputs := &InputFiles{}
	for _, source := range sources {
		path := source.InputPath
		if path != "" && path != "<stdin>" && !filepath.IsAbs(path) {
			path = filepath.Join(a.cwd, path)
		}
		inputs.Add(path)
	}
	inputs.Add(a.defaultConfigPath)
	for _, path := range a.networkPolicy.Files() {
		inputs.Add(path)
	}
	a.configState.Lock()
	seen := make(map[*Project]bool)
	for _, project := range projects {
		if !seen[project] {
			seen[project] = true
			inputs.AddConfig(a.configState.loaded[project], a.configState.provenance[project], project, a.cwd)
			result.Configurations = append(result.Configurations, configurationSnapshot(a.configState.reports[project]))
		}
	}
	a.configState.Unlock()
	result.Inputs = inputs.List()
	return result, nil
}
