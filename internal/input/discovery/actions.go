package discovery

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/base/files"
	"actionlint.kjanat.dev/v2/internal/integrations/gitcommand"
	"golang.org/x/sys/execabs"
	"golang.org/x/text/unicode/norm"
)

type discoveryMode uint8

const (
	discoverActions discoveryMode = iota
	discoverYAML
	discoverWorkflows
)

// Actions discovers manifests without following symlinks or crossing repository
// boundaries. Directory names do not imply exclusions, except for Git metadata.
// Inside a Git repository, git decides which manifests and directories its
// ignore rules exclude, and tracked manifests in ignored directories stay discovered.
func Actions(ctx context.Context, root string, reader *files.Reader) ([]string, error) {
	return discoverFiles(ctx, root, reader, isManifest, discoverActions)
}

func YAML(ctx context.Context, root string, reader *files.Reader) ([]string, error) {
	return discoverFiles(ctx, root, reader, isYAML, discoverYAML)
}

// Workflows discovers YAML in a workflow directory, including symlinks to regular
// files. It applies Git ignore rules without following directory symlinks.
func Workflows(ctx context.Context, root string, reader *files.Reader) ([]string, error) {
	return discoverFiles(ctx, root, reader, isYAML, discoverWorkflows)
}

func isYAML(name string) bool {
	return strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, ".yaml")
}

func discoverFiles(ctx context.Context, root string, reader *files.Reader, selected func(string) bool, mode discoveryMode) ([]string, error) {
	physical, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, fmt.Errorf("could not resolve discovery root %q: %w", root, err)
	}
	var filter *gitFilter
	if RepositoryRoot(physical) != "" {
		if filter, err = newGitFilter(ctx, physical, reader); err != nil {
			return nil, fmt.Errorf("could not discover files in %q: %w", root, err)
		}
	}
	logical := reader.Mapped(func(path string) string {
		relative, err := filepath.Rel(physical, path)
		if err != nil {
			return path
		}
		return filepath.Join(root, relative)
	})
	relatives, err := walkFiles(ctx, physical, logical, filter, selected, mode)
	if err != nil {
		return nil, fmt.Errorf("could not discover files in %q: %w", root, err)
	}
	paths := make([]string, 0, len(relatives))
	for _, relative := range relatives {
		paths = append(paths, filepath.Join(root, relative))
	}
	return paths, nil
}

type gitFilter struct {
	manifests  map[string]bool
	ignored    map[string]bool
	ignoreCase bool
	precompose bool
}

func newGitFilter(ctx context.Context, root string, reader *files.Reader) (*gitFilter, error) {
	return gitFilterWithQuery(ctx, root, reader, nil)
}

// GitQuery returns fs.ErrNotExist for a work-tree lookup outside a repository.
type GitQuery func(context.Context, string, ...string) (gitcommand.Output, error)

func gitFilterWithQuery(ctx context.Context, root string, reader *files.Reader, query GitQuery) (*gitFilter, error) {
	git, err := newGitRunner(ctx, root, query)
	if err != nil {
		return nil, err
	}
	manifests, err := git.run(false, "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--", ":(glob)**/*.yml", ":(glob)**/*.yaml")
	if err != nil {
		return nil, err
	}
	ignored, err := git.run(false, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory")
	if err != nil {
		return nil, err
	}
	sources, err := git.readIgnoreRuleSources()
	if err != nil {
		return nil, err
	}
	recordRegularFiles(reader, slices.Concat(sources.locations, gitignoreFilesAbove(root, sources.top)))
	filter := &gitFilter{
		manifests: map[string]bool{}, ignored: map[string]bool{},
		ignoreCase: sources.settings.ignoreCase, precompose: sources.settings.precompose && reader.Filesystem().Platform() == "darwin",
	}
	for name := range bytes.SplitSeq(manifests, []byte{0}) {
		if len(name) > 0 {
			filter.manifests[filter.key(string(name))] = true
		}
	}
	for name := range bytes.SplitSeq(ignored, []byte{0}) {
		if directory, ok := bytes.CutSuffix(name, []byte{'/'}); ok || string(name) == ".github" {
			filter.ignored[filter.key(string(directory))] = true
		}
	}
	return filter, nil
}

type gitRunner struct {
	ctx   context.Context
	root  string
	query GitQuery
}

func newGitRunner(ctx context.Context, root string, query GitQuery) (gitRunner, error) {
	if query == nil {
		git, err := execabs.LookPath("git")
		if err != nil {
			return gitRunner{}, fmt.Errorf("git is required to apply ignore rules inside a repository: %w", err)
		}
		query = func(ctx context.Context, root string, args ...string) (gitcommand.Output, error) {
			return gitcommand.Query(ctx, git, root, gitEnvironment(), args...)
		}
	}
	return gitRunner{ctx: ctx, root: root, query: query}, nil
}

func (git gitRunner) run(optional bool, args ...string) ([]byte, error) {
	output, err := git.query(git.ctx, git.root, args...)
	if ctxErr := git.ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	message := strings.TrimSpace(string(output.Stderr))
	var exit interface{ ExitCode() int }
	// git config exits 1 without output when a key is unset.
	if optional && message == "" && errors.As(err, &exit) && exit.ExitCode() == 1 {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, message)
	}
	// Git skips an unreadable directory with a warning and exit status 0.
	if message != "" {
		return nil, fmt.Errorf("git %s: %s", args[0], message)
	}
	return output.Stdout, nil
}

