package actions_test

import (
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/results"
)

func TestLocalActionInputRequiredThatIsNoBooleanIsAWarningAtTheValue(t *testing.T) {
	t.Parallel()
	const manifest = "name: inner\ndescription: test\ninputs:\n  first:\n    required: no\n  second:\n    required: off\n  third:\n    required: false\n  fourth:\n    required: \"true\"\n  fifth:\n    required: 1\n  sixth:\n    required: {a: b}\n  seventh:\n    required: [a]\nruns:\n  using: composite\n  steps: []\n"
	want := []string{
		"inner/action.yml:5:15 syntax-check/non-boolean-required", "inner/action.yml:7:15 syntax-check/non-boolean-required",
		"inner/action.yml:11:15 syntax-check/non-boolean-required", "inner/action.yml:13:15 syntax-check/non-boolean-required",
		"inner/action.yml:15:15 syntax-check/non-boolean-required", "inner/action.yml:17:15 syntax-check/non-boolean-required",
	}
	called, standalone := findingsOfALocalActionManifestThroughACallAndByItself(t, manifest)
	for route, findings := range map[string][]results.PublishedDiagnostic{"workflow check": called, "standalone check": standalone} {
		if got := diagnosticPositionsRulesAndCodes(findings); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", route, got, want)
		}
		for _, finding := range findings {
			if finding.Severity != "warning" {
				t.Errorf("%s: %s:%d:%d has severity %q, want warning", route, finding.Path, finding.Start.Line, finding.Start.Column, finding.Severity)
			}
		}
	}
}
