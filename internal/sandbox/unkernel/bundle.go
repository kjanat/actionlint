package unkernel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"actionlint.kjanat.dev/v2/internal/base/files"

	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp"
)

const (
	Version    = "0.3.0-261130-3ef745b"
	Digest     = "a0a4efd7c0d321fab7fb1d287659550586fc7aad0cd41c645fe0e3f090ba12ab"
	bundleSize = 12692003
	bundleURL  = "https://cdn.jsdelivr.net/npm/unkernel@" + Version + "/dist/unkernel.wasm"
)

var errBundleChecksum = errors.New("unkernel " + Version + " checksum mismatch")

func readBundle(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, bundleSize+1))
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if len(data) != bundleSize || hex.EncodeToString(sum[:]) != Digest {
		return nil, errBundleChecksum
	}
	return data, nil
}

func bundleFile(ctx context.Context, name string) ([]byte, error) {
	f, err := files.New(ctx, nil, nil).Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readBundle(f)
}

// Bundle loads the pinned kernel from an explicit file or the local cache.
// A cache miss downloads the kernel unless the invocation is offline.
func Bundle(ctx context.Context, local, cache string, offline bool, connections acquisitionhttp.Connections) ([]byte, error) {
	if local != "" {
		return bundleFile(ctx, local)
	}
	dir := filepath.Join(cache, "unkernel")
	target := filepath.Join(dir, Digest+".wasm")
	if data, err := bundleFile(ctx, target); err == nil {
		return data, nil
	} else if !os.IsNotExist(err) && (offline || !errors.Is(err, errBundleChecksum)) {
		return nil, fmt.Errorf("cached kernel %s: %w", target, err)
	}
	if offline {
		return nil, fmt.Errorf("unkernel %s is not cached; supply --kernel or run online once", Version)
	}
	uri, _ := url.Parse(bundleURL)
	// The endpoint is compiled into actionlint. Workflow data cannot select it.
	grant, err := acquisitionhttp.ExplicitEndpoint(uri)
	if err != nil {
		return nil, err
	}
	transport, err := acquisitionhttp.Transport(uri, grant, connections)
	if err != nil {
		return nil, err
	}
	client := http.Client{Timeout: time.Minute, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, bundleURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch unkernel: %s", resp.Status)
	}
	data, err := readBundle(resp.Body)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(dir, "kernel-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(data)
	closeErr := tmp.Close()
	if writeErr != nil {
		return nil, writeErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if err = os.Rename(tmp.Name(), target); err != nil {
		if _, checkErr := bundleFile(ctx, target); checkErr != nil {
			return nil, err
		}
	}
	return data, nil
}
