package plugincommand

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/base/displaypath"
	"actionlint.kjanat.dev/v2/internal/base/files"
	"actionlint.kjanat.dev/v2/internal/base/loglevel"
	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/cli/exitcode"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/integrations/dependencycache"
	"actionlint.kjanat.dev/v2/internal/model/pluginreference"
	"actionlint.kjanat.dev/v2/internal/output"
	"actionlint.kjanat.dev/v2/internal/plugins/artifacts"
	"actionlint.kjanat.dev/v2/internal/plugins/installation"
	"actionlint.kjanat.dev/v2/internal/plugins/pluginregistry"
)

type RegistryOptions struct {
	Registry string
	Version  string
}

type undeclaredPluginError struct{ name string }

func (e undeclaredPluginError) Error() string {
	return fmt.Sprintf("plugin %q is not declared", e.name)
}

type Operation string

const (
	Search   Operation = "plugin search"
	Versions Operation = "plugin versions"
	Install  Operation = "plugin install"
	List     Operation = "plugin list"
	Update   Operation = "plugin update"
	Remove   Operation = "plugin remove"
	Sync     Operation = "plugin sync"
)

type RegistryRequest struct {
	Operation Operation
	Options   RegistryOptions
	Paths     []string

	Config   configuration.ConfigFileSelection
	JSON     bool
	Verbose  bool
	LogLevel loglevel.Level
}

func (r RegistryRequest) Run(ctx context.Context, streams output.Streams, acquisition dependencycache.Acquisition) (int, error) {
	name := ""
	if len(r.Paths) > 0 {
		name = r.Paths[0]
	}
	registry := r.Options.Registry
	if registry == "" {
		registry = pluginregistry.DefaultURL
	}
	if r.Operation == Search || r.Operation == Versions {
		return 0, r.discover(ctx, streams, registry, name, acquisition)
	}
	if r.Config.Disabled {
		return 0, exitcode.UsageError{Cause: errors.New("plugin management requires configuration; remove --no-config")}
	}
	if name == "" && (r.Options.Version != "" || r.Options.Registry != "") {
		return 0, exitcode.UsageError{Cause: errors.New("--version and --registry require a plugin name")}
	}
	cwd, err := os.Getwd()
	if err != nil {
		return 0, err
	}
	project, err := installation.OpenProject(ctx, checking.ConfigurationRules(), acquisition, cwd, r.Config.Path)
	if err != nil {
		return 0, err
	}
	project.StatusOptions.Warning = r.LogLevel.WarningSink(streams.Stderr)
	// Only an endpoint supplied in this invocation grants private-network
	// authority. Selecting configuration or an operation grants none.
	explicitEndpoint := r.Options.Registry
	if strings.Contains(name, "://") {
		explicitEndpoint = name
	}
	if explicitEndpoint != "" {
		grant, err := artifacts.ExplicitSource(explicitEndpoint)
		if err != nil {
			return 0, exitcode.UsageError{Cause: err}
		}
		project.StatusOptions.Network = grant
	}
	declared, content := slices.Clone(project.Manifest.References), project.Manifest.OriginalBytes()
	var selected pluginregistry.ResolvedPlugins
	switch r.Operation {
	case Install:
		if err := r.install(ctx, project, name); err != nil {
			return 0, err
		}
		selected = project.Releases
	case Update:
		if err := r.update(ctx, project, name); err != nil {
			return 0, err
		}
		selected = project.Releases
	case Remove:
		if err := removePlugin(ctx, project, name, r.Options.Registry); err != nil {
			return 0, err
		}
		selected = project.Releases
	case Sync:
		selected, err = project.SelectedPlugins(ctx, project.Manifest.References)
		if err != nil {
			return 0, err
		}
		if err := selected.RefreshDeclaredStatuses(ctx, project.Manifest.References, project.StatusOptions); err != nil {
			return 0, err
		}
		if err := pluginregistry.Sync(ctx, selected, acquisition); err != nil {
			return 0, err
		}
		if err := project.SyncDirect(ctx); err != nil {
			return 0, err
		}
	case List:
		selected, err = project.SelectedPlugins(ctx, project.Manifest.References)
		if err != nil {
			return 0, err
		}
	case Search, Versions:
		return 0, r.discover(ctx, streams, registry, name, acquisition)
	default:
		return 0, fmt.Errorf("unsupported plugin operation %q", r.Operation)
	}
	if r.Verbose {
		changed := !bytes.Equal(content, project.Manifest.OriginalBytes())
		if err := writeDeclarationChanges(streams.Stderr, displaypath.FromDirectory(files.PhysicalPath(cwd), project.Manifest.Path), declared, project.Manifest.References, changed); err != nil {
			return 0, err
		}
	}
	if r.JSON {
		return 0, output.WriteJSONRecord(streams.Stdout, struct {
			pluginregistry.ResolvedPlugins
			Direct []string `json:"direct,omitempty"`
		}{selected, project.DirectSources()})
	}
	for _, p := range selected.Plugins {
		if _, err := fmt.Fprintf(streams.Stdout, "%s@%s (%s) sha256:%s\n", p.Name, p.Version, p.Selector, p.SHA256); err != nil {
			return 0, err
		}
	}
	for _, source := range project.DirectSources() {
		if _, err := fmt.Fprintln(streams.Stdout, source); err != nil {
			return 0, err
		}
	}
	if len(selected.Plugins) == 0 && len(project.DirectSources()) == 0 {
		_, err = fmt.Fprintln(streams.Stdout, "No plugins installed.")
	}
	return 0, err
}

