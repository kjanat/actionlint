package oci

import (
	"context"
	"errors"

	"actionlint.kjanat.dev/v2/internal/model/pluginreference"
	"actionlint.kjanat.dev/v2/internal/plugins/artifacts"
)

// The browser analysis uses bundled plugins and host-provided tool runners.
// OCI registry acquisition is available in the native build.
var errBrowserOCI = errors.New("OCI plugin acquisition is unavailable in the browser")

func Pull(context.Context, pluginreference.OCIReference, artifacts.Options) (*artifacts.Artifact, error) {
	return nil, errBrowserOCI
}

func Cached(context.Context, pluginreference.OCIReference, artifacts.Options) (*artifacts.Artifact, error) {
	return nil, errBrowserOCI
}

func Layer(context.Context, string, string, artifacts.Options) ([]byte, error) {
	return nil, errBrowserOCI
}

func PullLayers(context.Context, string, artifacts.Options) error {
	return errBrowserOCI
}

func Digests(context.Context, string, artifacts.Options) ([]string, error) {
	return nil, errBrowserOCI
}

func Describe(context.Context, string, artifacts.Options) (map[string]artifacts.OCIPlatform, error) {
	return nil, errBrowserOCI
}

func Pin(context.Context, string, artifacts.Options) (string, error) {
	return "", errBrowserOCI
}
