package discovery

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"actionlint.kjanat.dev/v2/internal/base/files"
)

// PathsMatchedByGitIgnoreRules uses git check-ignore, which reports no tracked path.
func PathsMatchedByGitIgnoreRules(ctx context.Context, directory string, paths []string, reader *files.Reader, query GitQuery) (map[string]bool, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	physical, err := reader.Filesystem().EvalSymlinks(directory)
	if err != nil {
		return nil, err
	}
	if inside, err := insideGitWorkTree(ctx, physical, reader, query); err != nil || !inside {
		return nil, err
	}
	git, err := newGitRunner(ctx, physical, query)
	if err != nil {
		return nil, err
	}
	sources, err := git.readIgnoreRuleSources()
	if err != nil {
		return nil, err
	}
	consulted := sources.locations
	matched := make(map[string]bool)
	for _, path := range paths {
		absolute := filepath.Join(physical, filepath.FromSlash(path))
		fromTop, err := filepath.Rel(sources.top, absolute)
		if err != nil || !filepath.IsLocal(fromTop) {
			continue
		}
		consulted = append(consulted, gitignoreFilesAbove(absolute, sources.top)...)
		fromDirectory, err := filepath.Rel(physical, absolute)
		if err != nil {
			return nil, err
		}
		checked := filepath.ToSlash(fromDirectory)
		// git check-ignore matches a pattern such as dist/ against an absent directory only when the path ends in a slash.
		if strings.HasSuffix(path, "/") {
			checked += "/"
		}
		ignored, err := git.checkIgnore(checked)
		if err != nil {
			return nil, err
		}
		if ignored {
			matched[path] = true
		}
	}
	recordRegularFiles(reader, consulted)
	return matched, nil
}

// git check-ignore exits 0 for an ignored path and 1 for a path that no rule ignores.
func (git gitRunner) checkIgnore(path string) (bool, error) {
	output, err := git.query(git.ctx, git.root, "check-ignore", "-q", "--", path)
	if ctxErr := git.ctx.Err(); ctxErr != nil {
		return false, ctxErr
	}
	message := strings.TrimSpace(string(output.Stderr))
	var exit interface{ ExitCode() int }
	switch {
	case err == nil:
		return true, nil
	case message == "" && errors.As(err, &exit) && exit.ExitCode() == 1:
		return false, nil
	default:
		return false, fmt.Errorf("git check-ignore %q: %w: %s", path, err, message)
	}
}
