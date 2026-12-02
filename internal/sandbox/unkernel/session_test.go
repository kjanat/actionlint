package unkernel

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestGuestSession(t *testing.T) {
	t.Parallel()
	kernel := os.Getenv("ACTIONLINT_TEST_KERNEL")
	if kernel == "" {
		kernel = "../../../libraries/browser-lsp/node_modules/unkernel/dist/unkernel.wasm"
		if _, err := os.Stat(kernel); os.IsNotExist(err) {
			t.Skip("install the browser workspace dependencies or set ACTIONLINT_TEST_KERNEL")
		}
	}
	bundle, err := bundleFile(t.Context(), kernel)
	if err != nil {
		t.Fatal(err)
	}
	parent, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	session, err := Open(parent, bundle, map[string]File{"input": {Data: []byte("workspace contents"), Mode: 0o600}})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	// Exercise partial sectors and successive writes on the guest-to-host disk.
	for _, n := range []int{65537, 513, 65537} {
		data := bytes.Repeat([]byte{0, 0xff, 0x50, 0x4b}, (n+3)/4)[:n]
		if err := session.Put(parent, "/tmp/binary", data); err != nil {
			t.Fatal(err)
		}
		actual, err := session.Get(parent, "/tmp/binary", len(data))
		if err != nil || !bytes.Equal(actual, data) {
			t.Fatalf("transfer of %d bytes: returned %d bytes, %v", n, len(actual), err)
		}
	}

	first, err := session.Exec(parent, Step{Directory: "/workspace", Script: "cat input > copy; echo created; echo diagnostic >&2; echo 'answer=42' >> \"$GITHUB_OUTPUT\"; exit 7"})
	if err != nil || first.Code != 7 || first.Stdout != "created\n" || first.Stderr != "diagnostic\n" || first.Outputs != "answer=42\n" {
		t.Fatalf("first command returned %#v, %v", first, err)
	}
	next, err := session.Exec(parent, Step{Directory: "/workspace", Script: "cat copy; uname -m"})
	if err != nil || next.Stdout != "workspace contentsaarch64\n" {
		t.Fatalf("second command returned %#v, %v", next, err)
	}
	ctx, stop := context.WithTimeout(parent, 200*time.Millisecond)
	defer stop()
	if _, err := session.Exec(ctx, Step{Directory: "/workspace", Script: "while :; do :; done"}); err == nil {
		t.Fatal("expected the busy loop to be cancelled")
	}
	select {
	case <-session.done:
	case <-time.After(5 * time.Second):
		t.Fatal("guest continued after cancellation")
	}
}

func TestBundleChecksLocalFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "kernel.wasm")
	if err := os.WriteFile(path, []byte("invalid"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := bundleFile(t.Context(), path); err == nil {
		t.Fatal("accepted invalid kernel")
	}
}
