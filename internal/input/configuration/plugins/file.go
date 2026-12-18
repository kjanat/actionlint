package plugins

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"actionlint.kjanat.dev/v2/internal/base/files"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/configuration/configsource"
	"actionlint.kjanat.dev/v2/internal/input/configuration/document"
	"actionlint.kjanat.dev/v2/internal/input/discovery"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp"
	"actionlint.kjanat.dev/v2/internal/model/bundledproviders"
	"actionlint.kjanat.dev/v2/internal/model/pluginreference"
)

type ReadMode uint8

const (
	CompleteConfiguration ReadMode = iota
	PluginDeclarationsOnly
)

const MaxFileBytes = 4 << 20

type File struct {
	Path       string
	References []pluginreference.Reference
	Declared   bool
	Exists     bool
	original   []byte
	parsed     *document.Editor
	snapshots  map[string][]byte
	merged     *document.Node
	readSource func(context.Context, string) ([]byte, error)
}

func Open(ctx context.Context, rules configuration.RuleSet, path string, connections acquisitionhttp.Connections) (*File, error) {
	return Read(ctx, rules, path, func(ctx context.Context, path string) ([]byte, error) {
		return readPluginManifest(ctx, path, connections)
	}, CompleteConfiguration, nil)
}

func Read(ctx context.Context, rules configuration.RuleSet, path string, read func(context.Context, string) ([]byte, error), mode ReadMode, files *document.Files) (*File, error) {
	absolute, err := configsource.NormalizeAddress(path)
	if err != nil {
		return nil, err
	}
	var checkout, physical string
	if configsource.IsRemoteAddress(absolute) {
		absolute = path
	} else {
		checkout = discovery.SelectingRepository(absolute)
		if checkout != "" {
			physical, err = filepath.EvalSymlinks(checkout)
			if err == nil {
				absolute, err = pluginSourcePath(absolute, checkout, physical)
			}
		} else {
			absolute, err = physicalPluginManifestPath(absolute)
		}
		if err != nil {
			return nil, err
		}
	}
	manifest := &File{Path: absolute, snapshots: map[string][]byte{}, readSource: read}
	data, err := manifest.read(ctx, absolute)
	if errors.Is(err, os.ErrNotExist) {
		manifest.snapshots[absolute] = nil
		return manifest, nil
	}
	if err != nil {
		return nil, err
	}
	manifest.original, manifest.Exists = data, true
	manifest.snapshots[absolute] = bytes.Clone(data)
	loaded, err := configuration.LoadSources(absolute, files, func(name string) ([]byte, error) {
		if name == absolute {
			return bytes.Clone(data), nil
		}
		name, err := pluginSourcePath(name, checkout, physical)
		if err != nil {
			return nil, err
		}
		return manifest.read(ctx, name)
	}, func(origin string, source *document.Node) (*document.Node, error) {
		value := source.Value()
		if err := ValidateRoot(value); err != nil {
			return nil, err
		}
		if err := configuration.ValidateSourcePaths(origin, value); err != nil {
			return nil, err
		}
		var err error
		if mode == PluginDeclarationsOnly {
			value, err = pluginDependencyNode(value)
			if err == nil {
				value, err = rules.NormalizeForMerge(value)
			}
		} else {
			value, err = rules.NormalizeForMerge(value)
		}
		if err != nil {
			return nil, err
		}
		return document.Capture(value, source.Origins()), nil
	})
	if err != nil {
		return nil, err
	}
	for name, content := range loaded.Contents {
		if name == absolute {
			continue
		}
		name, err := pluginSourcePath(name, checkout, physical)
		if err != nil {
			return nil, err
		}
		manifest.snapshots[name] = bytes.Clone(content)
	}
	manifest.original, manifest.parsed = manifest.snapshots[absolute], loaded.Selected
	merged := loaded.Root.Value()
	manifest.merged = loaded.Root
	manifest.References, manifest.Declared, err = References(merged)
	if err != nil {
		return nil, fmt.Errorf("plugins in %s: %w", absolute, err)
	}
	if mode == PluginDeclarationsOnly && manifest.Declared {
		root, ok := merged.(map[string]any)
		if !ok {
			return nil, errors.New("config must be a mapping")
		}
		manifest.merged = document.Capture(selectFields(root, "plugins", "extends"), loaded.Root.Origins())
	}
	return manifest, nil
}

