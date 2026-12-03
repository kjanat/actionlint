package assets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"actionlint.kjanat.dev/v2/internal/plugins/artifacts/oci"
	ociv1 "github.com/opencontainers/image-spec/specs-go/v1"
)

type Image struct {
	ID         string
	Config     ociv1.ImageConfig
	Layers     []ociv1.Descriptor
	repository oci.ImageFetcher
}

func imageReference(name string) (oci.ImageReference, error) {
	name = strings.TrimPrefix(name, "docker://")
	first, rest, ok := strings.Cut(name, "/")
	switch {
	case !ok:
		name = "registry-1.docker.io/library/" + name
	case first == "docker.io" || first == "index.docker.io":
		if !strings.Contains(rest, "/") {
			rest = "library/" + rest
		}
		name = "registry-1.docker.io/" + rest
	case !strings.ContainsAny(first, ".:") && first != "localhost":
		name = "registry-1.docker.io/" + name
	}
	return oci.ParseImageReference(name)
}

func (s *Store) Image(ctx context.Context, name, user, password string) (*Image, error) {
	name = strings.TrimPrefix(name, "docker://")
	ref, err := imageReference(name)
	if err != nil {
		return nil, err
	}
	if s.LocalImage != nil {
		b, err := s.LocalImage(ctx, name)
		if err != nil {
			return nil, err
		}
		if b != nil {
			return s.importImage(ctx, name, ref, b)
		}
	}
	repo, err := oci.OpenImageRepository(ref, user, password, s.Client)
	if err != nil {
		return nil, err
	}
	tag := ref.ReferenceOrDefault()
	raw, err := s.cached(ctx, "oci-ref:"+ref.String(), !strings.Contains(tag, ":"), func() ([]byte, error) {
		d, err := repo.Resolve(ctx, tag)
		if err != nil {
			return nil, err
		}
		return json.Marshal(d)
	})
	if err != nil {
		return nil, err
	}
	var d ociv1.Descriptor
	if err = json.Unmarshal(raw, &d); err != nil {
		return nil, err
	}
	return s.readImage(ctx, name, repo, d)
}

func (s *Store) readImage(ctx context.Context, name string, repo oci.ImageFetcher, d ociv1.Descriptor) (*Image, error) {
	for range 4 {
		b, err := s.blob(ctx, repo, d, 4<<20)
		if err != nil {
			return nil, err
		}
		switch d.MediaType {
		case ociv1.MediaTypeImageIndex, "application/vnd.docker.distribution.manifest.list.v2+json":
			var index ociv1.Index
			if err = json.Unmarshal(b, &index); err != nil {
				return nil, err
			}
			found := false
			for _, m := range index.Manifests {
				if p := m.Platform; p != nil && p.OS == "linux" && p.Architecture == "arm64" && (p.Variant == "" || p.Variant == "v8") {
					d = m
					found = true
					break
				}
			}
			if !found {
				return nil, fmt.Errorf("%s has no linux/arm64 manifest", name)
			}
		case ociv1.MediaTypeImageManifest, "application/vnd.docker.distribution.manifest.v2+json":
			var m ociv1.Manifest
			if err = json.Unmarshal(b, &m); err != nil {
				return nil, err
			}
			b, err = s.blob(ctx, repo, m.Config, 4<<20)
			if err != nil {
				return nil, err
			}
			var image ociv1.Image
			if err = json.Unmarshal(b, &image); err != nil {
				return nil, err
			}
			if image.OS != "linux" || image.Architecture != "arm64" {
				return nil, fmt.Errorf("%s is %s/%s, expected linux/arm64", name, image.OS, image.Architecture)
			}
			if len(m.Layers) > 128 {
				return nil, errors.New("image exceeds 128 layers")
			}
			return &Image{ID: d.Digest.Encoded(), Config: image.Config, Layers: m.Layers, repository: repo}, nil
		default:
			return nil, fmt.Errorf("unsupported image manifest type %q", d.MediaType)
		}
	}
	return nil, errors.New("image indexes nested too deeply")
}

func (s *Store) blob(ctx context.Context, repo oci.ImageFetcher, d ociv1.Descriptor, limit int64) ([]byte, error) {
	if d.Digest.Validate() != nil || !d.Digest.Algorithm().Available() || d.Size < 0 || d.Size > limit {
		return nil, fmt.Errorf("invalid or oversized OCI descriptor %s", d.Digest)
	}
	verify := func(b []byte) error {
		if int64(len(b)) != d.Size || d.Digest.Algorithm().FromBytes(b) != d.Digest {
			return fmt.Errorf("corrupt OCI blob %s", d.Digest)
		}
		return nil
	}
	if files, ok := repo.(layoutFiles); ok {
		b, err := files.blob(d)
		if err != nil {
			return nil, err
		}
		if err := verify(b); err != nil {
			return nil, err
		}
		return b, nil
	}
	return s.cachedValidated(ctx, "oci-blob:"+d.Digest.String(), false, verify, func() ([]byte, error) {
		return oci.ReadImageBlob(ctx, repo, d)
	})
}

func (s *Store) Layer(ctx context.Context, img *Image, d ociv1.Descriptor) ([]byte, error) {
	return s.blob(ctx, img.repository, d, 256<<20)
}