func (git gitRunner) path(optional bool, args ...string) (string, error) {
	output, err := git.run(optional, args...)
	return strings.TrimSuffix(strings.TrimSuffix(string(output), "\n"), "\r"), err
}

type gitIgnoreRuleSources struct {
	top       string
	settings  gitSettings
	locations []string
}

func (git gitRunner) readIgnoreRuleSources() (gitIgnoreRuleSources, error) {
	config, err := git.run(false, "config", "--list", "--show-origin", "-z")
	if err != nil {
		return gitIgnoreRuleSources{}, err
	}
	includes, err := git.run(true, "config", "--show-origin", "--path", "-z", "--get-all", "include.path")
	if err != nil {
		return gitIgnoreRuleSources{}, err
	}
	top, err := git.path(false, "rev-parse", "--show-toplevel")
	if err != nil {
		return gitIgnoreRuleSources{}, err
	}
	if top == "" {
		return gitIgnoreRuleSources{}, fmt.Errorf("git rev-parse printed no work tree for %q", git.root)
	}
	top = filepath.Clean(top)
	read := []string{filepath.Join(top, ".git")}
	for _, args := range [][]string{{"--git-path", "info/exclude"}, {"--git-path", "index"}, {"--shared-index-path"}} {
		location, err := git.path(false, append([]string{"rev-parse"}, args...)...)
		if err != nil {
			return gitIgnoreRuleSources{}, err
		}
		if location != "" && !filepath.IsAbs(location) {
			location = filepath.Join(git.root, location)
		}
		read = append(read, location)
	}
	settings := parseGitConfig(config, top)
	read = append(read, settings.files...)
	read = append(read, includedConfigFiles(includes, top)...)
	excludes, err := git.path(true, "config", "--path", "--get", "core.excludesFile")
	if err != nil {
		return gitIgnoreRuleSources{}, err
	}
	if excludes == "" {
		excludes = defaultExcludesFile()
	} else if !filepath.IsAbs(excludes) {
		excludes = filepath.Join(top, excludes)
	}
	read = append(read, excludes)
	return gitIgnoreRuleSources{top: top, settings: settings, locations: read}, nil
}

func gitignoreFilesAbove(start, top string) []string {
	var locations []string
	for dir := start; dir != top; {
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
		locations = append(locations, filepath.Join(dir, ".gitignore"))
	}
	return locations
}

func recordRegularFiles(reader *files.Reader, locations []string) {
	for _, location := range locations {
		// Git for Windows prints configured paths with forward slashes.
		location = filepath.Clean(location)
		if info, err := reader.Filesystem().Stat(location); err == nil && info.Mode().IsRegular() {
			reader.Record(location)
		}
	}
}

func (f *gitFilter) key(path string) string {
	// git ls-files prints NFC names on macOS when core.precomposeUnicode is set.
	if f.precompose {
		path = norm.NFC.String(path)
	}
	if f.ignoreCase {
		return strings.ToLower(path)
	}
	return path
}

type gitSettings struct {
	files      []string
	ignoreCase bool
	precompose bool
}

