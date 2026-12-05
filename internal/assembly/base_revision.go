package assembly

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/base/files"
	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/configuration/configreport"
	"actionlint.kjanat.dev/v2/internal/input/configuration/configsource"
	"actionlint.kjanat.dev/v2/internal/integrations/gitcommand"
	"actionlint.kjanat.dev/v2/internal/plugins/pluginselection"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/introducedfindings"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

type BaseRevision struct {
	WorkTreeTopLevelDirectory string
	Commit                    string
}

func ResolveBaseRevision(ctx context.Context, workingDir, revision string) (BaseRevision, error) {
	root, err := gitcommand.WorkTreeTopLevelDirectory(ctx, workingDir)
	if err != nil {
		return BaseRevision{}, err
	}
	commit, err := gitcommand.ResolveRevisionToCommit(ctx, root, revision)
	if err != nil {
		return BaseRevision{}, err
	}
	return BaseRevision{WorkTreeTopLevelDirectory: root, Commit: commit}, nil
}

func RemoveFindingsPresentAtBaseRevision(ctx context.Context, base BaseRevision, options checking.Options, selection pluginselection.PluginSelection, result *report.Analysis) (removed int, err error) {
	root := base.WorkTreeTopLevelDirectory
	currentPathByBasePath, err := gitcommand.ReadCurrentPathsOfFilesRenamedSinceCommit(ctx, root, base.Commit)
	if err != nil {
		return 0, err
	}
	basePathByCurrentPath := make(map[string]string, len(currentPathByBasePath))
	for basePath, currentPath := range currentPathByBasePath {
		basePathByCurrentPath[currentPath] = basePath
	}
	temporary, err := os.MkdirTemp("", "actionlint-base-revision-")
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(temporary)) }()
	baseRoot, err := filepath.EvalSymlinks(temporary)
	if err != nil {
		return 0, err
	}
	if err := gitcommand.CheckOutCommitIntoSeparateRepository(ctx, root, base.Commit, baseRoot); err != nil {
		return 0, err
	}
	if err := replaceRepositoryConfigurationWithCurrent(ctx, root, baseRoot, result.Configurations); err != nil {
		return 0, err
	}
	var basePaths []string
	for _, linted := range result.LintedFiles {
		relative, inside := repositoryRelativePath(root, linted.Path)
		if !inside {
			continue
		}
		if basePath, renamed := basePathByCurrentPath[relative]; renamed {
			relative = basePath
		}
		path := filepath.Join(baseRoot, filepath.FromSlash(relative))
		if _, err := os.Stat(path); err == nil {
			basePaths = append(basePaths, path)
		}
	}
	if len(basePaths) == 0 {
		return 0, nil
	}
	baseWorkingDir := baseRoot
	if relative, inside := repositoryRelativePath(root, options.WorkingDir); inside {
		baseWorkingDir = filepath.Join(baseRoot, filepath.FromSlash(relative))
	}
	baseOptions := options
	baseOptions.WorkingDir = baseWorkingDir
	baseOptions.ConfigFile = configurationPathFromWorkingDirectory(options.WorkingDir, options.ConfigFile)
	baseOptions.EnforcePolicies = slices.Clone(options.EnforcePolicies)
	for i, policy := range baseOptions.EnforcePolicies {
		baseOptions.EnforcePolicies[i] = checking.EnforcedPolicyPathFromWorkingDirectory(options.WorkingDir, policy)
	}
	baseOptions.LogWriter = io.Discard
	baseOptions.Verbose, baseOptions.Debug, baseOptions.LogSelection = false, false, false
	baseResult, err := CheckProjects(ctx, baseOptions, checkrequest.Request{Kind: checkrequest.Files, Paths: basePaths}, selection)
	if err != nil {
		return 0, err
	}
	result.Diagnostics, removed = introducedfindings.RemoveFindingsPresentAtBase(
		result.Diagnostics, findingLocations(ctx, repositoryFindingPath(options.WorkingDir, root, nil)),
		baseResult.Diagnostics, findingLocations(ctx, repositoryFindingPath(baseWorkingDir, baseRoot, currentPathByBasePath)),
	)
	return removed, nil
}

func findingLocations(ctx context.Context, findingPath func(string) string) func(results.PublishedDiagnostic) introducedfindings.FindingLocation {
	reader := files.New(ctx, nil, nil)
	enclosingNodes := map[sourcetext.Reference]string{}
	return func(finding results.PublishedDiagnostic) introducedfindings.FindingLocation {
		enclosingNode := ""
		if finding.Reference != nil {
			reference := sourcetext.Reference{Document: finding.Reference.Document, Address: finding.Reference.Address}
			cached, known := enclosingNodes[reference]
			if !known {
				document, _ := reader.ReadFile(filepath.FromSlash(reference.Document))
				cached = introducedfindings.EnclosingNodeOfFinding(finding, document)
				enclosingNodes[reference] = cached
			}
			enclosingNode = cached
		}
		return introducedfindings.LocationOfFinding(finding, findingPath(finding.Path), enclosingNode)
	}
}

func replaceRepositoryConfigurationWithCurrent(ctx context.Context, currentRoot, baseRoot string, configurations []configreport.Report) error {
	reader := files.New(ctx, nil, nil)
	copyCurrentFile := func(relative string) error {
		target := filepath.Join(baseRoot, filepath.FromSlash(relative))
		if err := os.Remove(target); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		content, err := reader.ReadFile(filepath.Join(currentRoot, filepath.FromSlash(relative)))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		return os.WriteFile(target, content, 0o600)
	}
	for _, name := range configuration.RepositoryConfigNames {
		if err := copyCurrentFile(".github/" + name); err != nil {
			return err
		}
	}
	for _, report := range configurations {
		for source := range report.FileDigests {
			if relative, inside := repositoryRelativePath(currentRoot, source); inside {
				if err := copyCurrentFile(relative); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func repositoryFindingPath(workingDir, root string, currentPathByRepositoryPath map[string]string) func(string) string {
	return func(path string) string {
		absolute := path
		if !filepath.IsAbs(absolute) {
			absolute = filepath.Join(workingDir, path)
		}
		relative, inside := repositoryRelativePath(root, absolute)
		if !inside {
			return path
		}
		if currentPath, renamed := currentPathByRepositoryPath[relative]; renamed {
			return currentPath
		}
		return relative
	}
}

func repositoryRelativePath(root, path string) (string, bool) {
	candidates := []string{path}
	if directory, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		candidates = append(candidates, filepath.Join(directory, filepath.Base(path)))
	}
	for _, candidate := range candidates {
		relative, err := filepath.Rel(root, candidate)
		if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return filepath.ToSlash(relative), true
		}
	}
	return "", false
}

func configurationPathFromWorkingDirectory(workingDir, path string) string {
	if path == "" || filepath.IsAbs(path) || configsource.IsRemoteAddress(path) {
		return path
	}
	return filepath.Join(workingDir, path)
}
