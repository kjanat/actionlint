package assets

import (
	"context"
	"errors"
	"net/http"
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
	archive := "git-tree:owner/repo@" + sha
	cache[archive] = []byte("verified archive")
	b, err = fetch(archive, false, func() ([]byte, error) { return nil, errors.New("fetched immutable tree twice") })
	if err != nil || string(b) != "verified archive" {
		t.Fatalf("cached tree: %q %v", b, err)
	}
}
