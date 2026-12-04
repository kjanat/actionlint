package workspace

import (
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/files"
)

type windowsSelectionFilesystem struct{ files.DiskFilesystem }

func (windowsSelectionFilesystem) Platform() string { return "windows" }

func TestCompleteRepositorySelectionUsesWindowsIdentity(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "MixedCase")
	selection := FileSelection{CompleteRepositories: []string{strings.ToLower(root)}}
	if !selection.includesCompleteRepository(windowsSelectionFilesystem{}, root) {
		t.Fatalf("complete selection did not match repository %q", root)
	}
}
