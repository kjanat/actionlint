package actionmeta

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/languages/yaml/codec"
)

func TestFirstMappingEntryNamed(t *testing.T) {
	t.Parallel()
	root, err := codec.ParseYAML([]byte("Outputs: first\noutputs: second\nruns: {using: composite}\nitems: [a]\n"))
	if err != nil {
		t.Fatal(err)
	}
	document := root.Content[0]
	for _, tc := range []struct {
		name, key, wantKey, wantValue string
	}{
		{"first of two keys that differ in case", "outputs", "Outputs", "first"},
		{"single key", "RUNS", "runs", ""},
		{"absent key", "inputs", "", ""},
	} {
		key, value := FirstMappingEntryNamed(document, tc.key)
		if tc.wantKey == "" {
			if key != nil || value != nil {
				t.Errorf("%s: got key %v and value %v, want none", tc.name, key, value)
			}
			continue
		}
		if key == nil || key.Value != tc.wantKey || value == nil || value.Value != tc.wantValue {
			t.Errorf("%s: got key %+v and value %+v, want key %q and value %q", tc.name, key, value, tc.wantKey, tc.wantValue)
		}
	}
	_, items := FirstMappingEntryNamed(document, "items")
	if key, value := FirstMappingEntryNamed(items, "a"); key != nil || value != nil {
		t.Errorf("sequence: got key %v and value %v, want none", key, value)
	}
	if key, value := FirstMappingEntryNamed(nil, "a"); key != nil || value != nil {
		t.Errorf("nil mapping: got key %v and value %v, want none", key, value)
	}
}
