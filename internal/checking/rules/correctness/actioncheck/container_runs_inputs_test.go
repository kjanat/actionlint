package actioncheck_test

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/rules/correctness/actioncheck"
	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
)

func TestContainerRunsReportUndeclaredInputs(t *testing.T) {
	t.Parallel()
	const header = "name: probe\ndescription: probe\ninputs: {known: {description: test}}\nruns:\n  using: docker\n  image: docker://alpine\n"
	type want struct {
		line, column int
		message      string
	}
	for _, tc := range []struct {
		name, runs string
		want       []want
	}{
		{"argument", "  args:\n    - ${{ inputs.__unknown_probe }}\n", []want{{8, 18, `property "__unknown_probe" is not defined in inputs at "runs.args[0]" in action metadata`}}},
		{"environment value", "  env:\n    KEY: ${{ inputs.__unknown_probe }}\n", []want{{8, 21, `property "__unknown_probe" is not defined in inputs at "runs.env.KEY" in action metadata`}}},
		{"environment key", "  env:\n    ${{ inputs.__unknown_probe }}: value\n", []want{{8, 16, `property "__unknown_probe" is not defined in inputs at "runs.env" in action metadata`}}},
		{"suggestion", "  args:\n    - ${{ inputs.knwon }}\n", []want{{8, 18, `property "knwon" is not defined in inputs; did you mean "known"? at "runs.args[0]" in action metadata`}}},
		{"declared input", "  args:\n    - ${{ inputs.known }}\n  env:\n    ${{ inputs.known }}: ${{ inputs.known }}\n", nil},
		{"declared input in another case", "  args:\n    - ${{ inputs.KNOWN }}\n", nil},
		{"container command inputs", "  args:\n    - ${{ inputs.args }}\n    - ${{ inputs.entrypoint }}\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			meta, err := actionmeta.ParseActionMetadata("action.yml", []byte(header+tc.runs))
			if err != nil {
				t.Fatal(err)
			}
			for _, call := range []struct {
				name   string
				caller *sourcetext.Position
			}{
				{"standalone", nil},
				{"local call", &sourcetext.Position{Line: 3, Column: 9}},
			} {
				findings := actioncheck.Standalone(meta, actionmeta.ReferencedFiles{})
				if call.caller != nil {
					findings = actioncheck.Check(meta, call.caller, actionmeta.ReferencedFiles{})
				}
				if len(findings) != len(tc.want) {
					t.Fatalf("%s: want %d findings, got %+v", call.name, len(tc.want), findings)
				}
				for i, w := range tc.want {
					f := findings[i]
					if f.Rule != "expression-reference" || f.Code != "unknown-property" || f.Start.Line != w.line || f.Start.Column != w.column || f.Message != w.message {
						t.Fatalf("%s: want %+v, got %+v", call.name, w, f)
					}
				}
			}
		})
	}
}