func pluginSourcePath(name, checkout, physical string) (string, error) {
	if configsource.IsRemoteAddress(name) {
		return name, nil
	}
	absolute, err := filepath.Abs(name)
	if err != nil || checkout == "" {
		return absolute, err
	}
	// Only normalize the checkout prefix used by the selected manifest.
	// Keep inherited links below it visible to ValidateLocalPath.
	if relative, err := filepath.Rel(checkout, absolute); err == nil && filepath.IsLocal(relative) {
		return filepath.Join(physical, relative), nil
	}
	return absolute, nil
}

func pluginDependencyNode(value any) (any, error) {
	if _, _, err := References(value); err != nil {
		return nil, err
	}
	root, ok := value.(map[string]any)
	if !ok {
		return nil, errors.New("config must be a mapping")
	}
	projected := map[string]any{}
	for _, key := range []string{"plugins", "extends"} {
		if v, ok := root[key]; ok {
			projected[key] = v
		}
	}
	if tools, ok := root["tools"].(map[string]any); ok {
		selected := map[string]any{}
		for _, name := range bundledproviders.Names() {
			if tool, exists := tools[name]; exists {
				if fields, ok := tool.(map[string]any); ok {
					selected[name] = selectFields(fields, "enabled", "backend")
				} else {
					selected[name] = tool
				}
			}
		}
		projected["tools"] = selected
	} else if value, exists := root["tools"]; exists {
		projected["tools"] = value
	}
	if lint, ok := root["lint"].(map[string]any); ok {
		selected := selectFields(lint, "enabled", "experimental")
		if rules, ok := lint["rules"].(map[string]any); ok {
			selectedRules := selectFields(rules, "preset", "disable")
			for _, group := range []string{"correctness", "suspicious", "security", "conventions", "style", "policy", "external", "plugins", "nursery"} {
				if value, exists := rules[group]; exists {
					if fields, ok := value.(map[string]any); ok {
						keys := append([]string{"level", "preset"}, bundledproviders.Names()...)
						selectedRules[group] = selectFields(fields, keys...)
					} else {
						selectedRules[group] = value
					}
				}
			}
			selected["rules"] = selectedRules
		} else if value, exists := lint["rules"]; exists {
			selected["rules"] = value
		}
		projected["lint"] = selected
	} else if value, exists := root["lint"]; exists {
		projected["lint"] = value
	}
	if overrides, ok := root["overrides"].([]any); ok {
		entries := make([]any, 0, len(overrides))
		for _, entry := range overrides {
			fields, ok := entry.(map[string]any)
			if !ok {
				entries = append(entries, entry)
				continue
			}
			selection := selectFields(fields, "tools", "lint")
			projectedEntry, err := pluginDependencyNode(selection)
			if err != nil {
				return nil, err
			}
			selected, ok := projectedEntry.(map[string]any)
			if !ok {
				return nil, errors.New("override must be a mapping")
			}
			for _, key := range []string{"includes", "excludes"} {
				if value, exists := fields[key]; exists {
					selected[key] = value
				}
			}
			entries = append(entries, selected)
		}
		projected["overrides"] = entries
	} else if value, exists := root["overrides"]; exists {
		projected["overrides"] = value
	}
	return projected, nil
}

func selectFields(source map[string]any, keys ...string) map[string]any {
	selected := map[string]any{}
	for _, key := range keys {
		if value, ok := source[key]; ok {
			selected[key] = value
		}
	}
	return selected
}

func physicalPluginManifestPath(absolute string) (string, error) {
	base := filepath.Dir(absolute)
	for {
		_, err := os.Lstat(base)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrNotExist) || filepath.Dir(base) == base {
			return "", err
		}
		base = filepath.Dir(base)
	}
	physical, err := filepath.EvalSymlinks(base)
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(base, absolute)
	if err != nil {
		return "", err
	}
	return filepath.Join(physical, relative), nil
}

func ValidateLocalPath(path string) error {
	for current := path; ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("plugin config symlink refused: %s", current)
		}
		if filepath.Dir(current) == current {
			return nil
		}
	}
}

func readPluginManifest(ctx context.Context, path string, connections acquisitionhttp.Connections) ([]byte, error) {
	if configsource.IsRemoteAddress(path) {
		return configsource.New(ctx, nil, connections).ReadConfig(path)
	}
	if err := ValidateLocalPath(path); err != nil {
		return nil, err
	}
	return ReadSource(ctx, path, connections)
}

