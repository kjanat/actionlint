package actionmeta

import (
	"maps"
	"slices"
	"strings"
)

type FileAvailability uint8

const (
	FileUnknown FileAvailability = iota
	FilePresent
	FileMissing
	FileMissingMatchedByGitIgnoreRules
)

// ReferencedFiles treats an absent entry as unknown.
type ReferencedFiles struct{ availability map[string]FileAvailability }

func NewReferencedFiles(availability map[string]FileAvailability) ReferencedFiles {
	return ReferencedFiles{availability: maps.Clone(availability)}
}

func (f ReferencedFiles) Lookup(path string) FileAvailability { return f.availability[path] }

// FileReferences excludes container entrypoints, which refer to files inside an image.
func (r Runs) FileReferences() []string {
	var files []string
	using := strings.ToLower(r.Using)
	if strings.HasPrefix(using, "node") {
		files = append(files, r.Main, r.Pre, r.Post)
	}
	if using == "docker" && ImageIsDockerfile(r.Image) {
		files = append(files, r.Image)
	}
	return slices.DeleteFunc(files, func(file string) bool { return file == "" })
}

// ImageIsDockerfile classifies a runs.image value as the runner does in DockerUtil.IsDockerfile.
// The runner pulls every other value from a registry.
func ImageIsDockerfile(image string) bool {
	lower := strings.ToLower(image)
	if strings.HasPrefix(lower, "docker://") {
		return false
	}
	name := lower[strings.LastIndexByte(lower, '/')+1:]
	return strings.HasPrefix(name, "dockerfile.") || strings.HasSuffix(name, "dockerfile")
}
