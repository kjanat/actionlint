package reusableworkflows

import (
	"errors"
	"path/filepath"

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
	// GitHub calls only a workflow file that lies directly in .github/workflows.
	if !local || !callreferences.WorkflowFileInWorkflowsDirectory(key) {
		return nil, nil
	}
	metadata, err, _ := r.cache.Lookup(key)
	if failure, ok := errors.AsType[metadataError](err); ok {
		return nil, failure.at(spec)
	}
	return metadata, err
}

// RejectionAtLoad returns the defect that makes GitHub reject the called workflow file at load.
func (r *ResolvedWorkflows) RejectionAtLoad(spec string) (LoadRejection, bool) {
	if r == nil || r.cache == nil {
		return LoadRejection{}, false
	}
	var result reusableWorkflowMetadataResult
	if IsRemoteReference(spec) {
		if r.cache.remote == nil {
			return LoadRejection{}, false
		}
		result, _ = r.cache.remote.store.Lookup(spec)
	} else {
		key, local := callreferences.LocalWorkflow(spec)
		if !local || !callreferences.WorkflowFileInWorkflowsDirectory(key) {
			return LoadRejection{}, false
		}
		r.cache.mu.RLock()
		result = r.cache.cache[key]
		r.cache.mu.RUnlock()
	}
	if result.rejection == nil {
		return LoadRejection{}, false
	}
	return *result.rejection, true
}

// SourceForCall returns the workflow file a local call names.
func (r *ResolvedWorkflows) SourceForCall(spec string) (calls.WorkflowSource, bool) {
	key, local := callreferences.LocalWorkflow(spec)
	if r == nil || r.cache == nil || !local || !callreferences.WorkflowFileInWorkflowsDirectory(key) {
		return calls.WorkflowSource{}, false
	}
	r.cache.mu.RLock()
	result, cached := r.cache.cache[key]
	r.cache.mu.RUnlock()
	if !cached || !result.captured.Valid() || r.cache.captures.VerifyHandle(result.captured) != nil {
		return calls.WorkflowSource{}, false
	}
	return calls.WorkflowSource{Path: filepath.Join(r.cache.sourceRoot, filepath.FromSlash(key)), Content: result.captured.Bytes(), Revision: result.captured.Revision()}, true
}