// git config --list --show-origin -z prints origin NUL key [LF value] NUL per entry.
func parseGitConfig(output []byte, top string) gitSettings {
	var settings gitSettings
	fields := strings.Split(string(output), "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		if file, ok := strings.CutPrefix(fields[i], "file:"); ok {
			if !filepath.IsAbs(file) {
				file = filepath.Join(top, file)
			}
			if !slices.Contains(settings.files, file) {
				settings.files = append(settings.files, file)
			}
		}
		key, value, hasValue := strings.Cut(fields[i+1], "\n")
		switch strings.ToLower(key) {
		case "core.ignorecase":
			settings.ignoreCase = gitBool(value, hasValue)
		case "core.precomposeunicode":
			settings.precompose = gitBool(value, hasValue)
		}
	}
	return settings
}

// git config --show-origin --path -z --get-all prints origin NUL value NUL per entry.
// A relative include path is relative to the file that names it.
func includedConfigFiles(output []byte, top string) []string {
	var files []string
	fields := strings.Split(string(output), "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		origin, ok := strings.CutPrefix(fields[i], "file:")
		value := fields[i+1]
		if !ok || value == "" {
			continue
		}
		if !filepath.IsAbs(origin) {
			origin = filepath.Join(top, origin)
		}
		if !filepath.IsAbs(value) {
			value = filepath.Join(filepath.Dir(origin), value)
		}
		files = append(files, value)
	}
	return files
}

func gitBool(value string, hasValue bool) bool {
	switch strings.ToLower(value) {
	case "true", "yes", "on", "1":
		return true
	}
	return !hasValue
}

// gitignore(5) names this file when core.excludesFile is unset.
func defaultExcludesFile() string {
	if config := os.Getenv("XDG_CONFIG_HOME"); config != "" {
		return filepath.Join(config, "git", "ignore")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "git", "ignore")
}

func gitEnvironment() []string {
	var env []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		name = strings.ToUpper(name)
		switch {
		case name == "GIT_DIR", name == "GIT_WORK_TREE", name == "GIT_INDEX_FILE", name == "GIT_COMMON_DIR", name == "GIT_CEILING_DIRECTORIES", name == "GIT_DISCOVERY_ACROSS_FILESYSTEM":
		case name == "GIT_OBJECT_DIRECTORY", name == "GIT_ALTERNATE_OBJECT_DIRECTORIES":
		case name == "GIT_LITERAL_PATHSPECS", name == "GIT_GLOB_PATHSPECS", name == "GIT_NOGLOB_PATHSPECS", name == "GIT_ICASE_PATHSPECS":
		case strings.HasPrefix(name, "GIT_TRACE"):
		default:
			env = append(env, entry)
		}
	}
	// RepositoryRoot crosses filesystem boundaries, and git must find the same repository.
	return append(env, "GIT_DISCOVERY_ACROSS_FILESYSTEM=1")
}

func walkFiles(ctx context.Context, root string, reader *files.Reader, filter *gitFilter, selected func(string) bool, mode discoveryMode) ([]string, error) {
	var relatives []string
	err := reader.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if path == root {
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if mode == discoverActions && path == filepath.Join(root, ".github", "workflows") {
				return filepath.SkipDir
			}
			skip, err := skipDirectory(path)
			if err != nil {
				return err
			}
			if skip || filter != nil && filter.ignored[filter.key(filepath.ToSlash(relative))] {
				return filepath.SkipDir
			}
			return nil
		}
		included := selected(entry.Name()) && (filter == nil || filter.manifests[filter.key(filepath.ToSlash(relative))])
		if !entry.Type().IsRegular() {
			if mode != discoverWorkflows || entry.Type()&os.ModeSymlink == 0 || !included {
				return nil
			}
			target, err := os.Stat(path)
			if err != nil {
				return err
			}
			if !target.Mode().IsRegular() {
				return nil
			}
		}
		if filter != nil && entry.Name() == ".gitignore" {
			reader.Record(path)
		}
		if included {
			relatives = append(relatives, relative)
		}
		return nil
	})
	return relatives, err
}

func skipDirectory(path string) (bool, error) {
	if filepath.Base(path) == ".git" {
		return true, nil
	}
	if _, err := os.Stat(filepath.Join(path, ".git")); err == nil {
		return true, nil
	} else if !os.IsNotExist(err) {
		return false, err
	}
	return false, nil
}

func isManifest(name string) bool {
	return name == "action.yml" || name == "action.yaml"
}
