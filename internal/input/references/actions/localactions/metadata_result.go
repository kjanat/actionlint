package localactions

import (
	"errors"

	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/availability"
	"actionlint.kjanat.dev/v2/internal/model/parsing"
)

type MetadataStatus uint8

const (
	MetadataInvalid MetadataStatus = iota
	MetadataResolved
	MetadataDockerfileOnly
	MetadataLookupDisabled
	MetadataNonLocal
	MetadataNotFetched
	MetadataPlacementUncertain
	MetadataMissingManifest
	MetadataReadFailed
	MetadataParseFailed
	MetadataMappingFailed
)

type MetadataResult struct {
	status             MetadataStatus
	metadata           *actionmeta.Metadata
	cause              error
	detail             string
	cacheSpec          string
	document           SourceDocument
	repositorySnapshot parsing.SourceSnapshot
}

func (r MetadataResult) Status() MetadataStatus         { return r.status }
func (r MetadataResult) Metadata() *actionmeta.Metadata { return r.metadata }
func (r MetadataResult) Err() error                     { return r.cause }

func (r MetadataResult) Definition() actionmeta.Definition {
	if r.status == MetadataDockerfileOnly {
		return actionmeta.DockerfileOnlyDefinition()
	}
	return actionmeta.NewDefinition(r.metadata)
}

func DockerfileOnlyMetadata() MetadataResult { return MetadataResult{status: MetadataDockerfileOnly} }

func UnavailableRepositoryMetadata(reason availability.Reason) MetadataResult {
	status := MetadataNotFetched
	if reason == availability.LookupDisabledReason {
		status = MetadataLookupDisabled
	}
	return MetadataResult{status: status, detail: string(reason)}
}

func (r MetadataResult) Detail() string {
	if r.detail != "" || r.cause == nil {
		return r.detail
	}
	return r.cause.Error()
}

func MetadataReadFailure(err error) MetadataResult {
	return MetadataResult{status: MetadataReadFailed, cause: err}
}

func (r MetadataResult) RepositorySnapshot() parsing.SourceSnapshot { return r.repositorySnapshot }

func CapturedRepositoryManifest(snapshot parsing.SourceSnapshot, parsed parsing.Document) MetadataResult {
	captured := snapshot.Capture()
	if !captured.Valid() {
		return MetadataResult{status: MetadataNotFetched}
	}
	address := captured.Revision().Document()
	result := MetadataResult{
		status: MetadataResolved, metadata: parsed.Metadata, cause: parsed.ParseError,
		repositorySnapshot: snapshot, document: SourceDocument{path: address, address: address, captured: captured, parsed: parsed.Parsed},
	}
	if !parsed.CanAnalyze() {
		result.status = MetadataParseFailed
	}
	return result
}

func InvalidRepositoryManifest(snapshot parsing.SourceSnapshot, parsed parsing.Document) MetadataResult {
	result := CapturedRepositoryManifest(snapshot, parsed)
	if result.document.captured.Valid() {
		result.detail = "remote action manifest is invalid"
		result.status = MetadataParseFailed
	}
	return result
}

type metadataEntry struct {
	result   MetadataResult
	reported bool
}

func (c *ManifestCache) reportMetadataError(result MetadataResult) error {
	if result.cause == nil || result.cacheSpec == "" {
		return result.cause
	}
	if _, missing := errors.AsType[UnresolvedError](result.cause); missing {
		return result.cause
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.cache[result.cacheSpec]
	if entry.reported {
		return nil
	}
	entry.reported = true
	c.cache[result.cacheSpec] = entry
	return result.cause
}
