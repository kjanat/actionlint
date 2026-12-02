package assets

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"

	"github.com/klauspost/compress/zstd"
)

type Whiteout struct {
	Path   string
	Opaque bool
}
type LayerArchive struct {
	Data   []byte
	Gzip   bool
	Remove []Whiteout
}

// InspectLayer identifies whiteouts before extraction: OCI removals apply to the lower layer even if
// an entry from the new layer precedes its whiteout in the archive.
func InspectLayer(b []byte) (LayerArchive, error) {
	a := LayerArchive{Data: b}
	var src io.Reader = bytes.NewReader(b)
	switch {
	case bytes.HasPrefix(b, []byte{0x1f, 0x8b}):
		gz, err := gzip.NewReader(src)
		if err != nil {
			return a, err
		}
		defer gz.Close()
		src = gz
		a.Gzip = true
	case bytes.HasPrefix(b, []byte{0x28, 0xb5, 0x2f, 0xfd}):
		z, err := zstd.NewReader(src, zstd.WithDecoderMaxMemory(128<<20))
		if err != nil {
			return a, err
		}
		defer z.Close()
		a.Data, err = io.ReadAll(io.LimitReader(z, (256<<20)+1))
		if err != nil || len(a.Data) > 256<<20 {
			return a, errors.New("invalid or oversized zstd image layer")
		}
		src = bytes.NewReader(a.Data)
	}
	limit := &io.LimitedReader{R: src, N: (1 << 30) + 1}
	t := tar.NewReader(limit)
	for range 1000000 {
		h, err := t.Next()
		if err == io.EOF && limit.N > 0 {
			return a, nil
		}
		if err != nil {
			return a, fmt.Errorf("invalid layer: %w", err)
		}
		name := strings.TrimSuffix(strings.TrimPrefix(h.Name, "./"), "/")
		if name == "" || name == "." {
			continue
		}
		if !fs.ValidPath(name) || strings.Split(name, "/")[0] == ".actionlint-unpack" {
			return a, fmt.Errorf("invalid image entry %q", h.Name)
		}
		if leaf := path.Base(name); strings.HasPrefix(leaf, ".wh.") {
			if h.Typeflag != tar.TypeReg || h.Size != 0 {
				return a, fmt.Errorf("invalid whiteout %q: expected an empty regular file", name)
			}
			parent := path.Dir(name)
			if leaf == ".wh..wh..opq" {
				a.Remove = append(a.Remove, Whiteout{Path: parent, Opaque: true})
			} else {
				base := strings.TrimPrefix(leaf, ".wh.")
				if base == "" || base == "." || base == ".." {
					return a, fmt.Errorf("invalid whiteout %q", name)
				}
				a.Remove = append(a.Remove, Whiteout{Path: path.Join(parent, base)})
			}
		}
	}
	return a, errors.New("image layer contains too many entries")
}
