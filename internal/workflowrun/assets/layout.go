package assets

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	ociv1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/oras-project/oras-go/v3/content"
	"github.com/oras-project/oras-go/v3/registry"
)

func (s *Store) importImage(ctx context.Context, name string, ref registry.Reference, archive []byte) (*Image, error) {
	if len(archive) > 512<<20 {
		return nil, fmt.Errorf("OCI layout exceeds 512 MiB")
	}
	r := bytes.NewReader(archive)
	t := tar.NewReader(r)
	files := map[string][]byte{}
	for {
		h, err := t.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		p := strings.TrimPrefix(h.Name, "./")
		if p != "index.json" && p != "oci-layout" && !strings.HasPrefix(p, "blobs/") {
			continue
		}
		off := len(archive) - r.Len()
		if h.Size < 0 || h.Size > int64(r.Len()) || files[p] != nil {
			return nil, fmt.Errorf("invalid OCI layout entry %s", p)
		}
		files[p] = archive[off : off+int(h.Size)]
	}
	var layout ociv1.ImageLayout
	if err := json.Unmarshal(files["oci-layout"], &layout); err != nil || layout.Version != "1.0.0" {
		return nil, fmt.Errorf("invalid OCI image layout")
	}
	var idx ociv1.Index
	if err := json.Unmarshal(files["index.json"], &idx); err != nil {
		return nil, err
	}
	for _, d := range idx.Manifests {
		if p := d.Platform; p != nil && (p.OS != "linux" || p.Architecture != "arm64") {
			continue
		}
		if strings.Contains(ref.Reference, ":") {
			if ref.Reference != d.Digest.String() {
				continue
			}
		} else if len(idx.Manifests) > 1 {
			tag := d.Annotations[ociv1.AnnotationRefName]
			if tag != name && tag != ref.ReferenceOrDefault() {
				continue
			}
		}
		fetch := content.FetcherFunc(func(_ context.Context, d ociv1.Descriptor) (io.ReadCloser, error) {
			b, ok := files["blobs/"+d.Digest.Algorithm().String()+"/"+d.Digest.Encoded()]
			if !ok {
				return nil, fmt.Errorf("missing OCI blob %s", d.Digest)
			}
			return io.NopCloser(bytes.NewReader(b)), nil
		})
		return s.readImage(ctx, name, fetch, d)
	}
	return nil, fmt.Errorf("OCI layout has no matching image for %s", name)
}
