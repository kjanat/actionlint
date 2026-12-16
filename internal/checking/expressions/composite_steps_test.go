package expressions

import (
	"slices"
	"testing"
)

func TestCompositeExpressionsCheckStepIDs(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, source string
		want         []string
	}{
		{
			"forward and missing",
			"outputs:\n  o: {description: d, value: '${{ steps.missing.outputs.x }}'}\nruns:\n  using: composite\n  steps:\n" +
				"    - shell: bash\n      run: echo ok\n      env: {X: '${{ steps.later.outcome }}'}\n" +
				"    - shell: bash\n      run: echo ok\n      id: later\n",
			[]string{"10:21 expression-reference/unknown-property", "4:35 expression-reference/unknown-property"},
		},
		{
			"earlier and any step in outputs",
			"outputs:\n  o: {description: d, value: '${{ steps.LATER.outputs.x }}${{ steps.first.outcome }}'}\nruns:\n  using: composite\n  steps:\n" +
				"    - shell: bash\n      run: echo ok\n      id: first\n" +
				"    - shell: bash\n      run: echo ok\n      env: {X: '${{ steps.First.outputs.x }}'}\n" +
				"    - shell: bash\n      run: echo ok\n      id: later\n",
			nil,
		},
		{
			"unparsed step",
			"outputs:\n  o: {description: d, value: '${{ steps.noshell.outputs.x }}'}\nruns:\n  using: composite\n  steps:\n" +
				"    - shell: bash\n      run: echo ok\n      env: {X: '${{ steps.noshell.outcome }}'}\n" +
				"    - run: echo ok\n      id: noshell\n" +
				"    - shell: bash\n      run: echo ok\n      env: {X: '${{ steps.noshell.outcome }}'}\n",
			[]string{"10:21 expression-reference/unknown-property"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got := compositeActionFindings(t, "name: probe\ndescription: probe\n"+test.source)
			slices.Sort(got)
			if !slices.Equal(got, test.want) {
				t.Fatalf("findings = %q, want %q", got, test.want)
			}
		})
	}
}
