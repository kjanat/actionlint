// Package assets acquires immutable guest inputs outside the workflow VM.
package assets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"actionlint.kjanat.dev/v2/internal/base/files"

	"golang.org/x/sync/singleflight"
)

// ActionCache persists verified public action archives and their last resolved refs.
type ActionCache interface {
	Load(context.Context, string) ([]byte, error)
	Save(context.Context, string, []byte) error
}
type Store struct {
	// GitBaseURL serves public GitHub repositories over Git smart HTTP.
	GitBaseURL  string
	ActionCache ActionCache
	LocalImage  func(context.Context, string) ([]byte, error)
	FixedURL    func(string) string
	Dir         string
	Offline     bool
	Client      *http.Client
	mu          sync.Mutex
	memory      map[string][]byte
	group       singleflight.Group
}

func (s *Store) cached(ctx context.Context, key string, updated bool, load func() (data []byte, err error)) ([]byte, error) {
	return s.cachedValidated(ctx, key, updated, nil, load)
}

func (s *Store) cachedValidated(ctx context.Context, key string, updated bool, verify func([]byte) error, load func() ([]byte, error)) ([]byte, error) {
	hash := sha256.Sum256([]byte(key))
	file := filepath.Join(s.Dir, "job-assets", hex.EncodeToString(hash[:]))
	r := s.group.DoChan(key, func() (any, error) {
		// A tag or branch resolves once per workflow invocation.
		if updated || s.Dir == "" {
			s.mu.Lock()
			data, ok := s.memory[key]
			s.mu.Unlock()
			if ok {
				return data, nil
			}
		}
		if !updated || s.Offline {
			if s.Dir != "" {
				data, err := files.New(ctx, nil, nil).ReadFile(file)
				if err == nil {
					if verify == nil {
						return data, nil
					}
					if err = verify(data); err == nil {
						return data, nil
					}
					if s.Offline {
						return nil, err
					}
				} else if !errors.Is(err, os.ErrNotExist) {
					return nil, err
				}
			}
		}
		if s.Offline {
			return nil, fmt.Errorf("offline guest asset missing: %s", key)
		}
		data, err := load()
		if err != nil {
			return nil, err
		}
		if verify != nil {
			if err := verify(data); err != nil {
				return nil, err
			}
		}
		if updated || (s.Dir == "" && len(data) <= 64<<10) {
			s.mu.Lock()
			if s.memory == nil {
				s.memory = map[string][]byte{}
			}
			s.memory[key] = data
			s.mu.Unlock()
		}
		if s.Dir == "" {
			return data, nil
		}
		if err = os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			return nil, err
		}
		f, err := os.CreateTemp(filepath.Dir(file), "part-")
		if err != nil {
			return nil, err
		}
		defer os.Remove(f.Name())
		_, err = f.Write(data)
		closeErr := f.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
		if err = os.Rename(f.Name(), file); err != nil {
			return nil, err
		}
		return data, nil
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-r:
		if result.Err != nil {
			return nil, result.Err
		}
		data, ok := result.Val.([]byte)
		if !ok {
			return nil, errors.New("invalid cached asset type")
		}
		return data, nil
	}
}

type httpStatusError struct {
	rateLimited bool
	code        int
	path        string
}

func (e httpStatusError) Error() string { return fmt.Sprintf("fetch %s: HTTP %d", e.path, e.code) }

func (s *Store) get(ctx context.Context, uri, accept string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, uri, nil)
	if err != nil {
		return nil, err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	client := s.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		limited := resp.StatusCode == http.StatusForbidden && (resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != "")
		return nil, httpStatusError{code: resp.StatusCode, path: req.URL.Host + req.URL.Path, rateLimited: limited}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err == nil && int64(len(data)) > limit {
		return nil, fmt.Errorf("asset exceeds %d bytes", limit)
	}
	return data, err
}