func RequestedPlugin(name string, options RegistryOptions, existing []pluginreference.Reference) (pluginreference.Reference, error) {
	ref, err := pluginreference.ParsePluginReference(name)
	if err != nil {
		return pluginreference.Reference{}, exitcode.UsageError{Cause: err}
	}
	if ref.DirectSource() != "" {
		if options.Version != "" || options.Registry != "" {
			return pluginreference.Reference{}, exitcode.UsageError{Cause: errors.New("direct plugin URLs cannot use --version or --registry; change the URL and SHA256 pin instead")}
		}
		return ref, nil
	}
	if strings.Contains(name, "@") && options.Version != "" && ref.Version() != options.Version {
		return pluginreference.Reference{}, exitcode.UsageError{Cause: errors.New("plugin @version conflicts with --version")}
	}
	index, err := RequestedPluginIndex(ref, options.Registry, existing)
	if err != nil {
		return pluginreference.Reference{}, err
	}
	if index >= 0 && !strings.Contains(name, "@") && options.Version == "" && options.Registry == "" {
		return existing[index], nil
	}
	version, registry := ref.Version(), ref.Registry()
	if index >= 0 {
		registry = existing[index].Registry()
		if !strings.Contains(name, "@") {
			version = existing[index].Version()
		}
	}
	if options.Version != "" {
		version = options.Version
	}
	if options.Registry != "" {
		registry = options.Registry
	}
	ref, err = pluginreference.New(ref.Name(), version, registry)
	if err != nil {
		return pluginreference.Reference{}, exitcode.UsageError{Cause: err}
	}
	return ref, nil
}

// RequestedPluginIndex scopes aliases to the registry that assigns them.
func RequestedPluginIndex(ref pluginreference.Reference, registry string, existing []pluginreference.Reference) (int, error) {
	index, named, count := -1, -1, 0
	for i, old := range existing {
		if old.Name() != ref.Name() {
			continue
		}
		named, count = i, count+1
		if registry != "" && !pluginregistry.SameRegistry(old.Registry(), registry) {
			continue
		}
		if index >= 0 {
			return -1, exitcode.UsageError{Cause: fmt.Errorf("plugin %q is declared in multiple registries; select --registry", ref.Name())}
		}
		index = i
	}
	if index < 0 && registry != "" && !ref.IsAlias() {
		if count > 1 {
			return -1, exitcode.UsageError{Cause: fmt.Errorf("plugin %q is declared in multiple registries; select an existing --registry", ref.Name())}
		}
		index = named
	}
	return index, nil
}

