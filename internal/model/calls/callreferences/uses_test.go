package callreferences

import (
	"testing"
)

func TestWorkflowFileInWorkflowsDirectory(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		uses string
		want bool
	}{
		{"./.github/workflows/x.yml", true},
		{"$/.github/workflows/x.yaml", true},
		{"owner/repo/.github/workflows/x.yml@v1", true},
		{"$//.github/workflows/x.yaml", true},
		{"$///workflows/x.yaml", false},
		{"./workflows/x.yaml", false},
		{"$/workflows/x.yaml", false},
		{"./.github/workflows/sub/x.yml", false},
		{"$/.github/workflows/sub/x.yml", false},
		{"./.github/workflows/", false},
		{"./x.yml", false},
		{"owner/repo/workflow.yml@v1", false},
		{"owner/repo/dir/x.yml@v1", false},
		{"owner/repo/.github/workflows/sub/x.yml@v1", false},
		{"owner/repo@v1", false},
		{"docker://.github/workflows/x.yml", false},
		{"builtin:.github/workflows/x.yml", false},
	} {
		t.Run(tc.uses, func(t *testing.T) {
			t.Parallel()
			if got := WorkflowFileInWorkflowsDirectory(tc.uses); got != tc.want {
				t.Fatalf("WorkflowFileInWorkflowsDirectory(%q) = %v, want %v", tc.uses, got, tc.want)
			}
		})
	}
}
