// Package results implements the Actions Results service for a local workflow.
package results

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"actionlint.kjanat.dev/v2/internal/base/files"
)

const (
	MaxBlob        = 128 << 20
	maxCacheHeader = 8192
)

type CacheEntry struct {
	Key     string
	Version string
	Created time.Time
}

func (e CacheEntry) ID() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(e.Key+"\x00"+e.Version)))
}

// Cache is scoped to one workspace and ref. Published entries are immutable.
type Cache interface {
	Entries(context.Context) ([]CacheEntry, error)
	Load(context.Context, CacheEntry) ([]byte, error)
	Save(context.Context, CacheEntry, []byte) (bool, error)
}

type DiskCache string

func (c DiskCache) Entries(ctx context.Context) ([]CacheEntry, error) {
	ds, err := files.New(ctx, nil, nil).ReadDir(string(c))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []CacheEntry
	for _, d := range ds {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(d.Name()) != 64 || !d.Type().IsRegular() {
			continue
		}
		f, err := files.New(ctx, nil, nil).Open(filepath.Join(string(c), d.Name()))
		if err != nil {
			return nil, err
		}
		line, err := bufio.NewReader(io.LimitReader(f, maxCacheHeader)).ReadBytes('\n')
		f.Close()
		var e CacheEntry
		if err != nil || json.Unmarshal(line, &e) != nil || e.ID() != d.Name() {
			return nil, errors.New("invalid local Actions cache entry")
		}
		out = append(out, e)
	}
	return out, nil
}

func (c DiskCache) Load(ctx context.Context, e CacheEntry) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := files.New(ctx, nil, nil).Open(filepath.Join(string(c), e.ID()))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, maxCacheHeader)
	if _, err = r.ReadSlice('\n'); err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(r, MaxBlob+1))
	if len(b) > MaxBlob {
		return nil, errors.New("oversized local cache entry")
	}
	return b, err
}

func (c DiskCache) Save(ctx context.Context, e CacheEntry, b []byte) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	header, err := json.Marshal(e)
	if err != nil {
		return false, err
	}
	if len(header)+1 > maxCacheHeader {
		return false, errors.New("oversized local cache metadata")
	}
	if err := os.MkdirAll(string(c), 0o700); err != nil {
		return false, err
	}
	f, err := os.CreateTemp(string(c), ".upload-")
	if err != nil {
		return false, err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(append(header, '\n'))
	if err == nil {
		_, err = f.Write(b)
	}
	closeErr := f.Close()
	if err != nil {
		return false, err
	}
	if closeErr != nil {
		return false, closeErr
	}
	err = os.Link(f.Name(), filepath.Join(string(c), e.ID()))
	if os.IsExist(err) {
		return false, nil
	}
	return err == nil, err
}

func match(entries []CacheEntry, key, version string, restore []string) (CacheEntry, bool) {
	for _, k := range append([]string{key}, restore...) {
		var best CacheEntry
		for _, e := range entries {
			if e.Version != version {
				continue
			}
			if e.Key == k {
				return e, true
			}
			if strings.HasPrefix(e.Key, k) && e.Created.After(best.Created) {
				best = e
			}
		}
		if best.Key != "" {
			return best, true
		}
	}
	return CacheEntry{}, false
}
