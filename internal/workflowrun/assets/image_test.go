package assets

import (
	"archive/tar"
	"bytes"
	"slices"
	"testing"
)

func TestImageReferences(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{"busybox:1": "registry-1.docker.io/library/busybox:1", "docker.io/busybox:1": "registry-1.docker.io/library/busybox:1", "user/image:tag": "registry-1.docker.io/user/image:tag", "ghcr.io/user/pkg:v1": "ghcr.io/user/pkg:v1"} {
		r, err := imageReference(name)
		if err != nil || r.String() != want {
			t.Errorf("%s: %s, %v", name, r.String(), err)
		}
	}
}

func TestLayerWhiteouts(t *testing.T) {
	t.Parallel()
	pack := func(names ...string) []byte {
		var b bytes.Buffer
		w := tar.NewWriter(&b)
		for _, name := range names {
			if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o644}); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	a, err := InspectLayer(pack("./dir/new", "dir/.wh.old", "dir/sub/.wh..wh..opq"))
	if err != nil || !slices.Equal(a.Remove, []Whiteout{{"dir/old", false}, {"dir/sub", true}}) {
		t.Fatalf("whiteouts: %v, %v", a.Remove, err)
	}
	for _, p := range []string{"../escape", "/.wh.escape", "dir/.wh...", "./.actionlint-unpack/busybox"} {
		if _, err := InspectLayer(pack(p)); err == nil {
			t.Errorf("accepted %q", p)
		}
	}
}

func TestMutableReferenceIsStableWithinRun(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	calls := 0
	resolve := func() ([]byte, error) { calls++; return []byte{byte(calls)}, nil }
	for i := 1; i <= 2; i++ {
		s := Store{Dir: dir}
		for range 2 {
			b, err := s.cached(t.Context(), "ref:sample", true, resolve)
			if err != nil || int(b[0]) != i {
				t.Fatalf("run %d: %v %v", i, b, err)
			}
		}
	}
	if calls != 2 {
		t.Fatalf("resolved mutable reference %d times", calls)
	}
}
