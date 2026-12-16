package checking

import (
	"path/filepath"

	"actionlint.kjanat.dev/v2/internal/input/workspace"
)

func absPath(path string) string {
	if p, err := filepath.Abs(path); err == nil {
		return p
	}
	return path
}

func projectRoot(p *workspace.Project) string {
	if p == nil {
		return ""
	}
	return p.RootDir()
}

// dependencyRoot resolves local references without asserting a repository identity.
func dependencyRoot(project *workspace.Project, fallbackRoot, absoluteInputPath string) string {
	if root := projectRoot(project); root != "" {
		return root
	}
	if fallbackRoot != "" {
		return fallbackRoot
	}
	return directoryAboveTheWorkflowsDirectory(absoluteInputPath)
}

// GitHub loads a workflow file from the directory .github/workflows at the root of a repository.
func directoryAboveTheWorkflowsDirectory(absoluteWorkflowPath string) string {
	workflowsDirectory := filepath.Dir(absoluteWorkflowPath)
	githubDirectory := filepath.Dir(workflowsDirectory)
	if filepath.Base(workflowsDirectory) != "workflows" || filepath.Base(githubDirectory) != ".github" {
		return ""
	}
	return filepath.Dir(githubDirectory)
}
