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
		{"x.yaml", "items:\n - old\n", []any{"plain"}, "items:\n - plain\n"},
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

func TestEditorSetListPreservesMultilineLayoutAndComments(t *testing.T) {
	t.Parallel()
	shellcheck := "github.com/kjanat/actionlint-plugin-shellcheck@v0.3.1"
	shellcheckUpdated := "github.com/kjanat/actionlint-plugin-shellcheck@v0.4.0"
	ruff := "github.com/kjanat/actionlint-plugin-ruff@v0.2.0"
	shellcheckUnversioned := "github.com/kjanat/actionlint-plugin-shellcheck"
	python := "github.com/kjanat/actionlint-plugin-python@v1.0.0"

	for _, test := range []struct {
		name, path, source string
		entries            []any
		want               string
	}{
		{
			name:   "toml remove keeps comment and trailing comma",
			path:   "actionlint.toml",
			source: "plugins = [\n  # shellcheck first\n  \"" + shellcheck + "\",\n  \"" + ruff + "\",\n]\n",
			entries: []any{
				shellcheck,
			},
			want: "plugins = [\n  # shellcheck first\n  \"" + shellcheck + "\",\n]\n",
		},
		{
			name:   "toml update keeps comment and adds appended entry cleanly",
			path:   "actionlint.toml",
			source: "plugins = [\n  # shellcheck first\n  \"" + shellcheck + "\",\n]\n",
			entries: []any{
				shellcheckUpdated,
				ruff,
			},
			want: "plugins = [\n  # shellcheck first\n  \"" + shellcheckUpdated + "\",\n  \"" + ruff + "\",\n]\n",
		},
		{
			name:   "jsonc remove keeps comment and multiline layout",
			path:   "actionlint.jsonc",
			source: "{\n  \"plugins\": [\n    // shellcheck first\n    \"" + shellcheck + "\",\n    \"" + ruff + "\"\n  ]\n}\n",
			entries: []any{
				shellcheck,
			},
			want: "{\n  \"plugins\": [\n    // shellcheck first\n    \"" + shellcheck + "\"\n  ]\n}\n",
		},
		{
			name:   "jsonc trailing comma and append preserves style",
			path:   "actionlint.jsonc",
			source: "{\n  \"plugins\": [\n    // shellcheck first\n    \"" + shellcheck + "\",\n  ],\n}\n",
			entries: []any{
				shellcheck,
				ruff,
			},
			want: "{\n  \"plugins\": [\n    // shellcheck first\n    \"" + shellcheck + "\",\n    \"" + ruff + "\",\n  ],\n}\n",
		},
		{
			name:    "jsonc remove keeps comment between kept value and its comma",
			path:    "actionlint.jsonc",
			source:  "{\n  \"plugins\": [\n    \"" + shellcheck + "\" /* keep */,\n    \"" + ruff + "\"\n  ]\n}\n",
			entries: []any{shellcheck},
			want:    "{\n  \"plugins\": [\n    \"" + shellcheck + "\" /* keep */\n  ]\n}\n",
		},
		{
			name:    "toml remove keeps comment between kept value and its comma",
			path:    "actionlint.toml",
			source:  "plugins = [\n  \"" + shellcheck + "\" # keep\n  ,\n  \"" + ruff + "\",\n]\n",
			entries: []any{shellcheck},
			want:    "plugins = [\n  \"" + shellcheck + "\" # keep\n  ,\n]\n",
		},
		{
			name:    "toml remove keeps end-of-line comment of kept entry",
			path:    "actionlint.toml",
			source:  "plugins = [\n  \"" + shellcheck + "\", # keep shellcheck\n  \"" + ruff + "\",\n]\n",
			entries: []any{shellcheck},
			want:    "plugins = [\n  \"" + shellcheck + "\", # keep shellcheck\n]\n",
		},
		{
			name:    "jsonc remove keeps end-of-line comment of kept entry",
			path:    "actionlint.jsonc",
			source:  "{\n  \"plugins\": [\n    \"" + shellcheck + "\", // keep shellcheck\n    \"" + ruff + "\"\n  ]\n}\n",
			entries: []any{shellcheck},
			want:    "{\n  \"plugins\": [\n    \"" + shellcheck + "\" // keep shellcheck\n  ]\n}\n",
		},
		{
			name:    "jsonc remove drops end-of-line comment of removed last entry",
			path:    "actionlint.jsonc",
			source:  "{\n  \"plugins\": [\n    \"" + shellcheck + "\",\n    \"" + ruff + "\" // about ruff\n  ]\n}\n",
			entries: []any{shellcheck},
			want:    "{\n  \"plugins\": [\n    \"" + shellcheck + "\"\n  ]\n}\n",
		},
		{
			name:    "jsonc append keeps end-of-line comment with the former last entry",
			path:    "actionlint.jsonc",
			source:  "{\n  \"plugins\": [\n    \"" + shellcheck + "\",\n    \"" + ruff + "\" // about ruff\n  ]\n}\n",
			entries: []any{shellcheck, ruff, python},
			want:    "{\n  \"plugins\": [\n    \"" + shellcheck + "\",\n    \"" + ruff + "\", // about ruff\n    \"" + python + "\"\n  ]\n}\n",
		},
		{
			name:    "toml remove starts the next kept entry on its own line after an end-of-line comment",
			path:    "actionlint.toml",
			source:  "plugins = [\n  \"" + shellcheck + "\", # keep shellcheck\n  \"" + ruff + "\", \"" + python + "\",\n]\n",
			entries: []any{shellcheck, python},
			want:    "plugins = [\n  \"" + shellcheck + "\", # keep shellcheck\n  \"" + python + "\",\n]\n",
		},
		{
			name:    "jsonc remove keeps block comment after the comma of kept entry",
			path:    "actionlint.jsonc",
			source:  "{\n  \"plugins\": [\n    \"" + shellcheck + "\", /* keep shellcheck */\n    \"" + ruff + "\"\n  ]\n}\n",
			entries: []any{shellcheck},
			want:    "{\n  \"plugins\": [\n    \"" + shellcheck + "\" /* keep shellcheck */\n  ]\n}\n",
		},
		{
			name:    "jsonc remove takes multi-line block comment with the removed entry",
			path:    "actionlint.jsonc",
			source:  "{\n  \"plugins\": [\n    \"" + shellcheck + "\", /* about\n    ruff */\n    \"" + ruff + "\"\n  ]\n}\n",
			entries: []any{shellcheck},
			want:    "{\n  \"plugins\": [\n    \"" + shellcheck + "\"\n  ]\n}\n",
		},
		{
			name:    "jsonc remove takes comment before a value on the same line with that value",
			path:    "actionlint.jsonc",
			source:  "{\n  \"plugins\": [\n    \"" + shellcheck + "\", /* about ruff */ \"" + ruff + "\"\n  ]\n}\n",
			entries: []any{shellcheck},
			want:    "{\n  \"plugins\": [\n    \"" + shellcheck + "\"\n  ]\n}\n",
		},
		{
			name:    "jsonc remove moves a kept entry with a multi-line leading comment below an end-of-line comment",
			path:    "actionlint.jsonc",
			source:  "{\n  \"plugins\": [\n    \"" + shellcheck + "\", // keep shellcheck\n    \"" + ruff + "\", /* about\n    python */ \"" + python + "\"\n  ]\n}\n",
			entries: []any{shellcheck, python},
			want:    "{\n  \"plugins\": [\n    \"" + shellcheck + "\", // keep shellcheck\n    /* about\n    python */ \"" + python + "\"\n  ]\n}\n",
		},
		{
			name:    "jsonc remove closes the array on a new line after an end-of-line comment",
			path:    "actionlint.jsonc",
			source:  "{\n  \"plugins\": [\n    \"" + shellcheck + "\", // keep shellcheck\n    \"" + ruff + "\" ]\n}\n",
			entries: []any{shellcheck},
			want:    "{\n  \"plugins\": [\n    \"" + shellcheck + "\" // keep shellcheck\n]\n}\n",
		},
		{
			name:    "jsonc remove drops the space before a comma that is no longer written",
			path:    "actionlint.jsonc",
			source:  "{\n  \"plugins\": [\n    \"" + shellcheck + "\" ,\n    \"" + ruff + "\"\n  ]\n}\n",
			entries: []any{shellcheck},
			want:    "{\n  \"plugins\": [\n    \"" + shellcheck + "\"\n  ]\n}\n",
		},
		{
			name:    "jsonc remove keeps comment before the comma in a one-line list",
			path:    "actionlint.jsonc",
			source:  "{\"plugins\": [\"" + shellcheck + "\" /* keep */, \"" + ruff + "\"]}\n",
			entries: []any{shellcheck},
			want:    "{\"plugins\": [\"" + shellcheck + "\" /* keep */]}\n",
		},
		{
			name:    "toml remove closes the array on a new line after an end-of-line comment",
			path:    "actionlint.toml",
			source:  "plugins = [\n  \"" + shellcheck + "\", # keep shellcheck\n  \"" + ruff + "\", ]\n",
			entries: []any{shellcheck},
			want:    "plugins = [\n  \"" + shellcheck + "\", # keep shellcheck\n]\n",
		},
		{
			name:    "toml append after an end-of-line comment keeps one CRLF",
			path:    "actionlint.toml",
			source:  "plugins = [\r\n  \"" + shellcheck + "\", # keep shellcheck\r\n]\r\n",
			entries: []any{shellcheck, ruff},
			want:    "plugins = [\r\n  \"" + shellcheck + "\", # keep shellcheck\r\n  \"" + ruff + "\",\r\n]\r\n",
		},
		{
			name:    "toml remove after an end-of-line comment keeps one CRLF",
			path:    "actionlint.toml",
			source:  "plugins = [\r\n  \"" + shellcheck + "\", # keep shellcheck\r\n  \"" + ruff + "\", \"" + python + "\",\r\n]\r\n",
			entries: []any{shellcheck, python},
			want:    "plugins = [\r\n  \"" + shellcheck + "\", # keep shellcheck\r\n  \"" + python + "\",\r\n]\r\n",
		},
		{
			name:    "jsonc remove after an end-of-line comment keeps one CRLF",
			path:    "actionlint.jsonc",
			source:  "{\r\n  \"plugins\": [\r\n    \"" + shellcheck + "\", // keep shellcheck\r\n    \"" + ruff + "\", \"" + python + "\"\r\n  ]\r\n}\r\n",
			entries: []any{shellcheck, python},
			want:    "{\r\n  \"plugins\": [\r\n    \"" + shellcheck + "\", // keep shellcheck\r\n    \"" + python + "\"\r\n  ]\r\n}\r\n",
		},
		{
			name:    "toml entry written as owner/repo keeps its comment when the forge is added",
			path:    "actionlint.toml",
			source:  "plugins = [\n  # shellcheck first\n  \"KJanat/actionlint-plugin-shellcheck@v0.3.1\",\n  \"" + ruff + "\",\n]\n",
			entries: []any{shellcheck, ruff},
			want:    "plugins = [\n  # shellcheck first\n  \"" + shellcheck + "\",\n  \"" + ruff + "\",\n]\n",
		},
		{
			name:    "jsonc remove takes the block comment before the closing bracket with the removed last entry",
			path:    "actionlint.jsonc",
			source:  "{\n  \"plugins\": [\n    \"" + shellcheck + "\",\n    \"" + ruff + "\" /* about ruff */]\n}\n",
			entries: []any{shellcheck},
			want:    "{\n  \"plugins\": [\n    \"" + shellcheck + "\"]\n}\n",
		},
		{
			name:    "jsonc append keeps the block comment before the closing bracket with the former last entry",
			path:    "actionlint.jsonc",
			source:  "{\n  \"plugins\": [\n    \"" + shellcheck + "\",\n    \"" + ruff + "\" /* about ruff */]\n}\n",
			entries: []any{shellcheck, ruff, python},
			want:    "{\n  \"plugins\": [\n    \"" + shellcheck + "\",\n    \"" + ruff + "\", /* about ruff */\n    \"" + python + "\"]\n}\n",
		},
		{
			name:    "jsonc object entry without a registry keeps its comments when it is written as a string",
			path:    "actionlint.jsonc",
			source:  "{\n  \"plugins\": [\n    // shellcheck first\n    {\"name\": \"" + shellcheckUnversioned + "\", \"version\": \"v0.3.1\"}, // keep shellcheck\n    \"" + ruff + "\"\n  ]\n}\n",
			entries: []any{shellcheck},
			want:    "{\n  \"plugins\": [\n    // shellcheck first\n    \"" + shellcheck + "\" // keep shellcheck\n  ]\n}\n",
		},
		{
			name:    "toml inline table entry without a registry keeps its comments when it is written as a string",
			path:    "actionlint.toml",
			source:  "plugins = [\n  # shellcheck first\n  { name = \"" + shellcheckUnversioned + "\", version = \"v0.3.1\" }, # keep shellcheck\n  \"" + ruff + "\",\n]\n",
			entries: []any{shellcheck},
			want:    "plugins = [\n  # shellcheck first\n  \"" + shellcheck + "\", # keep shellcheck\n]\n",
		},
		{
			name:    "toml inline table entry with a registry keeps its comment when another field changes",
			path:    "actionlint.toml",
			source:  "plugins = [\n  # private plugin\n  { name = \"" + shellcheckUnversioned + "\", version = \"v0.3.1\", registry = \"https://registry.example/\" },\n  \"" + ruff + "\",\n]\n",
			entries: []any{map[string]any{"name": shellcheckUnversioned, "registry": "https://registry.example/"}, ruff},
			want:    "plugins = [\n  # private plugin\n  { name = \"" + shellcheckUnversioned + "\", registry = \"https://registry.example/\" },\n  \"" + ruff + "\",\n]\n",
		},
		{
			name:    "toml pinning an unversioned entry keeps its comment",
			path:    "actionlint.toml",
			source:  "plugins = [\n  # shellcheck first\n  \"" + shellcheckUnversioned + "\",\n  \"" + ruff + "\",\n]\n",
			entries: []any{shellcheck, ruff},
			want:    "plugins = [\n  # shellcheck first\n  \"" + shellcheck + "\",\n  \"" + ruff + "\",\n]\n",
		},
		{
			name:    "jsonc append indents with whitespace when a block comment closes on the entry line",
			path:    "actionlint.jsonc",
			source:  "{\n  \"plugins\": [\n/* note\n*/ \"" + shellcheck + "\"\n  ]\n}\n",
			entries: []any{shellcheck, ruff},
			want:    "{\n  \"plugins\": [\n/* note\n*/ \"" + shellcheck + "\",\n  \"" + ruff + "\"\n  ]\n}\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			editor, err := NewEditor(test.path, []byte(test.source))
			if err != nil {
				t.Fatal(err)
			}
			got, err := editor.SetList("plugins", test.entries, orderedFields)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != test.want {
				t.Errorf("\ngot:\n%s\nwant:\n%s", got, test.want)
			}
		})
	}
}

func TestEndOfJSONCommentsOnTheSameLineLeavesAnUnterminatedBlockComment(t *testing.T) {
	t.Parallel()
	const source = `"a", /* unterminated`
	afterComma := strings.IndexByte(source, ',') + 1
	if got := endOfJSONCommentsOnTheSameLine([]byte(source), afterComma, len(source)); got != afterComma {
		t.Fatalf("end = %d, want %d", got, afterComma)
	}
}
