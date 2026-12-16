package actioncheck_test

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/rules/correctness/actioncheck"
	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/severity"
)

func TestActionInputAndOutputIdentifiers(t *testing.T) {
	t.Parallel()
	const source = `name: Probe
description: Audit
inputs:
  "has space": {description: test}
  3digits: {description: test}
  _result: {description: ok}
  release-id: {description: ok}
outputs:
  "has space": {description: test, value: ok}
  _result: {description: ok, value: ok}
  release-id: {description: ok, value: ok}
runs: {using: composite, steps: []}
`
	meta, err := actionmeta.ParseActionMetadata("action.yml", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	type want struct {
		code         string
		line, column int
		message      string
	}
	rule := func(kind, name string) string {
		return `invalid ` + kind + ` ID "` + name + `" in metadata of "Probe" action at "action.yml". ` + kind + ` ID must start with a letter or _ and contain only alphanumeric characters, -, or _`
	}
	expected := []want{
		{"invalid-input-id", 5, 3, rule("input", "3digits")},
		{"invalid-input-id", 4, 3, rule("input", "has space")},
		{"invalid-output-id", 9, 3, rule("output", "has space")},
	}
	caller := sourcetext.Position{Line: 6, Column: 15}
	for _, call := range []struct {
		name       string
		standalone bool
	}{{"standalone", true}, {"local call", false}} {
		findings := actioncheck.Standalone(meta, actionmeta.ReferencedFiles{})
		if !call.standalone {
			findings = actioncheck.Check(meta, &caller, actionmeta.ReferencedFiles{})
		}
		if len(findings) != len(expected) {
			t.Fatalf("%s: want %d findings, got %+v", call.name, len(expected), findings)
		}
		for i, w := range expected {
			f := findings[i]
			line, column := w.line, w.column
			if !call.standalone {
				line, column = caller.Line, caller.Column
			}
			if f.Rule != "id" || f.Code != w.code || f.Severity != severity.Warning || f.Start.Line != line || f.Start.Column != column || f.Message != w.message {
				t.Fatalf("%s: want %+v at %d:%d, got %+v", call.name, w, line, column, f)
			}
		}
	}
}
