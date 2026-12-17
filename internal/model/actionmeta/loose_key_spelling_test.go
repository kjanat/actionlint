package actionmeta

import (
	"fmt"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/languages/yaml/codec"
)

func TestValidationAdvisesMisspelledLooseKeys(t *testing.T) {
	t.Parallel()
	type advice struct {
		message string
		edit    *sourcetext.Replacement
	}
	rename := func(line, column int, from, to string) *sourcetext.Replacement {
		return &sourcetext.Replacement{Start: sourcetext.Position{Line: line, Column: column}, End: sourcetext.Position{Line: line, Column: column + len(from)}, Text: to}
	}
	for _, tc := range []struct {
		name, source string
		want         []advice
	}{
		{"top-level keys", "name: Probe\ndescription: Metadata audit\noutputz: []\ninput: []\nruns:\n  using: composite\n  steps:\n    - shell: bash\n      run: echo ok\n", []advice{
			{`GitHub ignores key "outputz" in action metadata. did you mean "outputs"?`, rename(3, 1, "outputz", "outputs")},
			{`GitHub ignores key "input" in action metadata. did you mean "inputs"?`, rename(4, 1, "input", "inputs")},
		}},
		{"input descriptor keys", "name: Probe\ndescription: Audit\ninputs: {probe: {descriptin: test, requird: true, defaut: go, deprecationMesage: old}}\nruns: {using: composite, steps: []}\n", []advice{
			{`GitHub ignores key "descriptin" at "inputs.probe" in action metadata. did you mean "description"?`, rename(3, 18, "descriptin", "description")},
			{`GitHub ignores key "requird" at "inputs.probe" in action metadata. did you mean "required"?`, rename(3, 36, "requird", "required")},
			{`GitHub ignores key "defaut" at "inputs.probe" in action metadata. did you mean "default"?`, rename(3, 51, "defaut", "default")},
			{`GitHub ignores key "deprecationMesage" at "inputs.probe" in action metadata. did you mean "deprecationMessage"?`, rename(3, 63, "deprecationMesage", "deprecationMessage")},
		}},
		{"two keys for one documented key", "name: Probe\ndescription: Audit\ninput: []\ninputz: []\nruns: {using: composite, steps: []}\n", []advice{
			{`GitHub ignores key "input" in action metadata. did you mean "inputs"?`, nil},
			{`GitHub ignores key "inputz" in action metadata. did you mean "inputs"?`, nil},
		}},
		{"documented key present", "name: Probe\ndescription: Audit\ninputs: {}\ninput: []\nauthor: me\nauthors: [me]\nruns: {using: composite, steps: []}\n", nil},
		{"case-insensitive documented key present", "name: Probe\ndescription: Audit\ninputs: {probe: {Description: test, descriptin: test, DeprecationMessage: old}}\nruns: {using: composite, steps: []}\n", nil},
		{"extension keys", "name: Probe\ndescription: Audit\nx-owner: team\nmaintainers: [me]\ninputs: {probe: {description: test, x-internal: true, type: string}}\nruns: {using: composite, steps: []}\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			meta, err := ParseActionMetadata("action.yml", []byte(tc.source))
			if err != nil {
				t.Fatal(err)
			}
			validation := Validate(meta)
			if len(validation.Problems) != 0 {
				t.Fatalf("loose keys produced schema problems: %+v", validation.Problems)
			}
			var got []advice
			for _, problem := range validation.Advisories {
				if problem.Code == CodeMisspelledActionMetadataKey {
					got = append(got, advice{problem.Message, problem.Replacement})
				}
			}
			if !slices.EqualFunc(got, tc.want, func(a, b advice) bool {
				return a.message == b.message && (a.edit == nil) == (b.edit == nil) && (a.edit == nil || *a.edit == *b.edit)
			}) {
				t.Fatalf("advisories = %+v, want %+v", got, tc.want)
			}
			if _, valid := InspectDefinition([]byte(tc.source)).Definition(); !valid {
				t.Fatal("a misspelled loose key invalidated the definition")
			}
		})
	}
}

func TestEvaluatedKeysHaveNoEditablePosition(t *testing.T) {
	t.Parallel()
	key := &codec.Node{Line: 3, Column: 5}
	if got := editableKeyPosition(key, true); got != (sourcetext.Position{}) {
		t.Fatalf("evaluated key position = %+v", got)
	}
	if got := editableKeyPosition(key, false); got != (sourcetext.Position{Line: 3, Column: 5}) {
		t.Fatalf("source key position = %+v", got)
	}
}

