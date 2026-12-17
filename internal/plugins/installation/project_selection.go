package installation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/configuration/configsource"
	"actionlint.kjanat.dev/v2/internal/input/configuration/document"
	"actionlint.kjanat.dev/v2/internal/input/configuration/plugins"
	"actionlint.kjanat.dev/v2/internal/input/discovery"
	"actionlint.kjanat.dev/v2/internal/integrations/dependencycache"
	"actionlint.kjanat.dev/v2/internal/plugins/pluginregistry"
)

// OpenForSelection grants no permission to edit a symlinked configuration, and files may be nil.
func OpenForSelection(ctx context.Context, rules configuration.RuleSet, acquisition dependencycache.Acquisition, directory, configPath string, readMode plugins.ReadMode, files *document.Files) (*Project, error) {
	var repository string
	configPath, err := projectConfigPath(directory, configPath, func(dir string) error {
		repository = filepath.Dir(dir)
		return checkConfigLink(repository, dir)
	})
	if err != nil {
		return nil, err
	}
	manifest, err := plugins.Read(ctx, rules, configPath, func(ctx context.Context, path string) ([]byte, error) {
		if repository != "" && !configsource.IsRemoteAddress(path) {
			if err := checkConfigLink(repository, path); err != nil {
				return nil, err
			}
		}
		return plugins.ReadSource(ctx, path, acquisition.Connections)
	}, readMode, files)
	if err != nil {
		return nil, err
	}
	// Parsed bases in files bypass the reader, even if an explicit --config
	// loaded them outside this repository's discovery scope.
	if repository != "" && files != nil && manifest.Exists {
		if err := manifest.ValidateLocalSources(func(path string) error {
			return checkConfigLink(repository, path)
		}); err != nil {
			return nil, err
		}
	}
	return &Project{Manifest: manifest, StatusOptions: pluginregistry.StatusOptions{Acquisition: acquisition}}, nil
}

// A missing candidate is normal. A link that fails to resolve is an error.
func checkConfigLink(repository, path string) error {
	target, err := filepath.EvalSymlinks(path)
	if errors.Is(err, os.ErrNotExist) {
		if _, statErr := os.Lstat(path); errors.Is(statErr, os.ErrNotExist) {
			return nil
		}
	}
	if err != nil {
		return fmt.Errorf("resolve configuration link %q: %w", path, err)
	}
	if target != path {
		if other := discovery.RepositoryRoot(target); other != "" && other != repository {
			return fmt.Errorf("configuration symlink refused: %s points into another repository", path)
		}
	}
	return nil
}
