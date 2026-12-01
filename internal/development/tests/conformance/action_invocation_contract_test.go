package conformance_test

import (
	"encoding/json"
	"os"
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
)

func TestPinnedRunnerActionManifestCommandAndPreStage(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("testdata/action-invocation/reference.json")
	if err != nil {
		t.Fatal(err)
	}
	var capture struct {
		Revision     string
		Caller       struct{ Entrypoint, Args string }
		Observations []struct {
			Name, Manifest   string
			HasPre           *bool
			Entrypoint, Args *string // Node actions never call the container hook.
		}
	}
	if err := json.Unmarshal(data, &capture); err != nil {
		t.Fatal(err)
	}
	if capture.Revision != "a5af204a857807848fd3e6c2a52da83ede3095d9" || len(capture.Observations) != 6 ||
		capture.Caller.Entrypoint == "" || capture.Caller.Args == "" {
		t.Fatal("expected six observations and both caller inputs from the pinned runner")
	}
	for _, observed := range capture.Observations {
		t.Run(observed.Name, func(t *testing.T) {
			t.Parallel()
			source := []byte(observed.Manifest)
			meta, err := actionmeta.ParseActionMetadata("action.yml", source)
			if err != nil {
				t.Fatal(err)
			}
			remote := actionmeta.InspectDefinition(source)
			definition, ok := remote.Definition()
			if !ok {
				t.Fatalf("inspection: %v", remote.Problems())
			}
			if observed.HasPre == nil {
				t.Fatal("runner observation is missing HasPre")
			}
			if got := meta.Runs.HasDeclaredPreHook(); got != *observed.HasPre {
				t.Errorf("HasDeclaredPreHook() = %v, runner HasPre = %v", got, *observed.HasPre)
			}
			// The driver supplies distinct caller values. The Docker hook sees them
			// unchanged only when the handler takes that field from the caller.
			for path, d := range map[string]actionmeta.Definition{"parsed": actionmeta.NewDefinition(meta), "inspected": definition} {
				wantEntrypoint := observed.Entrypoint != nil && *observed.Entrypoint != capture.Caller.Entrypoint
				if got := d.ManifestSelectsContainerCommandField("entrypoint"); got != wantEntrypoint {
					t.Errorf("%s manifest selects entrypoint = %v, want %v", path, got, wantEntrypoint)
				}
				wantArgs := observed.Args != nil && *observed.Args != capture.Caller.Args
				if got := d.ManifestSelectsContainerCommandField("args"); got != wantArgs {
					t.Errorf("%s manifest selects args = %v, want %v", path, got, wantArgs)
				}
			}
		})
	}
}