func TestValidationAdvisesExtraKeysOfTheRootAnInputAndBranding(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source string
		want         []string
	}{
		{"extra keys", "name: Probe\ndescription: Audit\nx-owner: team\ninputs:\n  probe:\n    description: test\n    type: string\nbranding:\n  icon: activity\n  shape: round\nruns: {using: composite, steps: []}\n", []string{
			`3:1: extra-key: GitHub ignores key "x-owner" in action metadata`,
			`7:5: extra-key: GitHub ignores key "type" at "inputs.probe" in action metadata`,
			`10:3: extra-key: GitHub ignores key "shape" at "branding" in action metadata`,
		}},
		{"documented keys in another case", "Name: Probe\nAuthor: me\nDescription: Audit\ninputs:\n  probe:\n    Required: true\n    DeprecationMessage: old\nBranding:\n  Icon: activity\n  COLOR: blue\nruns: {using: composite, steps: []}\n", nil},
		{"misspelled key keeps its own advisory", "name: Probe\ndescription: Audit\noutputz: {}\nruns: {using: composite, steps: []}\n", []string{
			`3:1: misspelled-action-metadata-key: GitHub ignores key "outputz" in action metadata. did you mean "outputs"?`,
		}},
		{"branding without a value", "name: Probe\ndescription: Audit\nbranding:\nruns: {using: composite, steps: []}\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			meta, err := ParseActionMetadata("action.yml", []byte(tc.source))
			if err != nil {
				t.Fatal(err)
			}
			validation := Validate(meta)
			if len(validation.Problems) != 0 {
				t.Fatalf("extra keys produced schema problems: %+v", validation.Problems)
			}
			var got []string
			for _, advisory := range validation.Advisories {
				got = append(got, fmt.Sprintf("%d:%d: %s: %s", advisory.Start.Line, advisory.Start.Column, advisory.Code, advisory.Message))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("advisories differ\n got: %q\nwant: %q", got, tc.want)
			}
		})
	}
}

func TestValidationAdvisesAValueThatIsNoBooleanAtRequiredAndReadsTheInputAsOptional(t *testing.T) {
	t.Parallel()
	const atRequired = ` at "inputs.probe.required" in action metadata`
	for _, tc := range []struct {
		name, required string
		wantRequired   bool
		want           []string
	}{
		{"yes", "yes", false, []string{`4:15: non-boolean-required: GitHub reads "yes" as a string` + atRequired + `, and a boolean is expected. write true or false`}},
		{"off", "off", false, []string{`4:15: non-boolean-required: GitHub reads "off" as a string` + atRequired + `, and a boolean is expected. write true or false`}},
		{"quoted true", `"true"`, false, []string{`4:15: non-boolean-required: GitHub reads "true" as a string` + atRequired + `, and a boolean is expected. write true or false`}},
		{"number", "1", false, []string{`4:15: non-boolean-required: the value` + atRequired + ` is a number, and a boolean is expected. write true or false`}},
		{"mapping", "{a: b}", false, []string{`4:15: non-boolean-required: the value` + atRequired + ` is a mapping, and a boolean is expected. write true or false`}},
		{"sequence", "[a]", false, []string{`4:15: non-boolean-required: the value` + atRequired + ` is a sequence, and a boolean is expected. write true or false`}},
		{"true", "true", true, nil},
		{"FALSE", "FALSE", false, nil},
		{"no value", "", false, []string{`4:14: non-boolean-required: the value` + atRequired + ` is null, and a boolean is expected. write true or false`}},
		{"tilde", "~", false, []string{`4:15: non-boolean-required: the value` + atRequired + ` is null, and a boolean is expected. write true or false`}},
		{"null", "null", false, []string{`4:15: non-boolean-required: the value` + atRequired + ` is null, and a boolean is expected. write true or false`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			meta, err := ParseActionMetadata("action.yml", []byte("name: Probe\ninputs:\n  probe:\n    required: "+tc.required+"\nruns: {using: composite, steps: []}\n"))
			if err != nil {
				t.Fatal(err)
			}
			if input, declared := meta.Inputs["probe"]; !declared || input.Required != tc.wantRequired {
				t.Fatalf("input: %+v, declared %t, want required %t", input, declared, tc.wantRequired)
			}
			validation := Validate(meta)
			if len(validation.Problems) != 0 {
				t.Fatalf("required value produced schema problems: %+v", validation.Problems)
			}
			var got []string
			for _, advisory := range validation.Advisories {
				got = append(got, fmt.Sprintf("%d:%d: %s: %s", advisory.Start.Line, advisory.Start.Column, advisory.Code, advisory.Message))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("advisories differ\n got: %q\nwant: %q", got, tc.want)
			}
		})
	}
}
