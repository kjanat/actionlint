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

	"golang.org/x/sync/singleflight"
)

type Store struct {
	LocalImage func(context.Context, string) ([]byte, error)
	FixedURL   func(string) string
	Dir        string
	Offline    bool
	Client     *http.Client
	mu         sync.Mutex
	memory     map[string][]byte
	group      singleflight.Group
}

func (s *Store) cached(ctx context.Context, key string, updated bool, load func() (data []byte, err error)) ([]byte, error) {
	hash := sha256.Sum256([]byte(key))
	file := filepath.Join(s.Dir, "job-assets", hex.EncodeToString(hash[:]))
	r := s.group.DoChan(key, func() (any, error) {
		if !updated || s.Offline {
			if s.Dir != "" {
				data, err := os.ReadFile(file)
				if err == nil {
					return data, nil
				}
				if !errors.Is(err, os.ErrNotExist) {
					return nil, err
				}
			} else {
				s.mu.Lock()
				data, ok := s.memory[key]
				s.mu.Unlock()
				if ok {
					return data, nil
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
		if s.Dir == "" {
			s.mu.Lock()
			if s.memory == nil {
				s.memory = map[string][]byte{}
			}
			s.memory[key] = data
			s.mu.Unlock()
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
		return result.Val.([]byte), nil
	}
}

func (s *Store) get(ctx context.Context, uri, accept string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", uri, nil)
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
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("fetch %s: HTTP %d", req.URL.Host+req.URL.Path, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err == nil && int64(len(data)) > limit {
		return nil, fmt.Errorf("asset exceeds %d bytes", limit)
	}
	return data, err
}
