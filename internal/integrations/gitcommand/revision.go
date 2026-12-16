package gitcommand

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

var (
	ErrDirectoryOutsideWorkTree   = errors.New("directory is outside a Git work tree")
	ErrRevisionDoesNotNameACommit = errors.New("revision does not name a commit")
)

func WorkTreeTopLevelDirectory(ctx context.Context, directory string) (string, error) {
	git, err := executable()
	if err != nil {
		return "", err
	}
	output, err := Query(ctx, git, directory, nil, "rev-parse", "--show-toplevel")
	if _, ok := errors.AsType[*exec.ExitError](err); ok {
		return "", fmt.Errorf("%s: %w", directory, ErrDirectoryOutsideWorkTree)
	}
	if err != nil {
		return "", fmt.Errorf("find Git work tree: %w", err)
	}
	return singleOutputPath(output.Stdout, "work tree")
}

func ResolveRevisionToCommit(ctx context.Context, root, revision string) (string, error) {
	if revision == "" || strings.HasPrefix(revision, "-") {
		return "", fmt.Errorf("%q: %w", revision, ErrRevisionDoesNotNameACommit)
	}
	git, err := executable()
	if err != nil {
		return "", err
	}
	output, err := Query(ctx, git, root, nil, "rev-parse", "--verify", "--quiet", revision+"^{commit}")
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 {
		return "", fmt.Errorf("%q: %w", revision, ErrRevisionDoesNotNameACommit)
	}
	if err != nil {
		return "", fmt.Errorf("resolve Git revision %q: %w", revision, err)
	}
	return strings.TrimSpace(string(output.Stdout)), nil
}

func CheckOutCommitIntoSeparateRepository(ctx context.Context, root, commit, destination string) error {
	git, err := executable()
	if err != nil {
		return err
	}
	format, err := Query(ctx, git, root, nil, "rev-parse", "--show-object-format")
	if err != nil {
		return fmt.Errorf("read Git object format: %w", err)
	}
	objects, err := Query(ctx, git, root, nil, "rev-parse", "--git-path", "objects")
	if err != nil {
		return fmt.Errorf("locate Git objects: %w", err)
	}
	objectDirectory, err := singleOutputPath(objects.Stdout, "object directory")
	if err != nil {
		return err
	}
	if !filepath.IsAbs(objectDirectory) {
		objectDirectory = filepath.Join(root, objectDirectory)
	}
	if err := fetchPromisedFilesOfCommit(ctx, git, root, commit); err != nil {
		return err
	}
	if _, err := Query(ctx, git, destination, nil, "init", "--quiet", "--template=", "--object-format="+strings.TrimSpace(string(format.Stdout))); err != nil {
		return fmt.Errorf("create Git repository for %s: %w", commit, err)
	}
	information := filepath.Join(destination, ".git", "objects", "info")
	if err := os.MkdirAll(information, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(information, "alternates"), []byte(filepath.ToSlash(objectDirectory)+"\n"), 0o600); err != nil {
		return err
	}
	var lineEndingSettings []string
	for _, key := range []string{"core.autocrlf", "core.eol"} {
		value, err := Query(ctx, git, root, nil, "config", "--get", key)
		if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 {
			continue
		}
		if err != nil {
			return fmt.Errorf("read Git %s: %w", key, err)
		}
		lineEndingSettings = append(lineEndingSettings, "-c", key+"="+strings.TrimSpace(string(value.Stdout)))
	}
	checkout := Command(ctx, git, destination, append(lineEndingSettings, "read-tree", "--reset", "-u", commit)...)
	// Git LFS has no remote to fetch from in this repository and writes pointer files with this variable.
	checkout.Env = append(checkout.Env, "GIT_LFS_SKIP_SMUDGE=1")
	var stderr bytes.Buffer
	checkout.Stderr = &stderr
	if err := checkout.Run(); err != nil {
		return fmt.Errorf("check out %s: %w: %s", commit, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func fetchPromisedFilesOfCommit(ctx context.Context, git, root, commit string) error {
	listing, err := Query(ctx, git, root, nil, "ls-tree", "-r", "-z", "--format=%(objecttype) %(objectname)", commit)
	if err != nil {
		return fmt.Errorf("list files of %s: %w", commit, err)
	}
	var blobs strings.Builder
	for entry := range strings.SplitSeq(string(listing.Stdout), "\x00") {
		if objectName, isBlob := strings.CutPrefix(entry, "blob "); isBlob {
			blobs.WriteString(objectName)
			blobs.WriteByte('\n')
		}
	}
	// A partial clone fetches each object that cat-file looks up and the promisor remote holds.
	lookup := Command(ctx, git, root, "cat-file", "--batch-check")
	lookup.Stdin = strings.NewReader(blobs.String())
	var stderr bytes.Buffer
	lookup.Stderr = &stderr
	if err := lookup.Run(); err != nil {
		return fmt.Errorf("fetch files of %s: %w: %s", commit, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func ReadCurrentPathsOfFilesRenamedSinceCommit(ctx context.Context, root, commit string) (map[string]string, error) {
	git, err := executable()
	if err != nil {
		return nil, err
	}
	output, err := Query(ctx, git, root, nil, "diff", "--name-status", "-z", "--find-renames", "--no-ext-diff",
		"--no-textconv", "--no-color", "--ignore-submodules=all", commit, "--")
	if err != nil {
		return nil, fmt.Errorf("read Git renames since %s: %w", commit, err)
	}
	return ParseRenamedPaths(string(output.Stdout))
}

func ParseRenamedPaths(output string) (map[string]string, error) {
	currentPathByCommitPath := map[string]string{}
	records := strings.Split(output, "\x00")
	for i := 0; i < len(records); {
		status := records[i]
		if status == "" && i == len(records)-1 {
			break
		}
		paths := 1
		if status != "" && (status[0] == 'R' || status[0] == 'C') {
			paths = 2
		}
		if status == "" || i+paths >= len(records)-1 || slices.Contains(records[i+1:i+1+paths], "") {
			return nil, fmt.Errorf("unexpected Git diff entry %q", output)
		}
		if status[0] == 'R' {
			currentPathByCommitPath[records[i+1]] = records[i+2]
		}
		i += 1 + paths
	}
	return currentPathByCommitPath, nil
}

func singleOutputPath(output []byte, name string) (string, error) {
	path := strings.TrimSuffix(strings.TrimSuffix(string(output), "\n"), "\r")
	if path == "" || strings.ContainsAny(path, "\x00\r\n") {
		return "", fmt.Errorf("unexpected Git %s %q", name, output)
	}
	return filepath.FromSlash(path), nil
}
