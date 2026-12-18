package actions_test

import (
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/results"
)

func TestCompositeStepWithAnUnknownShellIsReportedAtTheShellValue(t *testing.T) {
	t.Parallel()
	const manifest = "name: inner\ndescription: test\nruns:\n  using: composite\n  steps:\n    - run: echo hi\n      shell: 42\n    - run: echo hi\n      shell: fish\n    - run: echo hi\n      shell: bash\n    - run: echo hi\n      shell: fish {0}\n"
	want := []string{"inner/action.yml:7:14 shell-name/", "inner/action.yml:9:14 shell-name/"}
	called, standalone := findingsOfALocalActionManifestThroughACallAndByItself(t, manifest)
	for route, findings := range map[string][]results.PublishedDiagnostic{"workflow check": called, "standalone check": standalone} {
		if got := diagnosticPositionsRulesAndCodes(findings); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", route, got, want)
		}
	}
}
