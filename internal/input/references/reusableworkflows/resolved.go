package reusableworkflows

import (
	"errors"

	"actionlint.kjanat.dev/v2/internal/model/calls"
	"actionlint.kjanat.dev/v2/internal/model/calls/callreferences"
)

type ResolvedWorkflows struct{ cache *MetadataCache }

func (c *MetadataCache) Resolved() *ResolvedWorkflows { return &ResolvedWorkflows{cache: c} }

// RemoteRevision reports the acquired selection and whether parsing rejected its contract.
func (r *ResolvedWorkflows) RemoteRevision(spec string) (revision RemoteRevision, rejected bool) {
	if r == nil || r.cache == nil || r.cache.remote == nil {
		return RemoteRevision{}, false
	}
	result, _ := r.cache.remote.store.Lookup(spec)
	return result.revision, result.failure.failed()
}

// LookupForCall returns nil when no definition was acquired for this call.
func (r *ResolvedWorkflows) LookupForCall(spec string) (*calls.Metadata, error) {
	if r == nil || r.cache == nil {
		return nil, nil
	}
	if IsRemoteReference(spec) {
		return r.cache.remote.Lookup(spec)
	}
	key, local := callreferences.LocalWorkflow(spec)
	if !local {
		return nil, nil
	}
	metadata, err, _ := r.cache.Lookup(key)
	if failure, ok := errors.AsType[metadataError](err); ok {
		return nil, failure.at(spec)
	}
	return metadata, err
}
