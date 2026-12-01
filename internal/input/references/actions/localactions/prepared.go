package localactions

import (
	"context"
	"errors"
	"fmt"
	"os"

	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
)

type preparedAction struct {
	spec            string
	result          MetadataResult
	document        SourceDocument
	cached          bool
	diagnosticError error
}

type PreparedActions struct{ resolver *Resolver }

func (c *Resolver) Prepared() *PreparedActions { return &PreparedActions{resolver: c} }

// PrepareMetadata runs after the caller applies the step's checkout state and
// before rule callbacks observe the step.
func (c *Resolver) PrepareMetadata(ctx context.Context, spec string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	result, cached := c.LookupMetadata(spec)
	if errors.Is(result.Err(), context.Canceled) || errors.Is(result.Err(), context.DeadlineExceeded) || errors.Is(result.Err(), os.ErrPermission) {
		return result.Err()
	}
	document, _ := c.SourceDocument(result)
	if err := ctx.Err(); err != nil {
		return err
	}
	if c != nil {
		c.mu.Lock()
		c.prepared = preparedAction{spec: spec, result: result, document: document, cached: cached, diagnosticError: c.base.reportMetadataError(result)}
		c.mu.Unlock()
	}
	return nil
}

// LookupMetadata performs no filesystem IO.
func (r *PreparedActions) LookupMetadata(spec string) (MetadataResult, bool) {
	prepared := r.lookup(spec)
	return prepared.result, prepared.cached
}

func (r *PreparedActions) lookup(spec string) preparedAction {
	if r == nil || r.resolver == nil {
		return preparedAction{result: MetadataResult{status: MetadataLookupDisabled}}
	}
	c := r.resolver
	c.mu.RLock()
	prepared := c.prepared
	c.mu.RUnlock()
	if prepared.spec != spec || spec == "" {
		err := fmt.Errorf("action %q was not prepared for this step", spec)
		return preparedAction{result: MetadataResult{status: MetadataReadFailed, cause: err}, diagnosticError: err}
	}
	if prepared.document.captured.Valid() {
		if err := c.base.captures.VerifyHandle(prepared.document.captured); err != nil {
			return preparedAction{result: MetadataResult{status: MetadataReadFailed, cause: err}, cached: true, diagnosticError: err}
		}
	}
	return prepared
}

func (r *PreparedActions) FindDefinition(spec string) (actionmeta.Definition, error) {
	result, _, _, err := r.FindMetadataDocument(spec)
	return result.Definition(), err
}

func (r *PreparedActions) FindMetadata(spec string) (*actionmeta.Metadata, bool, error) {
	result, cached, _, err := r.FindMetadataDocument(spec)
	return result.Metadata(), cached, err
}

func (r *PreparedActions) FindMetadataDocument(spec string) (MetadataResult, bool, SourceDocument, error) {
	prepared := r.lookup(spec)
	return prepared.result, prepared.cached, prepared.document, prepared.diagnosticError
}
