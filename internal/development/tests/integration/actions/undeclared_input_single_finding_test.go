package actions_test

import (
	"path/filepath"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
	"actionlint.kjanat.dev/v2/internal/results"
)

func TestUndeclaredActionInputHasOneFinding(t *testing.T) {
	t.Parallel()
	const header = "name: probe\ndescription: probe\ninputs: {known: {description: known}}\n"
	for _, tc := range []struct{ name, manifest string }{
		{"Docker argument", header + "runs:\n  using: docker\n  image: docker://alpine\n  args: ['${{ inputs.__unknown_probe }}', '${{ inputs.known }}']\n"},
		{"Docker environment", header + "runs:\n  using: docker\n  image: docker://alpine\n  env: {PROBE: '${{ inputs.__unknown_probe }}', KNOWN: '${{ inputs.known }}'}\n"},
		{"composite step", header + "runs:\n  using: composite\n  steps:\n    - uses: docker://alpine\n      env: {PROBE: '${{ inputs.__unknown_probe }}', KNOWN: '${{ inputs.known }}'}\n"},
		{"composite output", header + "outputs: {probe: {description: probe, value: '${{ inputs.__unknown_probe }}'}}\nruns:\n  using: composite\n  steps:\n    - uses: docker://alpine\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			manifest := fixturefiles.Write(t, root, "action/action.yml", tc.manifest)
			workflow := fixturefiles.Write(t, root, ".github/workflows/ci.yml", "on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: ./action\n        with: {known: value}\n")
			for _, run := range []struct {
				name  string
				paths []string
			}{
				{"action", []string{manifest}},
				{"workflow and action", []string{workflow, manifest}},
			} {
				result, err := checking.Check(t.Context(), checking.Options{WorkingDir: root}, checkrequest.Request{Kind: checkrequest.Files, Paths: run.paths})
				if err != nil {
					t.Fatal(err)
				}
				var matches []results.PublishedDiagnostic
				for _, d := range result.Diagnostics {
					if d.Rule == "expression-reference" && d.Code == "unknown-property" {
						matches = append(matches, d)
					}
				}
				if len(matches) != 1 || filepath.ToSlash(matches[0].Path) != "action/action.yml" {
					t.Fatalf("%s: want one unknown-property finding in action/action.yml, got %+v", run.name, result.Diagnostics)
				}
			}
		})
	}
}
