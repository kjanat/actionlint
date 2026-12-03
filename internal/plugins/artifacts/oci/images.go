package oci

import (
	"context"
	"net/http"
	"net/url"
	"runtime"

	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp"
	ociv1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/oras-project/oras-go/v3/content"
	"github.com/oras-project/oras-go/v3/registry/remote"
	"github.com/oras-project/oras-go/v3/registry/remote/auth"
	"github.com/oras-project/oras-go/v3/registry/remote/credentials"
	"github.com/oras-project/oras-go/v3/registry/remote/properties"
)

type (
	ImageReference  = properties.Reference
	ImageFetcher    = content.Fetcher
	ImageFetchFunc  = content.FetcherFunc
	ImageRepository interface {
		ImageFetcher
		Resolve(context.Context, string) (ociv1.Descriptor, error)
	}
)

func ParseImageReference(s string) (ImageReference, error) { return properties.NewReference(s) }
func ReadImageBlob(ctx context.Context, f ImageFetcher, d ociv1.Descriptor) ([]byte, error) {
	return content.FetchAll(ctx, f, d)
}

// OpenImageRepository sets up registry authentication and confines automatic
// native connections to custom registries to public destinations.
func OpenImageRepository(ref ImageReference, user, password string, client *http.Client) (ImageRepository, error) {
	repo, err := remote.NewRepository(ref.Registry + "/" + ref.Repository)
	if err != nil {
		return nil, err
	}
	if client == nil && runtime.GOOS != "js" && ref.Registry != "registry-1.docker.io" && ref.Registry != "ghcr.io" {
		t, err := acquisitionhttp.Transport(&url.URL{Scheme: "https", Host: ref.Registry}, acquisitionhttp.Grant{}, acquisitionhttp.Connections{})
		if err != nil {
			return nil, err
		}
		client = &http.Client{Transport: t}
	}
	repo.Registry.Client = &auth.Client{Client: client, Cache: auth.NewCache(), CredentialFunc: credentials.StaticCredentialFunc(ref.Registry, credentials.Credential{Username: user, Password: password})}
	return repo, nil
}