func ReadSource(ctx context.Context, path string, connections acquisitionhttp.Connections) ([]byte, error) {
	if configsource.IsRemoteAddress(path) {
		return configsource.New(ctx, nil, connections).ReadConfig(path)
	}
	file, err := files.OpenRegular(ctx, path)
	if errors.Is(err, files.ErrNotRegular) {
		return nil, errors.New("configuration must be a regular file")
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > MaxFileBytes {
		return nil, errors.New("configuration file exceeds 4 MiB")
	}
	data, err := io.ReadAll(io.LimitReader(file, MaxFileBytes+1))
	if len(data) > MaxFileBytes {
		return nil, errors.New("configuration file exceeds 4 MiB")
	}
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return append([]byte{}, data...), nil
}

// CheckUnchanged checks every inherited file as well as the edited leaf.
func (m *File) CheckUnchanged(ctx context.Context) error {
	for path, original := range m.snapshots {
		current, err := m.read(ctx, path)
		if errors.Is(err, os.ErrNotExist) && original == nil {
			continue
		}
		if err != nil {
			return err
		}
		if original == nil || !bytes.Equal(current, original) {
			return fmt.Errorf("plugin config changed during operation (%s); retry", path)
		}
	}
	return nil
}

func (m *File) read(ctx context.Context, path string) ([]byte, error) {
	read := m.readSource
	if read == nil {
		read = func(ctx context.Context, path string) ([]byte, error) {
			return readPluginManifest(ctx, path, acquisitionhttp.Connections{})
		}
	}
	return configsource.New(ctx, func(name string) ([]byte, error) {
		return read(ctx, name)
	}, acquisitionhttp.Connections{}).ReadFile(path)
}

func (m *File) OriginalBytes() []byte {
	return slices.Clone(m.original)
}

func (m *File) Save(ctx context.Context, refs []pluginreference.Reference) (err error) {
	if configsource.IsRemoteAddress(m.Path) {
		return errors.New("remote config sources are read-only; select a local file to edit plugins")
	}
	editor := m.parsed
	if editor == nil {
		editor, err = document.NewEditor(m.Path, m.original)
		if err != nil {
			return err
		}
	}
	data, err := editPlugins(editor, refs)
	if err != nil {
		return err
	}
	if len(data) > MaxFileBytes {
		return errors.New("plugin config exceeds 4 MiB")
	}
	if err := m.CheckUnchanged(ctx); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.Path), 0o755); err != nil {
		return err
	}
	guard := m.Path + ".writing"
	if err := os.Mkdir(guard, 0o700); err != nil {
		return fmt.Errorf("plugin config busy (%s): %w", guard, err)
	}
	defer func() { err = errors.Join(err, os.Remove(guard)) }()
	if err := m.CheckUnchanged(ctx); err != nil {
		return err
	}
	directory, err := os.OpenRoot(guard)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, directory.Close()) }()
	temp, err := directory.OpenFile("content", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	defer func() {
		if e := os.Remove(temp.Name()); !errors.Is(e, os.ErrNotExist) {
			err = errors.Join(err, e)
		}
	}()
	if m.Exists {
		info, err := os.Stat(m.Path)
		if err != nil {
			return errors.Join(err, temp.Close())
		}
		if err := temp.Chmod(info.Mode().Perm()); err != nil {
			return errors.Join(err, temp.Close())
		}
	}
	if _, err := temp.Write(data); err != nil {
		return errors.Join(err, temp.Close())
	}
	if err := temp.Sync(); err != nil {
		return errors.Join(err, temp.Close())
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := m.CheckUnchanged(ctx); err != nil {
		return err
	}
	if err := os.Rename(temp.Name(), m.Path); err != nil {
		return err
	}
	m.original, m.parsed = data, nil
	m.snapshots[m.Path] = data
	m.References, m.Declared, m.Exists = slices.Clone(refs), true, true
	return nil
}

func (m *File) MergedDocument() *document.Node { return m.merged }

// ValidateLocalSources checks the selected file and all local bases, including cached ones.
func (m *File) ValidateLocalSources(check func(string) error) error {
	for path := range m.snapshots {
		if !configsource.IsRemoteAddress(path) {
			if err := check(path); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *File) SourceContents() map[string][]byte {
	sources := make(map[string][]byte, len(m.snapshots))
	for path, content := range m.snapshots {
		sources[path] = bytes.Clone(content)
	}
	return sources
}

// SetContent selects the content that Save edits. Source-change checks still
// use the captured files.
func (m *File) SetContent(content []byte) { m.original, m.parsed = bytes.Clone(content), nil }
