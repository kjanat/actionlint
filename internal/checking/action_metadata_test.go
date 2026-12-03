package checking

import (
	"context"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/model/availability"
)

type metadataProvider func(context.Context, actions.Reference) (actions.Manifest, error)

func (p metadataProvider) Lookup(ctx context.Context, r actions.Reference) (actions.Manifest, error) {
	return p(ctx, r)
}

func TestRequiredActionMetadataAndCoverage(t *testing.T) {
	t.Parallel()
	for _, enabled := range []bool{false, true} {
		cfg, err := ConfigurationRules().ParseOverlay("config", []byte("lint: {rules: {conventions: {missing-action-metadata: "+map[bool]string{false: "off", true: "on"}[enabled]+"}}}"))
		if err != nil {
			t.Fatal(err)
		}
		for _, missing := range []availability.Unavailability{availability.Offline(), availability.CacheMiss(), availability.LookupDisabled(), availability.Failed(), availability.NotFound()} {
			result, err := Check(t.Context(), Options{WorkingDir: t.TempDir(), ConfigOverlays: []configuration.Overlay{cfg}, RemoteActions: metadataProvider(func(context.Context, actions.Reference) (actions.Manifest, error) {
				return actions.UnavailableManifest(missing), nil
			})}, checkrequest.Request{Kind: checkrequest.Stdin, Reader: strings.NewReader("on: push\njobs: {test: {runs-on: ubuntu-latest, steps: [{uses: example/action@v1}]}}"), Name: "workflow.yml"})
			if err != nil {
				t.Fatal(err)
			}
			if len(result.ActionMetadata) != 1 || result.ActionMetadata[0].Availability.Reason() != missing.Reason() {
				t.Fatalf("reason=%s coverage=%v", missing.Reason(), result.ActionMetadata)
			}
			count := 0
			for _, d := range result.Diagnostics {
				if d.Rule == "missing-action-metadata" {
					count++
					if !strings.Contains(d.Message, string(missing.Reason())) {
						t.Fatalf("missing reason: %s", d.Message)
					}
				}
			}
			want := 0
			if enabled && (missing.Reason() == availability.FailedReason || missing.Reason() == availability.NotFoundReason) {
				want = 1
			}
			if count != want {
				t.Fatalf("enabled=%v reason=%s findings=%v", enabled, missing.Reason(), result.Diagnostics)
			}
		}
	}
}

func TestDockerfileOnlyActionMetadataPolicyAndCoverage(t *testing.T) {
	t.Parallel()
	const spec = "example/action/nested@v1"
	const commit = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	cfg, err := ConfigurationRules().ParseOverlay("config", []byte("lint: {rules: {conventions: {missing-action-metadata: on}}}"))
	if err != nil {
		t.Fatal(err)
	}
	provider, _ := remoteCompositeProvider(t, map[string]string{"example/action/nested": ""})
	lookup := metadataProvider(func(ctx context.Context, ref actions.Reference) (actions.Manifest, error) {
		manifest, err := provider.Lookup(ctx, ref)
		if err != nil {
			return actions.Manifest{}, err
		}
		return actions.DockerfileOnly(manifest.Selection())
	})
	result, err := Check(t.Context(), Options{WorkingDir: t.TempDir(), ConfigOverlays: []configuration.Overlay{cfg}, RemoteActions: lookup}, checkrequest.Request{Kind: checkrequest.Stdin, Reader: strings.NewReader("on: push\njobs: {test: {runs-on: ubuntu-latest, steps: [{uses: " + spec + "}]}}"), Name: "workflow.yml"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.ActionMetadata) != 1 {
		t.Fatalf("coverage = %+v", result.ActionMetadata)
	}
	report := result.ActionMetadata[0].Report()
	if report.State != actions.MetadataUnavailable || result.ActionMetadata[0].Availability.Reason() != availability.DockerfileOnlyReason || report.Reason != availability.NotFoundReason || !report.DockerfileOnly || report.Manifest != "" || report.Host != "github.com" || report.Repository != "example/action" || report.Directory != "nested" || report.Commit != commit || report.SelectedObject != commit || report.SelectedRef != "refs/tags/v1" {
		t.Fatalf("Dockerfile-only coverage = %+v", report)
	}
	count := 0
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.Rule == "missing-action-metadata" {
			count++
			if diagnostic.Message != "Dockerfile-only action "+spec+" has no YAML manifest (action.yml or action.yaml)" {
				t.Fatal(diagnostic.Message)
			}
		}
	}
	if count != 1 {
		t.Fatalf("policy findings = %d", count)
	}
}
