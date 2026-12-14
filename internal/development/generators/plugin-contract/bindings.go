package main

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func generateBindings(ctx context.Context) error {
	// Keep the output inside this module so witgen can read go.mod for gofumpt.
	root, err := filepath.Abs("../../../../internal/plugins/protocol/component")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	temporary, err := os.MkdirTemp(root, ".wit-bindings-")
	if err != nil {
		return err
	}
	defer func() {
		if err := os.RemoveAll(temporary); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}()
	for _, world := range []struct{ name, source string }{
		{"managed-plugin", "."},
		{"environment-managed-plugin", "."},
		{"reference-resolver-plugin", "."},
		// Preserve the host interface's canonical analyzer.wit source header.
		{"plugin", "analyzer.wit"},
	} {
		cmd := exec.CommandContext(ctx, "go", "-C", "../../../../plugins/protocol/wit", "tool", "wacogo-witgen", "generate", "--format", "gofumpt",
			"-w", "kjanat:actionlint/"+world.name, "-o", temporary,
			"-p", "actionlint.kjanat.dev/v2/internal/plugins/protocol/component", world.source)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			return err
		}
	}
	return filepath.WalkDir(temporary, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return fmt.Errorf("unexpected WIT binding output: %s", path)
		}
		relative, err := filepath.Rel(temporary, path)
		if err != nil {
			return err
		}
		output := filepath.Join(root, strings.TrimSuffix(relative, ".go")+".gen.go")
		if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
			return err
		}
		return os.Rename(path, output)
	})
}
