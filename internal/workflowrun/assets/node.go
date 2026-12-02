package assets

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
)

//go:embed runtime.json
var runtimeManifest []byte

type runtimeAsset struct {
	URL, SHA256, SHA512 string
	Limit               int64
}

var runtimes = func() map[string]runtimeAsset {
	var m map[string]runtimeAsset
	if err := json.Unmarshal(runtimeManifest, &m); err != nil {
		panic(err)
	}
	return m
}()

func (s *Store) runtime(ctx context.Context, name string) ([]byte, error) {
	p, ok := runtimes[name]
	if !ok {
		return nil, fmt.Errorf("unknown guest runtime %s", name)
	}
	key := p.SHA256 + p.SHA512
	verify := func(b []byte) error {
		if p.SHA256 != "" {
			if fmt.Sprintf("%x", sha256.Sum256(b)) != p.SHA256 {
				return fmt.Errorf("invalid %s digest", name)
			}
		} else {
			sum := sha512.Sum512(b)
			if base64.StdEncoding.EncodeToString(sum[:]) != p.SHA512 {
				return fmt.Errorf("invalid %s integrity", name)
			}
		}
		return nil
	}
	return s.cachedValidated(ctx, "guest-runtime:"+key, false, verify, func() ([]byte, error) {
		uri := p.URL
		if s.FixedURL != nil {
			uri = s.FixedURL(name)
		}
		return s.get(ctx, uri, "application/octet-stream", p.Limit)
	})
}

func (s *Store) Debian(ctx context.Context) ([]byte, error) { return s.runtime(ctx, "debian.erofs") }
func (s *Store) CRun(ctx context.Context) ([]byte, error)   { return s.runtime(ctx, "crun-arm64") }
func (s *Store) Node(ctx context.Context, using string) ([]byte, error) {
	a, err := s.runtime(ctx, using+".tgz")
	if err != nil {
		return nil, err
	}
	gz, err := gzip.NewReader(bytes.NewReader(a))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	t := tar.NewReader(gz)
	for {
		h, err := t.Next()
		if err != nil {
			return nil, fmt.Errorf("read Node binary: %w", err)
		}
		if h.Name == "package/bin/node" && h.Typeflag == tar.TypeReg && h.Size > 0 && h.Size <= 200<<20 {
			binary := make([]byte, int(h.Size))
			_, err := io.ReadFull(t, binary)
			return binary, err
		}
	}
}

func RuntimeIntegrity(name string) (string, error) {
	p, ok := runtimes[name]
	if !ok {
		return "", fmt.Errorf("unknown guest runtime %s", name)
	}
	if p.SHA512 != "" {
		return "sha512-" + p.SHA512, nil
	}
	b, err := hex.DecodeString(p.SHA256)
	if err != nil {
		return "", err
	}
	return "sha256-" + base64.StdEncoding.EncodeToString(b), nil
}
