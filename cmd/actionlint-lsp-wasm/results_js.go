//go:build js && wasm

package main

import (
	"context"
	"encoding/json"
	"errors"
	"syscall/js"

	"actionlint.kjanat.dev/v2/internal/workflowrun/results"
)

type browserCache struct{ scope string }

func (c browserCache) Entries(ctx context.Context) ([]results.CacheEntry, error) {
	v, err := hostRequest(ctx, "actionlint/cacheEntries", map[string]string{"scope": c.scope})
	if err != nil {
		return nil, err
	}
	var entries []results.CacheEntry
	err = json.Unmarshal([]byte(v.String()), &entries)
	return entries, err
}

func (c browserCache) Load(ctx context.Context, e results.CacheEntry) ([]byte, error) {
	v, err := hostRequest(ctx, "actionlint/cacheLoad", map[string]string{"scope": c.scope, "id": e.ID()})
	if err != nil {
		return nil, err
	}
	if v.IsUndefined() || v.IsNull() {
		return nil, errors.New("cache entry disappeared")
	}
	n := v.Get("byteLength").Int()
	if n < 0 || n > results.MaxBlob {
		return nil, errors.New("oversized local cache entry")
	}
	b := make([]byte, n)
	js.CopyBytesToGo(b, v)
	return b, nil
}

func (c browserCache) Save(ctx context.Context, e results.CacheEntry, data []byte) (bool, error) {
	v, err := hostRequest(ctx, "actionlint/cacheSave", map[string]any{"scope": c.scope, "id": e.ID(), "entry": e}, data)
	if err != nil {
		return false, err
	}
	return v.Bool(), nil
}
