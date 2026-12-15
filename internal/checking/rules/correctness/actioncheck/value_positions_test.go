package actioncheck_test

import (
	"fmt"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking/rules/correctness/actioncheck"
	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/severity"
)

func TestActionManifestFindingsPointAtTheDefectiveValue(t *testing.T) {
	t.Parallel()
	const compositeSteps = "name: example\ndescription: example\nruns:\n  using: composite\n  steps:\n"
	for _, tc := range []struct {
		name, source string
		want         []string
	}{
		{"unknown runtime", "name: example\ndescription: example\nruns:\n  using: python3\n", []string{"4:10 action-runtime/runtime-unsupported"}},
		{"unknown branding icon", "name: example\ndescription: example\nbranding:\n  icon: bad-icon\nruns: {using: composite, steps: []}\n", []string{"4:9 action-branding/invalid-branding-icon"}},
		{"unknown branding color", "name: example\ndescription: example\nbranding:\n  color: pink\nruns: {using: composite, steps: []}\n", []string{"4:10 action-branding/invalid-branding-color warning"}},
		{"empty uses", compositeSteps + "    - uses: ''\n", []string{"6:13 invalid-action-reference/invalid-reference"}},
		{"uses with a workflow file", compositeSteps + "    - uses: octo/repo/.github/workflows/reuse.yml@v1\n", []string{"6:13 workflow-call/reusable-workflow"}},
		{"uses with a sequence", compositeSteps + "    - uses: [octo/repo@v1]\n", []string{"6:13 syntax-check/invalid-field-type"}},
		{"run with a sequence", compositeSteps + "    - run: [echo]\n      shell: bash\n", []string{"6:12 syntax-check/invalid-field-type"}},
		{"shell with a sequence", compositeSteps + "    - run: echo\n      shell: [bash]\n", []string{"7:14 syntax-check/invalid-field-type"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			meta, err := actionmeta.ParseActionMetadata("action.yml", []byte(tc.source))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, finding := range actioncheck.Standalone(meta, actionmeta.ReferencedFiles{}) {
				line := fmt.Sprintf("%d:%d %s/%s", finding.Start.Line, finding.Start.Column, finding.Rule, finding.Code)
				if finding.Severity == severity.Warning {
					line += " warning"
				}
				got = append(got, line)
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("findings = %q, want %q", got, tc.want)
			}
		})
	}
}
