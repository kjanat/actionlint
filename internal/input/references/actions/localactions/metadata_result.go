package localactions

import (
	"errors"

	"actionlint.kjanat.dev/v2/internal/base/capture"
	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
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
	status    MetadataStatus
	metadata  *actionmeta.Metadata
	cause     error
	cacheSpec string
	document  SourceDocument
}

func (r MetadataResult) Status() MetadataStatus         { return r.status }
func (r MetadataResult) Metadata() *actionmeta.Metadata { return r.metadata }
func (r MetadataResult) Err() error                     { return r.cause }

func DockerfileOnlyMetadata() MetadataResult { return MetadataResult{status: MetadataDockerfileOnly} }

func UnfetchedMetadata() MetadataResult { return MetadataResult{status: MetadataNotFetched} }

func MetadataReadFailure(err error) MetadataResult {
	return MetadataResult{status: MetadataReadFailed, cause: err}
}

func CapturedRepositoryManifest(captured capture.CapturedDocument, parsed parsing.Document) MetadataResult {
	if !captured.Valid() {
		return UnfetchedMetadata()
	}
	address := captured.Revision().Document()
	result := MetadataResult{
		status: MetadataResolved, metadata: parsed.Metadata, cause: parsed.ParseError,
		document: SourceDocument{path: address, address: address, captured: captured, parsed: parsed.Parsed},
	}
	if !parsed.CanAnalyze() {
		result.status = MetadataParseFailed
	}
	return result
}

func InvalidRepositoryManifest(captured capture.CapturedDocument, parsed parsing.Document) MetadataResult {
	result := CapturedRepositoryManifest(captured, parsed)
	if result.status == MetadataResolved {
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
