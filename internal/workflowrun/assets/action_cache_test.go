package assets

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

type savedActions map[string][]byte

func (s savedActions) Load(_ context.Context, key string) ([]byte, error) { return s[key], nil }
func (s savedActions) Save(_ context.Context, key string, b []byte) error { s[key] = b; return nil }

func TestActionCacheAcrossInvocations(t *testing.T) {
	t.Parallel()
	cache := savedActions{}
	const sha = "1234567890123456789012345678901234567890"
	name := "ref:owner/repo@main"
	fetch := func(key string, ref bool, load func() ([]byte, error)) ([]byte, error) {
		s := Store{ActionCache: cache}
		return s.actionCached(t.Context(), key, ref, load)
	}
	_, err := fetch(name, true, func() ([]byte, error) { return []byte(sha), nil })
	if err != nil {
		t.Fatal(err)
	}
	b, err := fetch(name, true, func() ([]byte, error) { return nil, httpStatusError{code: http.StatusTooManyRequests, path: "test"} })
	if err != nil || string(b) != sha {
		t.Fatalf("rate limited ref: %q %v", b, err)
	}
	_, err = fetch(name, true, func() ([]byte, error) { return nil, httpStatusError{code: http.StatusNotFound, path: "test"} })
	if err == nil {
		t.Fatal("deleted ref used stale resolution")
	}
	_, err = fetch(name, true, func() ([]byte, error) { return nil, httpStatusError{code: http.StatusForbidden, path: "test"} })
	if err == nil {
		t.Fatal("permission error used stale resolution")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	b, err = fetch(name, true, func() ([]byte, error) { return (&Store{}).get(t.Context(), srv.URL, "", 64) })
	if err != nil || string(b) != sha {
		t.Fatalf("exhausted GitHub quota: %q %v", b, err)
	}
	archive := "git-tree:owner/repo@" + sha
	cache[archive] = []byte("verified archive")
	b, err = fetch(archive, false, func() ([]byte, error) { return nil, errors.New("fetched immutable tree twice") })
	if err != nil || string(b) != "verified archive" {
		t.Fatalf("cached tree: %q %v", b, err)
	}
}

func TestInvalidRuntimeIsNeverCached(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte("incomplete runtime"))
	}))
	defer srv.Close()
	store := Store{Dir: t.TempDir(), FixedURL: func(string) string { return srv.URL }}
	for range 2 {
		if _, err := store.CRun(t.Context()); err == nil {
			t.Fatal("accepted invalid runtime")
		}
	}
	if n := requests.Load(); n != 2 {
		t.Fatalf("retried a corrupt download %d times, want 2 requests", n)
	}
}
