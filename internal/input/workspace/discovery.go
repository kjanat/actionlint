package workspace

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/base/files"
	"actionlint.kjanat.dev/v2/internal/input/discovery"
)

func PartitionFiles(found FileSelection) []FileSelection {
	var batches []FileSelection
	indices := make(map[string]int)
	for _, file := range found.Files {
		root := discovery.PhysicalRepositoryRoot(filepath.Dir(file.Path))
		index, exists := indices[root]
		if !exists {
			index = len(batches)
			indices[root] = index
			var batch FileSelection
			if found.IncludesCompleteRepository(root) {
				batch.CompleteRepositories = []string{fileIdentity(files.DiskFilesystem{}, root)}
			}
			batches = append(batches, batch)
		}
		batches[index].Files = append(batches[index].Files, file)
	}
	return batches
}

// DirectoryPaths applies each repository's own Git ignore rules.
func DirectoryPaths(ctx context.Context, dir string, reader *files.Reader) ([]string, error) {
	return discovery.Documents(ctx, dir, reader, discovery.Discovery{Repositories: true})
}

func RepositoryPaths(ctx context.Context, project *Project, reader *files.Reader) ([]string, error) {
	return discovery.Documents(ctx, project.RootDir(), reader, discovery.Discovery{})
}

// FindRepositoryFiles runs before plugins are loaded.
func FindRepositoryFiles(ctx context.Context, directory string, noIgnore bool) (FileSelection, error) {
	root := discovery.RepositoryRoot(directory)
	if root == "" {
		return FileSelection{}, nil
	}
	observed := &InputFiles{}
	linked := make(map[string]discovery.LinkedWorkflow)
	paths, err := discovery.Documents(ctx, root, files.New(ctx, nil, observed.Add), discovery.Discovery{NoIgnore: noIgnore, LinkedWorkflows: linked})
	if err != nil {
		return FileSelection{}, err
	}
	selected := FileSelection{Files: make([]File, 0, len(paths)), linkedWorkflows: linked}
	for _, path := range paths {
		selected.Files = append(selected.Files, File{Path: path})
		observed.Add(path)
	}
	selected.Inputs = observed.List()
	return selected, nil
}

func WorkflowPaths(reader *files.Reader, dir string) ([]string, error) {
	paths := []string{}
	if err := reader.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if strings.HasSuffix(path, ".yml") || strings.HasSuffix(path, ".yaml") {
			paths = append(paths, path)
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("could not read files in %q: %w", dir, err)
	}
	slices.Sort(paths)
	return paths, nil
}