func (r RegistryRequest) install(ctx context.Context, project *installation.Project, name string) error {
	refs := slices.Clone(project.Manifest.References)
	var err error
	if name != "" {
		name, err = installation.PinSource(ctx, name, project.StatusOptions.Acquisition)
		if err != nil {
			return err
		}
		ref, err := RequestedPlugin(name, r.Options, refs)
		if err != nil {
			return err
		}
		if ref.IsAlias() {
			index, lookupErr := DeclaredPlugin(ctx, project, refs, name, r.Options.Registry)
			if lookupErr == nil {
				explicitVersion := strings.Contains(name, "@") || r.Options.Version != ""
				name = refs[index].Name()
				if explicitVersion {
					name += "@" + ref.Version()
				}
				ref, err = RequestedPlugin(name, r.Options, refs)
				if err != nil {
					return err
				}
			} else {
				if _, ok := errors.AsType[undeclaredPluginError](lookupErr); !ok {
					return lookupErr
				}
			}
		}
		index, err := RequestedPluginIndex(ref, r.Options.Registry, refs)
		if err != nil {
			return err
		}
		if index < 0 {
			refs = append(refs, ref)
		} else {
			refs[index] = ref
		}
	}
	if len(refs) == 0 {
		return nil
	}
	if err := project.Resolve(ctx, refs, nil); err != nil {
		return err
	}
	return project.Save(ctx, refs)
}

func (r RegistryRequest) update(ctx context.Context, project *installation.Project, name string) error {
	refs := slices.Clone(project.Manifest.References)
	update := refs
	if name != "" {
		index, err := DeclaredPlugin(ctx, project, refs, name, r.Options.Registry)
		if err != nil {
			return err
		}
		requested, err := RequestedPlugin(name, r.Options, nil)
		if err != nil {
			return err
		}
		ref := refs[index]
		// A direct URL pins its artifact and has no version to replace.
		if ref.DirectSource() == "" && (r.Options.Version != "" || strings.Contains(name, "@")) {
			ref, err = pluginreference.New(ref.Name(), requested.Version(), ref.Registry())
			if err != nil {
				return exitcode.UsageError{Cause: err}
			}
		}
		refs[index] = ref
		update = []pluginreference.Reference{ref}
	}
	if len(refs) == 0 {
		return nil
	}
	if err := project.Resolve(ctx, refs, update); err != nil {
		return err
	}
	return project.Save(ctx, refs)
}

func removePlugin(ctx context.Context, project *installation.Project, name, registry string) error {
	refs := slices.Clone(project.Manifest.References)
	index, err := DeclaredPlugin(ctx, project, refs, name, registry)
	if err != nil {
		return err
	}
	refs = slices.Delete(refs, index, index+1)
	project.Manifest.References = slices.Clone(refs)
	selected, err := project.SelectedPlugins(ctx, project.Manifest.References)
	if err != nil {
		return err
	}
	project.Releases = selected
	return project.Save(ctx, refs)
}

// DeclaredPlugin consults only declarations and recorded pins, and ignores
// shorthands from another registry.
func DeclaredPlugin(ctx context.Context, project *installation.Project, refs []pluginreference.Reference, name, registry string) (int, error) {
	requested, err := pluginreference.ParsePluginReference(name)
	if err != nil {
		return -1, exitcode.UsageError{Cause: err}
	}
	index := -1
	for i, ref := range refs {
		if registry != "" && !pluginregistry.SameRegistry(ref.Registry(), registry) {
			continue
		}
		matches := requested.Name() == ref.Name()
		for _, pin := range project.Releases.Plugins {
			if pin.Matches(ref) && (strings.EqualFold(pin.Name, requested.Name()) || pin.Alias != "" && pin.Alias == requested.Name()) {
				matches = true
			}
		}
		if !matches {
			continue
		}
		if index >= 0 {
			return -1, fmt.Errorf("plugin %q is declared in multiple registries; select --registry", name)
		}
		index = i
	}
	if index < 0 && requested.IsAlias() {
		// Alias convenience uses the selected release's cached registry evidence,
		// scoped to the declaration's authority; config itself stays canonical.
		for i, ref := range refs {
			if ref.DirectSource() != "" || registry != "" && !pluginregistry.SameRegistry(ref.Registry(), registry) {
				continue
			}
			client, err := pluginregistry.NewWithGrant(ref, pluginregistry.StatusOptions{Network: project.StatusOptions.Network, Acquisition: project.StatusOptions.Acquisition})
			if err != nil {
				return -1, err
			}
			pin, err := client.Lookup(ctx, ref.Name(), ref.Version())
			if err != nil {
				return -1, err
			}
			if pin.Alias != requested.Name() {
				continue
			}
			if index >= 0 {
				return -1, fmt.Errorf("plugin %q is declared in multiple registries; select --registry", name)
			}
			index = i
		}
	}
	if index < 0 {
		return -1, undeclaredPluginError{name: name}
	}
	return index, nil
}

