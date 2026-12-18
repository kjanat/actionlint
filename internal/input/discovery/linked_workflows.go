package discovery

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"actionlint.kjanat.dev/v2/internal/base/files"
)

// LinkedWorkflow binds a logical workflow name to the file and checkout
// seen during discovery. A shared file can belong to no checkout.
type LinkedWorkflow struct {
	Repository string
	Target     string
	info       fs.FileInfo
}

func linkedWorkflow(filesystem files.Filesystem, repository, path string) (LinkedWorkflow, error) {
	target, err := filesystem.EvalSymlinks(path)
	if err != nil {
		return LinkedWorkflow{}, err
	}
	if other := repositoryRoot(filepath.Dir(target), filesystem); other != "" && other != repository {
		return LinkedWorkflow{}, nil
	}
	info, err := filesystem.Lstat(target)
	if err != nil || !info.Mode().IsRegular() {
		return LinkedWorkflow{}, err
	}
	return LinkedWorkflow{Repository: repository, Target: target, info: info}, nil
}

// Read checks the opened file before reading bytes. Never reopen the logical
// .github path, which may have been redirected since selection.
func (link LinkedWorkflow) Read(ctx context.Context) ([]byte, error) {
	file, err := files.OpenRegular(ctx, link.Target)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	current, err := filepath.EvalSymlinks(link.Target)
	if err != nil {
		return nil, err
	}
	owner := RepositoryRoot(filepath.Dir(current))
	if current != link.Target || (owner != "" && owner != link.Repository) || !os.SameFile(info, link.info) {
		return nil, fmt.Errorf("workflow changed since discovery: %s", link.Target)
	}
	return io.ReadAll(file)
}

// Git lists the .github link itself, never the workflows below it. Walk only
// the real workflows directory and keep the checkout spelling for diagnostics.
func linkedWorkflows(ctx context.Context, root, physical string, reader *files.Reader, options Discovery) ([]string, error) {
	filesystem := reader.Filesystem()
	if repositoryRoot(physical, filesystem) != physical {
		return nil, nil
	}
	workflows := filepath.Join(root, ".github", "workflows")
	info, err := filesystem.Lstat(workflows)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, nil
	}
	target, err := filesystem.EvalSymlinks(workflows)
	if err != nil {
		return nil, err
	}
	if other := repositoryRoot(target, filesystem); other != "" && other != physical {
		return nil, nil
	}
	return walkDocuments(ctx, workflows, target, reader, options, physical)
}
