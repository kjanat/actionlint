package workflow_test

import (
	"os"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
)

func TestRelativeProjectKeepsInMemoryWorkflowMetadata(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	project, err := workspace.NewProject(checking.ConfigurationRules(), ".")
	if err != nil {
		t.Fatal(err)
	}
	content := []byte(`on: workflow_call
jobs:
  recurse:
    uses: ./.github/workflows/memory.yml
`)
	for _, cwd := range []string{".", root} {
		result, err := checking.Analyze(t.Context(), checking.Options{WorkingDir: cwd, ReadFile: func(path string) ([]byte, error) {
			t.Errorf("in-memory workflow metadata was read from disk: %s", path)
			return nil, os.ErrNotExist
		}}, []workspace.InputFile{{Path: ".github/workflows/memory.yml", Content: content, Project: project}})
		if err != nil || len(result.Diagnostics) != 1 || result.Diagnostics[0].Rule != "workflow-call" || !strings.Contains(result.Diagnostics[0].Message, "is in a loop of workflow calls") {
			t.Fatalf("in-memory metadata lost for working directory %q: %+v, %v", cwd, result, err)
		}
	}
	if project.RootDir() != "." {
		t.Fatalf("analysis changed project.RootDir to %q", project.RootDir())
	}
}