func writeDeclarationChanges(w io.Writer, path string, before, after []pluginreference.Reference, changed bool) error {
	identity := func(ref pluginreference.Reference) string {
		if source := ref.DirectSource(); source != "" {
			return source
		}
		return ref.Name() + "\x00" + ref.Registry()
	}
	label := func(ref pluginreference.Reference) string {
		if ref.DirectSource() == "" && ref.Registry() != "" {
			return ref.String() + " (registry " + ref.Registry() + ")"
		}
		return ref.String()
	}
	previous := make(map[string]pluginreference.Reference, len(before))
	for _, ref := range before {
		previous[identity(ref)] = ref
	}
	lines := []string{"configuration: " + path}
	for _, ref := range after {
		old, found := previous[identity(ref)]
		delete(previous, identity(ref))
		switch {
		case !found:
			lines = append(lines, "added "+label(ref))
		case old == ref:
			lines = append(lines, "kept "+label(ref))
		case old.String() == ref.String() && old.CandidateDigest() != ref.CandidateDigest():
			lines = append(lines, "updated "+label(old)+" sha256:"+old.CandidateDigest()+" to "+label(ref)+" sha256:"+ref.CandidateDigest())
		default:
			lines = append(lines, "updated "+label(old)+" to "+label(ref))
		}
	}
	for _, ref := range before {
		if _, removed := previous[identity(ref)]; removed {
			lines = append(lines, "removed "+label(ref))
		}
	}
	if changed {
		lines = append(lines, path+" changed")
	} else {
		lines = append(lines, path+" unchanged")
	}
	for _, line := range lines {
		if _, err := fmt.Fprintln(w, "verbose: "+line); err != nil {
			return err
		}
	}
	return nil
}

func (r RegistryRequest) discover(ctx context.Context, streams output.Streams, registry, name string, acquisition dependencycache.Acquisition) error {
	client, err := pluginregistry.New(registry, acquisition)
	if err != nil {
		return exitcode.UsageError{Cause: err}
	}
	if r.Operation == Search {
		plugins, err := client.Search(ctx, name)
		if err != nil {
			return err
		}
		if r.JSON {
			return output.WriteJSONRecord(streams.Stdout, plugins)
		}
		for _, p := range plugins {
			if _, err := fmt.Fprintf(streams.Stdout, "%s\t%s\t%s\n", p.Name, p.PluginID, strings.Join(p.Aliases, ", ")); err != nil {
				return err
			}
		}
		if len(plugins) == 0 {
			_, err = fmt.Fprintln(streams.Stdout, "No matching plugins published.")
		}
		return err
	}
	ref, err := pluginreference.ParsePluginReference(name)
	if err != nil {
		return exitcode.UsageError{Cause: err}
	}
	versions, err := client.ListVersions(ctx, ref.Name())
	if err != nil {
		return err
	}
	if r.JSON {
		return output.WriteJSONRecord(streams.Stdout, versions)
	}
	for _, v := range versions {
		support := v.Host
		line := v.Version.Version + "\t" + string(support.Status)
		if support.Reason != "" {
			line += ": " + support.Reason
		}
		if _, err := fmt.Fprintln(streams.Stdout, line); err != nil {
			return err
		}
		for _, evidence := range v.Compatibility {
			if _, err := fmt.Fprintf(streams.Stdout, "  %q@%q %q: %q\n", evidence.Host.Name, evidence.Host.Revision, evidence.Policy, evidence.Outcome); err != nil {
				return err
			}
		}
	}
	return nil
}
