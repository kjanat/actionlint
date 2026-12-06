// Package installation resolves, verifies and saves a project's plugin
// declarations, and inspects artifacts before they are installed.
package installation

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/configuration/plugins"
	"actionlint.kjanat.dev/v2/internal/input/discovery"
	"actionlint.kjanat.dev/v2/internal/integrations/dependencycache"
	"actionlint.kjanat.dev/v2/internal/model/toolmanifest"
	"actionlint.kjanat.dev/v2/internal/plugins/artifacts"
	"actionlint.kjanat.dev/v2/internal/plugins/artifacts/oci"

	"actionlint.kjanat.dev/v2/internal/model/pluginreference"
	"actionlint.kjanat.dev/v2/internal/plugins/pluginacquisition"
	"actionlint.kjanat.dev/v2/internal/plugins/pluginregistry"
	"actionlint.kjanat.dev/v2/internal/plugins/toolproviders"
)

type Project struct {
	Manifest      *plugins.File
	Releases      pluginregistry.ResolvedPlugins
	StatusOptions pluginregistry.StatusOptions
	// DefaultPlugins marks Manifest.References as the registry defaults chosen
	// for configuration that omits plugins. Their releases resolve through the
	// cached selection for each name and version selector.
	DefaultPlugins bool
	// RequestedPath keeps the logical configuration path before symlink
	// resolution so plugin activation can still refuse symlinked directories.
	RequestedPath string
}

func (p *Project) DirectSources() []string {
	var sources []string
	for _, ref := range p.Manifest.References {
		if source := ref.DirectSource(); source != "" {
			sources = append(sources, source)
		}
	}
	return sources
}

// SyncDirect restores directly declared artifacts without registry resolution.
func (p *Project) SyncDirect(ctx context.Context) error {
	for _, source := range p.DirectSources() {
		if _, err := artifacts.Resolve(ctx, source, p.artifactOptions()); err != nil {
			return err
		}
		if pluginreference.IsOCI(source) {
			if err := oci.PullLayers(ctx, source, p.artifactOptions()); err != nil {
				return err
			}
		}
	}
	return nil
}

func selectionConfigPath(directory, selected string) (string, error) {
	if selected != "" {
		return selected, nil
	}
	repository := discovery.RepositoryRoot(directory)
	if repository == "" {
		return "", errors.New("no repository found; select configuration with --config")
	}
	selfRepo := discovery.PhysicalRepositoryRoot(repository)
	githubDir := filepath.Join(selfRepo, ".github")
	if resolved, err := filepath.EvalSymlinks(githubDir); err == nil && resolved != githubDir {
		targetRepo := discovery.PhysicalRepositoryRoot(resolved)
		if targetRepo != "" && targetRepo != selfRepo {
			return "", fmt.Errorf("plugin config symlink refused: %s", filepath.Join(repository, ".github"))
		}
	}
	path, err := plugins.FindOrDefaultPath(filepath.Join(repository, ".github"))
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		if targetRepo := discovery.PhysicalRepositoryRoot(filepath.Dir(resolved)); targetRepo != "" && targetRepo != selfRepo {
			return "", fmt.Errorf("plugin config symlink refused: %s", path)
		}
	}
	return path, nil
}

func projectConfigPath(directory, selected string) (string, error) {
	if selected != "" {
		return selected, nil
	}
	repository := discovery.RepositoryRoot(directory)
	if repository == "" {
		return "", errors.New("no repository found; select configuration with --config")
	}
	directory = filepath.Join(repository, ".github")
	if err := plugins.ValidateLocalPath(filepath.Join(discovery.PhysicalRepositoryRoot(repository), ".github")); err != nil {
		return "", err
	}
	return plugins.FindOrDefaultPath(directory)
}

func OpenProject(ctx context.Context, rules configuration.RuleSet, acquisition dependencycache.Acquisition, directory, configPath string) (*Project, error) {
	path, err := projectConfigPath(directory, configPath)
	if err != nil {
		return nil, err
	}
	manifest, err := plugins.Open(ctx, rules, path, acquisition.Connections)
	if err != nil {
		return nil, err
	}
	return &Project{Manifest: manifest, Releases: pluginregistry.ResolvedPlugins{Plugins: []pluginregistry.Pin{}}, StatusOptions: pluginregistry.StatusOptions{Acquisition: acquisition}}, nil
}

