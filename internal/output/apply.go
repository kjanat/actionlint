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

// ApplyEdits prepares all replacement files and verifies every revision before the
// first rename. Each rename is atomic for its own file. Renames across files share no transaction.
// The returned paths identify completed writes even when a later write fails.
func ApplyEdits(ctx context.Context, p edits.Plan, reader *files.Reader, resolve func(string) (string, error)) (written []string, err error) {
	p.Changes = slices.Clone(p.Changes)
	seen := map[string]bool{}
	for i := range p.Changes {
		path, err := resolve(p.Changes[i].Path)
		if err != nil {
			return nil, err
		}
		if seen[path] {
			return nil, fmt.Errorf("multiple fix plans target %s", path)
		}
		seen[path] = true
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
		info, err := os.Stat(c.Path)
		if err != nil {
			return nil, err
		}
		parent := filepath.Dir(c.Path)
		dir := dirs[parent]
		if dir == nil {
			dir, err = os.OpenRoot(parent)
			if err != nil {
				return nil, err
			}
			dirs[parent] = dir
		}
		opened, err := dir.Lstat(filepath.Base(c.Path))
		if err != nil {
			return nil, err
		}
		if !os.SameFile(info, opened) {
			return nil, fmt.Errorf("fix destination changed since preview: %s", c.Path)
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
		if err := dirs[filepath.Dir(c.Path)].Rename(temps[i], filepath.Base(c.Path)); err != nil {
			return written, err
		}
		temps[i] = ""
		written = append(written, c.Path)
	}
	return written, nil
}
