package output

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"actionlint.kjanat.dev/v2/internal/base/files"
	"actionlint.kjanat.dev/v2/internal/base/sha256hex"
	"actionlint.kjanat.dev/v2/internal/results/edits"
)

// Destination pairs a resolved path with any discovery checks that must
// run against the directory handle used for the atomic rename.
type Destination struct {
	Path   string
	Verify func(*os.Root) error
}

func (d Destination) check(dir *os.Root, expected os.FileInfo) error {
	info, err := dir.Lstat(filepath.Base(d.Path))
	if err != nil {
		return err
	}
	if !os.SameFile(info, expected) {
		return fmt.Errorf("fix destination changed since preview: %s", d.Path)
	}
	if d.Verify != nil {
		return d.Verify(dir)
	}
	return nil
}

// ApplyEdits prepares all replacement files and verifies every revision before the
// first rename. Each rename is atomic for its own file. Renames across files share no transaction.
// The returned paths identify completed writes even when a later write fails.
func ApplyEdits(ctx context.Context, p edits.Plan, reader *files.Reader, resolve func(string) (Destination, error)) (written []string, err error) {
	p.Changes = slices.Clone(p.Changes)
	seen := map[string]os.FileInfo{}
	destinations := make([]Destination, len(p.Changes))
	for i := range p.Changes {
		dest, err := resolve(p.Changes[i].Path)
		if err != nil {
			return nil, err
		}
		destinations[i] = dest
		path := dest.Path
		if seen[path] != nil {
			return nil, fmt.Errorf("multiple fix plans target %s", path)
		}
		info, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		seen[path] = info
		p.Changes[i].Path = path
	}
	// Keep the checked directory open through rename. A later change to an
	// intermediate directory link must not redirect a write or its cleanup.
	dirs := make(map[string]*os.Root)
	temps := make([]string, len(p.Changes))
	defer func() {
		for i, path := range temps {
			if path != "" {
				_ = dirs[filepath.Dir(p.Changes[i].Path)].Remove(path)
			}
		}
		for _, dir := range dirs {
			_ = dir.Close()
		}
	}()
	validate := func(c edits.Change) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		current, err := filepath.EvalSymlinks(c.Path)
		if err != nil {
			return err
		}
		if current != c.Path {
			return fmt.Errorf("fix destination changed since preview: %s", c.Path)
		}
		info, err := os.Lstat(c.Path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("fix destination %s is not a regular file", c.Path)
		}
		if !os.SameFile(info, seen[c.Path]) {
			return fmt.Errorf("fix destination changed since preview: %s", c.Path)
		}
		data, err := reader.ReadFile(c.Path)
		if err != nil {
			return err
		}
		if sha256hex.Digest(data) != c.Revision || string(data) != c.Before {
			return fmt.Errorf("source changed since fix preview: %s", c.Path)
		}
		return nil
	}
	for i, c := range p.Changes {
		if err := validate(c); err != nil {
			return nil, err
		}
		info := seen[c.Path]
		parent := filepath.Dir(c.Path)
		dir := dirs[parent]
		if dir == nil {
			dir, err = os.OpenRoot(parent)
			if err != nil {
				return nil, err
			}
			dirs[parent] = dir
		}
		if err := destinations[i].check(dir, info); err != nil {
			return nil, err
		}
		name := ".actionlint-fix-" + rand.Text()
		file, err := dir.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, err
		}
		temps[i] = name
		if err = file.Chmod(info.Mode().Perm()); err == nil {
			_, err = file.WriteString(c.After)
		}
		if err == nil {
			err = file.Sync()
		}
		closeErr := file.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
	}
	for _, c := range p.Changes {
		if err := validate(c); err != nil {
			return nil, err
		}
	}
	for i, c := range p.Changes {
		if err := validate(c); err != nil {
			return written, err
		}
		dir := dirs[filepath.Dir(c.Path)]
		name := filepath.Base(c.Path)
		if err := destinations[i].check(dir, seen[c.Path]); err != nil {
			return written, err
		}
		if err := dir.Rename(temps[i], name); err != nil {
			return written, err
		}
		temps[i] = ""
		written = append(written, c.Path)
	}
	return written, nil
}
