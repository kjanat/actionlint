package parser

import "testing"

// GitHub rejects the job outputs and reusable workflow input insertions in
// https://github.com/kjanat/beepboop/actions/runs/50415929910 and
// https://github.com/kjanat/beepboop/actions/runs/50417665501 (issue #743).
func TestJobMappingInsertionContext(t *testing.T) {
	t.Parallel()
	const job = "on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n"
	const call = "on: push\npermissions: {}\njobs:\n  test:\n    uses: ./.github/workflows/callee.yml\n"
	const steps = "    steps:\n      - run: echo ok\n"
	for _, tc := range []struct {
		name, source string
		want         []string
	}{
		{"job output insertion", job + "    outputs:\n      ${{ insert }}: ${{ fromJSON('{}') }}\n" + steps, []string{`7:7: a template expression is not allowed in an "outputs" mapping key`}},
		{"job output insertion next to an explicit output", job + "    outputs:\n      name: ok\n      ${{insert}}: ${{ fromJSON('{}') }}\n" + steps, []string{`8:7: a template expression is not allowed in an "outputs" mapping key`}},
		{"reusable workflow input insertion", call + "    with:\n      ${{ insert }}: ${{ fromJSON('{}') }}\n", []string{`7:7: a template expression is not allowed in a "with" mapping key of a reusable workflow call`}},
		{"reusable workflow input insertion next to an explicit input", call + "    with:\n      name: ok\n      ${{insert}}: ${{ fromJSON('{}') }}\n", []string{`8:7: a template expression is not allowed in a "with" mapping key of a reusable workflow call`}},
		{"explicit output", job + "    outputs:\n      name: ${{ github.sha }}\n" + steps, nil},
		{"explicit reusable workflow input", call + "    with:\n      name: ${{ github.sha }}\n", nil},
		{"step env insertion", job + "    steps:\n      - run: echo ok\n        env:\n          ${{ insert }}: ${{ fromJSON('{\"NAME\":\"ok\"}') }}\n", nil},
		{"step with insertion", job + "    steps:\n      - uses: actions/checkout@v6\n        with:\n          ${{ insert }}: ${{ fromJSON('{\"ref\":\"main\"}') }}\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			requireWorkflowSyntaxFindings(t, tc.source, tc.want...)
		})
	}
}
