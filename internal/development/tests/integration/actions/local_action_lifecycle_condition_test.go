package actions_test

import (
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/results"
)

func TestLocalActionConditionWithoutItsScriptIsAWarningAtTheCondition(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, manifest string
		want           []string
	}{
		{
			"JavaScript action",
			"name: inner\ndescription: test\nruns:\n  using: node24\n  main: index.js\n  pre-if: always()\n  post-if: always()\n",
			[]string{"inner/action.yml:6:11 action-lifecycle-condition/pre-if-without-pre", "inner/action.yml:7:12 action-lifecycle-condition/post-if-without-post"},
		},
		{
			"Docker action",
			"name: inner\ndescription: test\nruns:\n  using: docker\n  image: docker://alpine:3\n  pre-if: always()\n  post-if: always()\n",
			[]string{"inner/action.yml:6:11 action-lifecycle-condition/pre-if-without-pre", "inner/action.yml:7:12 action-lifecycle-condition/post-if-without-post"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			called, standalone := findingsOfALocalActionManifestThroughACallAndByItself(t, tc.manifest, "inner/index.js")
			for route, findings := range map[string][]results.PublishedDiagnostic{"workflow check": called, "standalone check": standalone} {
				if got := diagnosticPositionsRulesAndCodes(findings); !slices.Equal(got, tc.want) {
					t.Errorf("%s: got %q, want %q", route, got, tc.want)
				}
				for _, finding := range findings {
					if finding.Severity != "warning" {
						t.Errorf("%s: %s:%d:%d has severity %q, want warning", route, finding.Path, finding.Start.Line, finding.Start.Column, finding.Severity)
					}
				}
			}
		})
	}
}

func TestLocalActionConstantConditionWithoutItsScriptGetsBothFindings(t *testing.T) {
	t.Parallel()
	want := []string{"inner/action.yml:6:11 action-lifecycle-condition/pre-if-without-pre", "inner/action.yml:6:11 if-cond/constant-condition"}
	called, standalone := findingsOfALocalActionManifestThroughACallAndByItself(t, "name: inner\ndescription: test\nruns:\n  using: node24\n  main: index.js\n  pre-if: true\n", "inner/index.js")
	for route, findings := range map[string][]results.PublishedDiagnostic{"workflow check": called, "standalone check": standalone} {
		got := diagnosticPositionsRulesAndCodes(findings)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", route, got, want)
		}
	}
}
