package actions_test

import (
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
	"actionlint.kjanat.dev/v2/internal/results"
)

func findingsOfALocalActionManifestThroughACallAndByItself(t *testing.T, manifestSource string, emptyFiles ...string) (called, standalone []results.PublishedDiagnostic) {
	t.Helper()
	root, _ := testutil.ExecutableFixture(t, "shellcheck")
	fixturefiles.Write(t, root, ".github/actionlint.yaml", configurationWithoutToolsAndWorkspaceRelativeUses)
	for _, file := range emptyFiles {
		fixturefiles.Write(t, root, file, "")
	}
	manifest := fixturefiles.Write(t, root, "inner/action.yml", manifestSource)
	workflow := fixturefiles.Write(t, root, ".github/workflows/ci.yml", workflowCallingLocalAction("./inner"))
	for _, check := range []struct {
		path     string
		findings *[]results.PublishedDiagnostic
	}{{workflow, &called}, {manifest, &standalone}} {
		result, err := checking.Check(t.Context(), checking.Options{WorkingDir: root}, checkrequest.Request{Kind: checkrequest.Files, Paths: []string{check.path}})
		if err != nil {
			t.Fatal(err)
		}
		*check.findings = result.Diagnostics
	}
	return called, standalone
}

func TestLocalActionManifestThatFailsToDecodeReportsEachDefectAtItsOwnPosition(t *testing.T) {
	t.Parallel()
	const compositeRuns = "runs:\n  using: composite\n  steps: []\n"
	for _, tc := range []struct {
		name, manifest string
		want           []string
	}{
		{
			// The runner fails the step with an "Unexpected value" error at the null input (GitHub run 49587897226).
			"null input before a duplicate input",
			"name: inner\ndescription: test\ninputs:\n  token:\n  Token:\n" + compositeRuns,
			[]string{"inner/action.yml:4:9 syntax-check/invalid-field-type", "inner/action.yml:5:3 syntax-check/duplicate-field"},
		},
		{
			"two sections of the wrong type",
			"name: inner\ndescription: test\ninputs: invalid inputs\noutputs: invalid outputs\n" + compositeRuns,
			[]string{"inner/action.yml:3:9 syntax-check/invalid-field-type", "inner/action.yml:4:10 syntax-check/invalid-field-type"},
		},
		{
			"decode error that the schema leaves to the decoder",
			"name: inner\ndescription: test\ninputs:\n  hello:\n    deprecationMessage:\n      this: value\n" + compositeRuns,
			[]string{"inner/action.yml:6:7 syntax-check/yaml"},
		},
		{
			"decode errors in a manifest without runs",
			"name: inner\ndescription: test\ninputs: invalid inputs\noutputs: invalid outputs\n",
			[]string{"inner/action.yml:1:1 syntax-check/missing-field", "inner/action.yml:3:9 syntax-check/invalid-field-type", "inner/action.yml:4:10 syntax-check/invalid-field-type"},
		},
		{
			"decode error beside an unknown runs key",
			"name: inner\ndescription: test\noutputs: invalid outputs\nruns:\n  using: composite\n  stepz: []\n  steps: []\n",
			[]string{"inner/action.yml:3:10 syntax-check/invalid-field-type", "inner/action.yml:6:3 syntax-check/unexpected-field"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			called, standalone := findingsOfALocalActionManifestThroughACallAndByItself(t, tc.manifest)
			if got := diagnosticPositionsRulesAndCodes(called); !slices.Equal(got, tc.want) {
				t.Errorf("workflow check: got %q, want %q", got, tc.want)
			}
			if got := diagnosticPositionsRulesAndCodes(standalone); !slices.Equal(got, tc.want) {
				t.Errorf("standalone check: got %q, want %q", got, tc.want)
			}
		})
	}
}
