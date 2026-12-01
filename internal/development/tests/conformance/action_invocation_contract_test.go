package conformance_test

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
)

// Source-backed contract fixture, not a live runner trace.
// ContainerActionHandler selects its main executable and arguments separately:
// https://github.com/actions/runner/blob/a5af204a857807848fd3e6c2a52da83ede3095d9/src/Runner.Worker/Handlers/ContainerActionHandler.cs#L103-L158
// ActionManager's NodeJSActionExecutionData and ContainerActionExecutionData
// each derive HasPre from their own nonempty pre field:
// https://github.com/actions/runner/blob/a5af204a857807848fd3e6c2a52da83ede3095d9/src/Runner.Worker/ActionManager.cs
func TestPinnedRunnerActionManifestCommandAndPreStage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, runs                               string
		manifestEntrypoint, manifestArgs, hasPre bool
	}{
		{"caller supplies both", "{using: docker, image: 'docker://alpine'}", false, false, false},
		{"manifest selects executable", "{using: docker, image: 'docker://alpine', entrypoint: /bin/sh}", true, false, false},
		{"manifest selects zero arguments", "{using: docker, image: 'docker://alpine', args: []}", false, true, false},
		{"manifest evaluates argument sequence", "{using: docker, image: 'docker://alpine', args: ['${{ inputs.args }}'], pre-entrypoint: init.sh}", false, true, true},
		{"node pre with condition", "{using: node24, main: main.js, pre: init.js, pre-if: 'false'}", false, false, true},
		{"node post only", "{using: node24, main: main.js, post: cleanup.js}", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := []byte("name: fixture\ndescription: fixture\nruns: " + tc.runs + "\n")
			meta, err := actionmeta.ParseActionMetadata("action.yml", source)
			if err != nil {
				t.Fatal(err)
			}
			remote := actionmeta.InspectDefinition(source)
			definition, ok := remote.Definition()
			if !ok {
				t.Fatalf("inspection: %v", remote.Problems())
			}
			for _, d := range []actionmeta.Definition{actionmeta.NewDefinition(meta), definition} {
				if got := d.ManifestSelectsContainerCommandField("entrypoint"); got != tc.manifestEntrypoint {
					t.Errorf("manifest selects entrypoint = %v, want %v", got, tc.manifestEntrypoint)
				}
				if got := d.ManifestSelectsContainerCommandField("args"); got != tc.manifestArgs {
					t.Errorf("manifest selects args = %v, want %v", got, tc.manifestArgs)
				}
			}
			if got := meta.Runs.HasDeclaredPreHook(); got != tc.hasPre {
				t.Errorf("HasPre = %v, want %v", got, tc.hasPre)
			}
		})
	}
}