func (p *Project) SelectedPlugins(ctx context.Context, refs []pluginreference.Reference) (pluginregistry.ResolvedPlugins, error) {
	selected := pluginregistry.ResolvedPlugins{Plugins: []pluginregistry.Pin{}}
	for _, ref := range refs {
		if source := ref.DirectSource(); source != "" {
			continue
		}
		if digest := ref.CandidateDigest(); digest != "" {
			client, err := pluginregistry.NewWithGrant(ref, p.StatusOptions)
			if err != nil {
				return pluginregistry.ResolvedPlugins{}, err
			}
			pin, err := client.LookupCandidate(ctx, ref.Name(), ref.Version(), digest)
			if err != nil {
				return pluginregistry.ResolvedPlugins{}, err
			}
			selected.Plugins = append(selected.Plugins, pin)
			continue
		}
		client, err := pluginregistry.NewWithGrant(ref, p.StatusOptions)
		if err != nil {
			return pluginregistry.ResolvedPlugins{}, err
		}
		var pin pluginregistry.Pin
		if p.DefaultPlugins {
			pin, err = client.ResolveCached(ctx, ref.Name(), ref.Version())
		} else {
			pin, err = client.Lookup(ctx, ref.Name(), ref.Version())
		}
		if err != nil {
			return pluginregistry.ResolvedPlugins{}, err
		}
		selected.Plugins = append(selected.Plugins, pin)
	}
	return selected, selected.Validate()
}

func (p *Project) Resolve(ctx context.Context, refs, update []pluginreference.Reference) error {
	selected := make([]pluginregistry.Pin, 0, len(refs))
	clients := make([]*pluginregistry.Client, 0, len(refs))
	for _, ref := range refs {
		if source := ref.DirectSource(); source != "" {
			if toolmanifest.IsLocalManifest(source) {
				if err := toolproviders.ValidateLocalProvider(ctx, source); err != nil {
					return err
				}
				continue
			}
			options := p.artifactOptions()
			pulled, err := artifacts.Resolve(ctx, source, options)
			if err != nil {
				return err
			}
			if pulled.Info.Kind == artifacts.ProviderManifest {
				if err := toolproviders.ValidateProviderArtifact(ctx, pulled, options); err != nil {
					return err
				}
			}
			if pluginreference.IsOCI(source) {
				if err := oci.PullLayers(ctx, source, p.artifactOptions()); err != nil {
					return err
				}
			}
			continue
		}
		client, err := pluginregistry.NewWithGrant(ref, p.StatusOptions)
		if err != nil {
			return err
		}
		var pin pluginregistry.Pin
		candidate := strings.HasPrefix(ref.Registry(), "file:")
		updating := slices.Contains(update, ref)
		switch {
		case candidate && !updating && ref.CandidateDigest() != "":
			pin, err = client.LookupCandidate(ctx, ref.Name(), ref.Version(), ref.CandidateDigest())
		case candidate:
			// Explicit install resolves the current staging bytes. Only update can
			// replace an existing bound digest.
			pin, err = client.Resolve(ctx, ref.Name(), ref.Version())
		case ref.Version() != "latest" && !ref.IsAlias() && !updating:
			pin, err = client.Lookup(ctx, ref.Name(), ref.Version())
		default:
			pin, err = client.Resolve(ctx, ref.Name(), ref.Version())
		}
		if err != nil {
			return err
		}
		pin.Selector = ref.Version()
		if ref.IsAlias() {
			pin.Alias = ref.Name()
		}
		if err := p.Releases.CheckResolved(pin, ref); err != nil {
			return err
		}
		if err := p.checkConfiguredRelease(ctx, pin, ref); err != nil {
			return err
		}
		selected = append(selected, pin)
		clients = append(clients, client)
	}
	next := pluginregistry.ResolvedPlugins{Plugins: selected}
	if err := next.Validate(); err != nil {
		return err
	}
	if err := next.CheckStatuses(ctx, p.StatusOptions); err != nil {
		return err
	}
	if err := pluginregistry.Sync(ctx, next, p.StatusOptions.Acquisition); err != nil {
		return err
	}
	for _, pin := range next.Plugins {
		if pin.Kind != artifacts.ProviderManifest {
			continue
		}
		options := p.artifactOptions()
		pulled, err := artifacts.Resolve(ctx, pin.Source(), options)
		if err != nil {
			return fmt.Errorf("plugin %s@%s: %w", pin.Name, pin.Version, err)
		}
		if pulled.Info.Kind != artifacts.ProviderManifest {
			return fmt.Errorf("plugin %s@%s: expected a process provider manifest, found %s", pin.Name, pin.Version, pulled.Info.Kind)
		}
		if err := toolproviders.ValidateProviderArtifact(ctx, pulled, options); err != nil {
			return fmt.Errorf("plugin %s@%s: %w", pin.Name, pin.Version, err)
		}
	}
	for i, pin := range next.Plugins {
		if pin.Origin != "candidate" {
			continue
		}
		options := p.artifactOptions()
		options.PullOCI = oci.Cached
		if err := clients[i].RememberCandidate(ctx, pin, options); err != nil {
			return err
		}
	}
	p.Releases = next
	return nil
}

