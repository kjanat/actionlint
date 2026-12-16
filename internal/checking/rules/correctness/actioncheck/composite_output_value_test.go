package actioncheck_test

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/rules/correctness/actioncheck"
	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/severity"
	"actionlint.kjanat.dev/v2/internal/results/finding"
)

func TestCompositeOutputRequiresValue(t *testing.T) {
	t.Parallel()
	const message = `"value" is required in output "probe" because "Probe" is a composite action. the action is defined at "."`
	caller := sourcetext.Position{Line: 9, Column: 15}
	for _, tc := range []struct {
		name, outputs, runs string
		standalone          *sourcetext.Position
	}{
		{"composite without value", "{probe: {description: test}}", "{using: composite, steps: []}", &sourcetext.Position{Line: 3, Column: 11}},
		{"composite with empty mapping", "\n  probe: {}\n", "{using: composite, steps: []}", &sourcetext.Position{Line: 4, Column: 3}},
		{"composite with value", "{probe: {description: test, value: ok}}", "{using: composite, steps: []}", nil},
		{"composite with value in another case", "{probe: {VALUE: ok}}", "{using: composite, steps: []}", nil},
		{"composite with scalar output", "{probe: test}", "{using: composite, steps: []}", nil},
		{"composite without outputs", "{}", "{using: composite, steps: []}", nil},
		{"JavaScript without value", "{probe: {description: test}}", "{using: node24, main: main.js}", nil},
		{"Docker without value", "{probe: {description: test}}", "{using: docker, image: docker://alpine}", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := "name: Probe\ndescription: Audit\noutputs: " + tc.outputs + "\nruns: " + tc.runs + "\n"
			meta, err := actionmeta.ParseActionMetadata("action.yml", []byte(source))
			if err != nil {
				t.Fatal(err)
			}
			for _, call := range []struct {
				name     string
				findings []*finding.Finding
				want     sourcetext.Position
			}{
				{"standalone", actioncheck.Standalone(meta, actionmeta.ReferencedFiles{}), sourcetext.ZeroIfNil(tc.standalone)},
				{"local call", actioncheck.Check(meta, &caller, actionmeta.ReferencedFiles{}), caller},
			} {
				if tc.standalone == nil {
					for _, f := range call.findings {
						if f.Code == "missing-field" {
							t.Fatalf("%s: want no missing-field finding, got %+v", call.name, f)
						}
					}
					continue
				}
				if len(call.findings) != 1 {
					t.Fatalf("%s: want one finding, got %+v", call.name, call.findings)
				}
				f := call.findings[0]
				if f.Rule != "syntax-check" || f.Code != "missing-field" || f.Severity != severity.Warning || f.Start.Line != call.want.Line || f.Start.Column != call.want.Column || f.Message != message {
					t.Fatalf("%s: want %s at %+v, got %+v", call.name, message, call.want, f)
				}
			}
		})
	}
}

func TestCompositeOutputValueCheckReadsTheFirstDuplicateOutputsKey(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, first, second string
		want                bool
	}{
		{"first mapping lacks the value", "{probe: {description: test}}", "{probe: {value: ok}}", true},
		{"first mapping has the value", "{probe: {value: ok}}", "{probe: {description: test}}", false},
	} {
		source := "name: Probe\ndescription: Audit\noutputs: " + tc.first + "\noutputs: " + tc.second + "\nruns: {using: composite, steps: []}\n"
		meta, _ := actionmeta.ParseActionMetadata("action.yml", []byte(source))
		if meta == nil {
			t.Fatalf("%s: no metadata for a document with a duplicate key", tc.name)
		}
		found := false
		for _, f := range actioncheck.Standalone(meta, actionmeta.ReferencedFiles{}) {
			found = found || f.Code == "missing-field"
		}
		if found != tc.want {
			t.Errorf("%s: missing-field finding = %t, want %t", tc.name, found, tc.want)
		}
	}
}

func TestCompositeOutputValueCheckWithoutSourceTree(t *testing.T) {
	t.Parallel()
	meta := &actionmeta.Metadata{Name: "Probe", Description: "Audit", Runs: actionmeta.Runs{Using: "composite", Steps: []*actionmeta.CompositeStep{}}}
	if findings := actioncheck.Check(meta, &sourcetext.Position{Line: 1, Column: 1}, actionmeta.ReferencedFiles{}); len(findings) != 0 {
		t.Fatalf("want no findings, got %+v", findings)
	}
}
