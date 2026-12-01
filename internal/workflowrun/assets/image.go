package assets

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"runtime"
	"strings"

	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp"
	ociv1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/oras-project/oras-go/v3/content"
	"github.com/oras-project/oras-go/v3/registry"
	"github.com/oras-project/oras-go/v3/registry/remote"
	"github.com/oras-project/oras-go/v3/registry/remote/auth"
	"github.com/oras-project/oras-go/v3/registry/remote/credentials"
)

type Image struct {
	ID         string
	Config     ociv1.ImageConfig
	Layers     []ociv1.Descriptor
	repository content.Fetcher
}

func imageReference(name string) (registry.Reference, error) {
	name = strings.TrimPrefix(name, "docker://")
	first, rest, ok := strings.Cut(name, "/")
	if !ok {
		name = "registry-1.docker.io/library/" + name
	} else if first == "docker.io" || first == "index.docker.io" {
		if !strings.Contains(rest, "/") {
			rest = "library/" + rest
		}
		name = "registry-1.docker.io/" + rest
	} else if !strings.ContainsAny(first, ".:") && first != "localhost" {
		name = "registry-1.docker.io/" + name
	}
	return registry.ParseReference(name)
}

func (s *Store) Image(ctx context.Context, name, user, password string) (*Image, error) {
	ref, err := imageReference(name)
	if err != nil {
		return nil, err
	}
	if s.LocalImage != nil {
		b, err := s.LocalImage(ctx, strings.TrimPrefix(name, "docker://"))
		if err != nil {
			return nil, err
		}
		if b != nil {
			return s.importImage(ctx, name, ref, b)
		}
	}
	repo, err := remote.NewRepository(ref.Registry + "/" + ref.Repository)
	if err != nil {
		return nil, err
	}
	client := s.Client
	if client == nil && runtime.GOOS != "js" && ref.Registry != "registry-1.docker.io" && ref.Registry != "ghcr.io" {
		t, err := acquisitionhttp.Transport(&url.URL{Scheme: "https", Host: ref.Registry}, acquisitionhttp.Grant{}, acquisitionhttp.Connections{})
		if err != nil {
			return nil, err
		}
		client = &http.Client{Transport: t}
	}
	repo.Registry.Client = &auth.Client{Client: client, Cache: auth.NewCache(), CredentialFunc: credentials.StaticCredentialFunc(ref.Registry, credentials.Credential{Username: user, Password: password})}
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

func (s *Store) readImage(ctx context.Context, name string, repo content.Fetcher, d ociv1.Descriptor) (*Image, error) {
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
				return nil, fmt.Errorf("image exceeds 128 layers")
			}
			return &Image{ID: d.Digest.Encoded(), Config: image.Config, Layers: m.Layers, repository: repo}, nil
		default:
			return nil, fmt.Errorf("unsupported image manifest type %q", d.MediaType)
		}
	}
	return nil, fmt.Errorf("image indexes nested too deeply")
}

func (s *Store) blob(ctx context.Context, repo content.Fetcher, d ociv1.Descriptor, limit int64) ([]byte, error) {
	if d.Digest.Validate() != nil || !d.Digest.Algorithm().Available() || d.Size < 0 || d.Size > limit {
		return nil, fmt.Errorf("invalid or oversized OCI descriptor %s", d.Digest)
	}
	b, err := s.cached(ctx, "oci-blob:"+d.Digest.String(), false, func() ([]byte, error) { return content.FetchAll(ctx, repo, d) })
	if err != nil {
		return nil, err
	}
	if int64(len(b)) != d.Size || d.Digest.Algorithm().FromBytes(b) != d.Digest {
		return nil, fmt.Errorf("corrupt OCI blob %s", d.Digest)
	}
	return b, nil
}

func (s *Store) Layer(ctx context.Context, img *Image, d ociv1.Descriptor) ([]byte, error) {
	return s.blob(ctx, img.repository, d, 256<<20)
}
