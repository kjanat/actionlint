package document

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func orderedFields(entry any) ([][2]string, error) {
	object, _ := entry.(map[string]any)
	var fields [][2]string
	for _, key := range []string{"name", "registry"} {
		if value, ok := object[key].(string); ok {
			fields = append(fields, [2]string{key, value})
		}
	}
	return fields, nil
}

func TestEditorSetListKeepsOtherBytes(t *testing.T) {
	t.Parallel()
	custom := map[string]any{"registry": "https://example.test/", "name": "custom"}
	for _, test := range []struct {
		path, source string
		entries      []any
		want         string
	}{
		{"x.toml", "# head\nitems = []\r\nother = 1 # kept\r\n", []any{"plain", custom}, "# head\nitems = [\"plain\", { name = \"custom\", registry = \"https://example.test/\" }]\r\nother = 1 # kept\r\n"},
		{"x.toml", "other = 1\n\n[[items]]\nname = 'old'\n", []any{custom}, "other = 1\n\n[[items]]\nname = \"custom\"\nregistry = \"https://example.test/\"\n"},
		{"x.yaml", "items: [old]\n# note\nother: 1 # kept\n", []any{"plain", custom}, "items: [plain, {name: custom, registry: 'https://example.test/'}]\n# note\nother: 1 # kept\n"},
		{"x.yaml", "# note\nother: 1 # kept\n", []any{"plain", custom}, "# note\nother: 1 # kept\nitems:\n    - plain\n    - name: custom\n      registry: https://example.test/\n"},
		{"x.yaml", "---\nitems:\n  - old\n\nother:\n    nested: 1\n", []any{"plain", custom}, "---\nitems:\n  - plain\n  - name: custom\n    registry: https://example.test/\n\nother:\n    nested: 1\n"},
		{"x.yaml", "items:\n- old\nother: 1\n", []any{"plain", custom}, "items:\n- plain\n- name: custom\n  registry: https://example.test/\nother: 1\n"},
		{"x.yaml", "items:\n   - old\n", []any{"plain"}, "items:\n   - plain\n"},
		{"x.yaml", "items:\n - old\n", []any{"plain"}, "items:\n    - plain\n"},
		{"x.yaml", "other:\n  nested: 1\n", []any{"plain", custom}, "other:\n  nested: 1\nitems:\n  - plain\n  - name: custom\n    registry: https://example.test/\n"},
		{"x.yaml", "other:\n  - nested\n", []any{"plain"}, "other:\n  - nested\nitems:\n  - plain\n"},
		{"x.jsonc", "{\n  // note\n  \"items\": [],\n  \"other\": 1,\n}\n", []any{"plain", custom}, "{\n  // note\n  \"items\": [\"plain\",{\"name\":\"custom\",\"registry\":\"https://example.test/\"}],\n  \"other\": 1,\n}\n"},
	} {
		editor, err := NewEditor(test.path, []byte(test.source))
		if err != nil {
			t.Fatal(err)
		}
		got, err := editor.SetList("items", test.entries, orderedFields)
		if err != nil {
			t.Fatalf("%s: %v", test.path, err)
		}
		if string(got) != test.want {
			t.Errorf("%s:\ngot  %q\nwant %q", test.path, got, test.want)
		}
	}
}

func TestEditorRewriteYAMLKeepsIndentation(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ source, want string }{
		{"old: true\nlint:\n  rules:\n    - a\n", "lint:\n  rules:\n    - a\nnew:\n  - b\n"},
		{"old: true\nnew:\n- x\n", "lint:\n  rules:\n  - a\nnew:\n- b\n"},
		{"old: true\n", "lint:\n    rules:\n        - a\nnew:\n    - b\n"},
	} {
		editor, err := NewEditor("x.yaml", []byte(test.source))
		if err != nil {
			t.Fatal(err)
		}
		value := map[string]any{"lint": map[string]any{"rules": []any{"a"}}, "new": []any{"b"}}
		got, err := editor.Rewrite(value, []string{"old", "new", "lint"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != test.want {
			t.Errorf("%q:\ngot  %q\nwant %q", test.source, got, test.want)
		}
	}
}

func TestEditorRewriteTOMLReplacesOnlyMembers(t *testing.T) {
	t.Parallel()
	source := "#:schema ./schema.json\nfiles = ['a'] # kept\n\n# old setting\nold = true\n"
	editor, err := NewEditor("x.toml", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	value := map[string]any{"files": []any{"a"}, "new": json.Number("1")}
	got, err := editor.Rewrite(value, []string{"old", "new"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	text := string(got)
	if !strings.HasPrefix(text, "#:schema ./schema.json\nfiles = ['a'] # kept\n") || strings.Count(text, "# old setting") != 1 || strings.Contains(text, "old = true") {
		t.Fatalf("unexpected rewrite:\n%s", text)
	}
	reparsed, err := ParseConfigDocument("x.toml", got)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(reparsed.Value(), value) {
		t.Fatalf("values %#v", reparsed.Value())
	}
}
