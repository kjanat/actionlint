package parsing

import (
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
)

func TestActionBodyDeclaredInputsRequireDecodedInputSection(t *testing.T) {
	t.Parallel()
	const steps = "runs:\n  using: composite\n  steps:\n    - shell: bash\n      run: echo ok\n"
	for _, test := range []struct {
		name, manifest string
		names          []string
		known, decoded bool
	}{
		{"declared", "inputs:\n  Known: {description: d}\n  other:\n", []string{"Known", "other"}, true, true},
		{"absent", "", []string{}, true, true},
		{"other section rejected", "inputs:\n  Known: {description: d}\nbranding: [blue]\n", []string{"Known"}, true, false},
		{"input section rejected", "inputs: [Known]\n", nil, false, false},
		{"input definition rejected", "inputs:\n  Known: [d]\n", nil, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			content := []byte("name: test\ndescription: test\n" + test.manifest + steps)
			document, err := newCapturedSnapshots(t, sourceFixtureBase(t)).Document("action.yml", content, Action("action.yml", content))
			if err != nil {
				t.Fatal(err)
			}
			metadata, decodeErr := actionmeta.ParseActionMetadata("action.yml", content)
			if (decodeErr == nil) != test.decoded {
				t.Fatalf("decode error = %v, want decoded %t", decodeErr, test.decoded)
			}
			recovered, err := newCapturedSnapshots(t, sourceFixtureBase(t)).Action("action.yml", metadata)
			if err != nil {
				t.Fatal(err)
			}
			for path, snapshot := range map[string]SourceSnapshot{"document": document, "recovered": recovered} {
				body, present := snapshot.ActionView()
				if !present {
					t.Fatalf("%s: action body absent", path)
				}
				names, known := body.DeclaredInputs()
				if known != test.known || !slices.Equal(names, test.names) {
					t.Fatalf("%s: declared inputs = %q, %t; want %q, %t", path, names, known, test.names, test.known)
				}
			}
		})
	}
}
