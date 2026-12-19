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
	Repository   string
	LogicalRoot  string
	Target       string
	info, parent fs.FileInfo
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
	parent, err := filesystem.Lstat(filepath.Dir(target))
	if err != nil || !parent.IsDir() {
		return LinkedWorkflow{}, err
	}
	return LinkedWorkflow{Repository: repository, Target: target, info: info, parent: parent}, nil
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
	if err := link.validate(link.Target, info); err != nil {
		return nil, err
	}
	return io.ReadAll(file)
}

// ReadWith keeps the logical key used by editor buffers. Check the binding
// on both sides of the callback, which may fall back to a disk read.
func (link LinkedWorkflow) ReadWith(path string, read func(string) ([]byte, error)) ([]byte, error) {
	check := func() error {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		return link.validate(path, info)
	}
	if err := check(); err != nil {
		return nil, err
	}
	content, err := read(path)
	if err != nil {
		return nil, err
	}
	if err := check(); err != nil {
		return nil, err
	}
	return content, nil
}

func (link LinkedWorkflow) validate(path string, info fs.FileInfo) error {
	current, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	parent, err := os.Lstat(filepath.Dir(current))
	if err != nil {
		return err
	}
	owner := RepositoryRoot(filepath.Dir(current))
	if current != link.Target || (owner != "" && owner != link.Repository) || !os.SameFile(parent, link.parent) || !os.SameFile(info, link.info) {
		return fmt.Errorf("workflow changed since discovery: %s", path)
	}
	return nil
}

// VerifyDestination binds both the containing directory and its entry to
// discovery. Checking a pathname again cannot verify a retained handle.
func (link LinkedWorkflow) VerifyDestination(dir *os.Root) error {
	parent, err := dir.Stat(".")
	if err != nil {
		return err
	}
	info, err := dir.Lstat(filepath.Base(link.Target))
	if err != nil {
		return err
	}
	if !os.SameFile(parent, link.parent) || !os.SameFile(info, link.info) {
		return fmt.Errorf("workflow destination changed since discovery: %s", link.Target)
	}
	return nil
}

// Git lists the .github link itself, never the workflows below it. Walk only
// the real workflows directory and keep the checkout spelling for diagnostics.
func linkedWorkflows(ctx context.Context, root, physical string, reader *files.Reader, options Discovery) ([]string, error) {
	filesystem := reader.Filesystem()
	if repositoryRoot(physical, filesystem) != physical {
		return nil, nil
	}
	// Establish ownership before probing children of a foreign directory.
	github, err := filesystem.EvalSymlinks(filepath.Join(physical, ".github"))
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if other := repositoryRoot(github, filesystem); other != "" && other != physical {
		return nil, nil
	}
	target := filepath.Join(github, "workflows")
	info, err := filesystem.Lstat(target)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) && !within(physical, github) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, nil
	}
	if other := repositoryRoot(target, filesystem); other != "" && other != physical {
		return nil, nil
	}
	return walkDocuments(ctx, filepath.Join(root, ".github", "workflows"), target, reader, options, physical)
}
