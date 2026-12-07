package checking

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
	"actionlint.kjanat.dev/v2/internal/results/policy"
)

func configuredIgnoreFiles(ctx context.Context, sources []workspace.InputFile, input checkrequest.Request, noIgnore bool) map[string]policy.ConfiguredIgnoreInventory {
	projects := make(map[string][]workspace.InputFile)
	for _, source := range sources {
		root := projectRoot(source.Project)
		if root != "" {
			projects[root] = append(projects[root], source)
		}
	}
	inventories := make(map[string]policy.ConfiguredIgnoreInventory)
	for root, selected := range projects {
		cfg := selected[0].Config
		if cfg == nil || len(cfg.Ignores) == 0 {
			continue
		}
		found := input.Selection
		if input.Kind == checkrequest.Files {
			if found != nil && found.IncludesCompleteRepository(root) {
				paths := make([]string, 0, len(selected))
				for _, file := range selected {
					paths = append(paths, filepath.ToSlash(configuration.RepositoryRelativePath(file.InputPath, root)))
				}
				inventories[root] = policy.KnownConfiguredIgnoreFiles(paths)
				continue
			}
			if paths, ok := literalWorkflowPaths(cfg.Ignores); ok {
				inventories[root] = policy.KnownConfiguredIgnoreFiles(paths)
				continue
			}
			found = nil
		}
		if found == nil || len(found.Files) == 0 {
			discovered, err := workspace.FindRepositoryFiles(ctx, root, noIgnore)
			if err != nil {
				inventories[root] = policy.FailedConfiguredIgnoreInventory(err)
				continue
			}
			found = &discovered
		}
		paths := make([]string, 0, len(found.Files)+len(selected))
		for _, file := range found.Files {
			if cfg.IncludesSelectedFile(file.Path, root, noIgnore || file.Explicit) {
				paths = append(paths, filepath.ToSlash(configuration.RepositoryRelativePath(file.Path, root)))
			}
		}
		for _, file := range selected {
			paths = append(paths, filepath.ToSlash(configuration.RepositoryRelativePath(file.InputPath, root)))
		}
		slices.Sort(paths)
		inventories[root] = policy.KnownConfiguredIgnoreFiles(slices.Compact(paths))
	}
	return inventories
}

func literalWorkflowPaths(ignores configuration.IgnoreConfigs) ([]string, bool) {
	paths := make([]string, 0, len(ignores))
	for _, ignore := range ignores {
		path := ignore.File
		name, workflow := strings.CutPrefix(path, ".github/workflows/")
		if !workflow || strings.ContainsAny(name, "/*?[]{}!") ||
			(!strings.HasSuffix(name, ".yml") && !strings.HasSuffix(name, ".yaml")) {
			return nil, false
		}
		paths = append(paths, path)
	}
	slices.Sort(paths)
	return slices.Compact(paths), true
}