func (p *Project) checkConfiguredRelease(ctx context.Context, pin pluginregistry.Pin, ref pluginreference.Reference) error {
	for _, configured := range p.Manifest.References {
		if configured.Name() != pin.Name || configured.IsAlias() || configured.Version() == "latest" {
			continue
		}
		client, err := pluginregistry.NewWithGrant(configured, p.StatusOptions)
		if err != nil {
			return err
		}
		var previous pluginregistry.Pin
		switch {
		case configured.CandidateDigest() != "":
			previous, err = client.LookupCandidate(ctx, configured.Name(), configured.Version(), configured.CandidateDigest())
		case strings.HasPrefix(configured.Registry(), "file:"):
			// A new candidate declaration has no previous release evidence to
			// compare.
			continue
		default:
			previous, err = client.Lookup(ctx, configured.Name(), configured.Version())
		}
		if err != nil {
			return err
		}
		baseline := pluginregistry.ResolvedPlugins{Plugins: []pluginregistry.Pin{previous}}
		if err := baseline.CheckResolved(pin, ref); err != nil {
			return err
		}
	}
	return nil
}

// ResolvedDeclarations replaces selectors with exact release versions.
func (p *Project) ResolvedDeclarations(ctx context.Context, refs []pluginreference.Reference) ([]pluginreference.Reference, error) {
	resolved := make([]pluginreference.Reference, 0, len(refs))
	for _, ref := range refs {
		if ref.DirectSource() != "" {
			resolved = append(resolved, ref)
			continue
		}
		var selected *pluginregistry.Pin
		for _, pin := range p.Releases.Plugins {
			if pin.Matches(ref) && (ref.Version() == "latest" || ref.Version() == pin.Version || ref.Version() == pin.Selector) {
				selected = new(pin)
				break
			}
		}
		if selected == nil {
			if ref.IsAlias() || ref.Version() == "latest" {
				return nil, fmt.Errorf("resolve plugin %s before saving its declaration", ref.String())
			}
			resolved = append(resolved, ref)
			continue
		}
		client, err := pluginregistry.NewWithGrant(ref, p.StatusOptions)
		if err != nil {
			return nil, err
		}
		var verified pluginregistry.Pin
		if selected.Origin == "candidate" {
			verified, err = client.LookupCandidate(ctx, selected.Name, selected.Version, selected.SHA256)
		} else {
			verified, err = client.Lookup(ctx, selected.Name, selected.Version)
		}
		if err != nil {
			return nil, err
		}
		if !verified.SameRelease(*selected) {
			return nil, fmt.Errorf("registry release disagrees with selected artifact for %s@%s", selected.Name, selected.Version)
		}
		var declaration pluginreference.Reference
		if selected.Origin == "candidate" {
			declaration, err = pluginreference.NewCandidate(selected.Name, selected.Version, ref.Registry(), selected.SHA256)
		} else {
			declaration, err = pluginreference.New(selected.Name, selected.Version, ref.Registry())
		}
		if err != nil {
			return nil, err
		}
		resolved = append(resolved, declaration)
	}
	return resolved, nil
}

// Save writes the exact plugin declarations after checking configuration for concurrent edits.
func (p *Project) Save(ctx context.Context, refs []pluginreference.Reference) error {
	resolved, err := p.ResolvedDeclarations(ctx, refs)
	if err != nil {
		return err
	}
	return p.Manifest.Save(ctx, resolved)
}

func (p *Project) artifactOptions() artifacts.Options {
	options := pluginacquisition.ArtifactOptions(p.StatusOptions.Acquisition)
	options.Network = p.StatusOptions.Network
	return options
}
