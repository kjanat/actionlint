package discovery

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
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
		decidingPattern, found, err := git.checkIgnore(checked)
		if err != nil {
			return nil, err
		}
		if found && decidingPattern.ignoresPath() && decidingPattern.comesFromGitignoreFileInWorkTree(sources.top) {
			matched[path] = true
		}
	}
	recordRegularFiles(reader, consulted)
	return matched, nil
}

type gitIgnorePattern struct {
	sourceFile string
	pattern    string
}

func (p gitIgnorePattern) ignoresPath() bool { return !strings.HasPrefix(p.pattern, "!") }

// Git prints the source of a .gitignore pattern relative to the top of the work tree.
func (p gitIgnorePattern) comesFromGitignoreFileInWorkTree(workTreeTop string) bool {
	location := filepath.FromSlash(p.sourceFile)
	if filepath.Base(location) != ".gitignore" {
		return false
	}
	if !filepath.IsAbs(location) {
		location = filepath.Join(workTreeTop, location)
	}
	fromTop, err := filepath.Rel(workTreeTop, location)
	return err == nil && filepath.IsLocal(fromTop)
}

// git check-ignore -v prints "<source>:<line>:<pattern><TAB><path>" for the pattern that decides a path.
var gitCheckIgnoreVerboseLine = regexp.MustCompile(`^(.*?):\d+:(.*)\t`)

// git check-ignore exits 0 when a pattern decides the path and 1 when no pattern matches it.
func (git gitRunner) checkIgnore(path string) (gitIgnorePattern, bool, error) {
	output, err := git.query(git.ctx, git.root, "check-ignore", "-v", "--", path)
	if ctxErr := git.ctx.Err(); ctxErr != nil {
		return gitIgnorePattern{}, false, ctxErr
	}
	message := strings.TrimSpace(string(output.Stderr))
	var exit interface{ ExitCode() int }
	switch {
	case err == nil:
		fields := gitCheckIgnoreVerboseLine.FindSubmatch(output.Stdout)
		if fields == nil {
			return gitIgnorePattern{}, false, fmt.Errorf("git check-ignore %q printed no pattern source: %q", path, output.Stdout)
		}
		return gitIgnorePattern{sourceFile: string(fields[1]), pattern: string(fields[2])}, true, nil
	case message == "" && errors.As(err, &exit) && exit.ExitCode() == 1:
		return gitIgnorePattern{}, false, nil
	default:
		return gitIgnorePattern{}, false, fmt.Errorf("git check-ignore %q: %w: %s", path, err, message)
	}
}
