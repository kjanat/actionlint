package parser

import (
	"strings"
	"testing"
)

func TestKeyEditsAvoidCollisions(t *testing.T) {
	t.Parallel()
	for _, keys := range []string{
		"working-dir: /tmp, working-directory: /opt",
		"working-director: /opt, working-dir: /tmp",
		"working-dir: /tmp, working-dir: /opt",
	} {
		_, errs := ParseWorkflow([]byte("on: push\njobs:\n  demo:\n    runs-on: ubuntu-latest\n    steps:\n      - {run: pwd, " + keys + "}\n"))
		suggested := false
		for _, e := range errs {
			suggested = suggested || strings.Contains(e.Message, `did you mean "working-directory"?`)
			if e.Replacement != nil {
				t.Fatalf("%s: conflicting edit %+v", keys, e.Replacement)
			}
		}
		if !suggested {
			t.Fatalf("%s: missing spelling hint", keys)
		}
	}
}

func TestMisspelledStepKindKeyHint(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ keys, hint string }{
		{"rnu: pwd", `unexpected key "rnu" for "step" section. did you mean "run"?`},
		{"rnu: pwd, usse: actions/checkout@v6", ""},
		{"script: pwd", ""},
	} {
		_, errs := ParseWorkflow([]byte("on: push\njobs:\n  demo:\n    runs-on: ubuntu-latest\n    steps:\n      - {" + tc.keys + "}\n"))
		var hints []*SyntaxError
		for _, e := range errs {
			if e.Code == CodeUnknownKey {
				hints = append(hints, e)
			}
		}
		if tc.hint == "" {
			if len(hints) != 0 {
				t.Fatalf("%s: unexpected hints %+v", tc.keys, hints)
			}
			continue
		}
		if len(hints) != 1 || hints[0].Message != tc.hint || hints[0].Replacement == nil || hints[0].Replacement.Text != "run" ||
			hints[0].Replacement.Start.Line != 6 || hints[0].Replacement.Start.Column != 10 || hints[0].Replacement.End.Column != 13 {
			t.Fatalf("%s: hints %+v", tc.keys, hints)
		}
	}
}
