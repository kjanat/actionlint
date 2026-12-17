package actions_test

import (
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/results"
)

func TestLocalActionManifestExtraKeyIsAWarningAtTheKey(t *testing.T) {
	t.Parallel()
	const manifest = "name: inner\ndescription: test\nmaintainer: me\ninputs:\n  token:\n    foo: bar\nbranding:\n  shape: round\nruns:\n  using: composite\n  steps: []\n"
	want := []string{
		"inner/action.yml:3:1 syntax-check/extra-key",
		"inner/action.yml:6:5 syntax-check/extra-key",
		"inner/action.yml:8:3 syntax-check/extra-key",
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

func TestLocalActionManifestExpressionKeyGetsNoExtraKeyFinding(t *testing.T) {
	t.Parallel()
	const manifest = "name: inner\ndescription: test\n${{ github.job }}: hello\nruns:\n  using: composite\n  steps: []\n"
	want := []string{"inner/action.yml:3:1 syntax-check/expression-forbidden"}
	called, standalone := findingsOfALocalActionManifestThroughACallAndByItself(t, manifest)
	for route, findings := range map[string][]results.PublishedDiagnostic{"workflow check": called, "standalone check": standalone} {
		if got := diagnosticPositionsRulesAndCodes(findings); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", route, got, want)
		}
	}
}
