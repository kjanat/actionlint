package localactions

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"actionlint.kjanat.dev/v2/internal/base/files"
	"actionlint.kjanat.dev/v2/internal/input/discovery"
	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
)

// InspectReferencedFiles records missing and present paths. Unrepresentable or otherwise
// unchecked paths are unknown. Cancellation and access denial stop acquisition.
func InspectReferencedFiles(ctx context.Context, meta *actionmeta.Metadata, reader *files.Reader) (actionmeta.ReferencedFiles, error) {
	if reader == nil {
		reader = files.New(ctx, nil, nil)
	}
	availability := make(map[string]actionmeta.FileAvailability)
	var missing []string
	for _, file := range meta.Runs.FileReferences() {
		if _, checked := availability[file]; checked {
			continue
		}
		availability[file] = actionmeta.FileUnknown
		if err := ctx.Err(); err != nil {
			return actionmeta.ReferencedFiles{}, err
		}
		path := filepath.Join(meta.Dir(), filepath.FromSlash(file))
		exists, err := reader.PathExists(path)
		switch {
		case err == nil && exists:
			availability[file] = actionmeta.FilePresent
		case err == nil:
			availability[file] = actionmeta.FileMissing
			missing = append(missing, file)
		case errors.Is(err, os.ErrPermission), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			return actionmeta.ReferencedFiles{}, fmt.Errorf("inspect action execution file %q: %w", path, err)
		}
	}
	ignored, err := discovery.PathsMatchedByGitIgnoreRules(ctx, meta.Dir(), missing, reader, nil)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return actionmeta.ReferencedFiles{}, ctxErr
	}
	if err == nil {
		for file := range ignored {
			availability[file] = actionmeta.FileMissingMatchedByGitIgnoreRules
		}
	}
	return actionmeta.NewReferencedFiles(availability), nil
}
