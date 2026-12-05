package document

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kjanat/go-yaml/v4"
)

func TestEditorSetListKeepsYAMLItemBytes(t *testing.T) {
	t.Parallel()
	const (
		s = "github.com/kjanat/actionlint-plugin-shellcheck@v0.3.1"
		r = "github.com/kjanat/actionlint-plugin-ruff@v0.2.0"
	)
	for _, test := range []struct {
		name, source string
		entries      []any
		want         string
	}{
		{
			"comments of kept entries", "# head\n---\nplugins:\n  # shellcheck first\n  - " + s + "  # pinned\n  # ruff second\n  - " + r + "\n\nlint:\n    experimental: true\n",
			[]any{s},
			"# head\n---\nplugins:\n  # shellcheck first\n  - " + s + "  # pinned\n\nlint:\n    experimental: true\n",
		},
		{"flow sequence", "plugins: [" + s + ", " + r + "]\nlint:\n  experimental: true\n", []any{s}, "plugins: [" + s + "]\nlint:\n  experimental: true\n"},
		{"member anchor", "plugins: &p\n  - " + s + "\n  - " + r + "\n", []any{s}, "plugins: &p\n  - " + s + "\n"},
		{"member anchor with new entry", "plugins: &p\n  - " + s + "\n", []any{s, r}, "plugins: &p\n  - " + s + "\n  - " + r + "\n"},
		{"CRLF", "plugins:\r\n  - " + s + "\r\n  - " + r + "\r\n\r\nlint:\r\n  experimental: true\r\n", []any{s}, "plugins:\r\n  - " + s + "\r\n\r\nlint:\r\n  experimental: true\r\n"},
		{"document end", "plugins:\n  - " + s + "\n  - " + r + "\n...\n", []any{s}, "plugins:\n  - " + s + "\n...\n"},
		{"compact list next to four-space mapping", "plugins:\n- " + s + "\n- " + r + "\nlint:\n    experimental: true\n", []any{s}, "plugins:\n- " + s + "\nlint:\n    experimental: true\n"},
		{"trailing comment after the last entry", "lint:\n  experimental: true\nplugins:\n  - " + s + "\n  - " + r + "\n  # trailing note\n", []any{s}, "lint:\n  experimental: true\nplugins:\n  - " + s + "\n  # trailing note\n"},
		{"item anchor", "plugins:\n  - &sc " + s + "\n  - " + r + "\n", []any{s}, "plugins:\n  - &sc " + s + "\n"},
		{"three-space indentation", "plugins:\n   - " + s + "\n   - " + r + "\n", []any{s}, "plugins:\n   - " + s + "\n"},
		{"unchanged list with comments", "plugins:\n  # note\n  - " + s + "  # pinned\n", []any{s}, "plugins:\n  # note\n  - " + s + "  # pinned\n"},
		{"new entry after a commented entry", "plugins:\n  # note\n  - " + s + "  # pinned\n", []any{s, r}, "plugins:\n  # note\n  - " + s + "  # pinned\n  - " + r + "\n"},
		{"reordered entries", "plugins:\n  - " + s + " # first\n  - " + r + " # second\n", []any{r, s}, "plugins:\n  - " + r + " # second\n  - " + s + " # first\n"},
		{"last line without newline", "plugins:\n  - " + s + "\n  - " + r, []any{r, s}, "plugins:\n  - " + r + "\n  - " + s + "\n"},
		{"empty plugins key", "plugins:\nlint:\n  experimental: true\n", []any{s}, "plugins:\n  - " + s + "\nlint:\n  experimental: true\n"},
		{
			"quoted entry continued on a line that starts with a hash",
			"plugins:\n  - \"https://example.com/p.wasm\\\n      #sha256=" + strings.Repeat("a", 64) + "\"\n  - " + r + "\n",
			[]any{"https://example.com/p.wasm#sha256=" + strings.Repeat("a", 64)},
			"plugins:\n  - \"https://example.com/p.wasm\\\n      #sha256=" + strings.Repeat("a", 64) + "\"\n",
		},
		{"x01 multi-line flow list", "plugins: [\n  " + s + ", # sc\n  " + r + ",\n]\nlint:\n  experimental: true\n", []any{s}, "plugins: [\n  " + s + ", # sc\n]\nlint:\n  experimental: true\n"},
		{"multi-line flow list with new entry", "plugins: [\n  " + s + ", # sc\n]\n", []any{s, r}, "plugins: [\n  " + s + ", # sc\n  " + r + ",\n]\n"},
		{"multi-line flow list reordered without trailing comma", "plugins: [\n  " + s + ", # first\n  " + r + " # second\n]\n", []any{r, s}, "plugins: [\n  " + r + ", # second\n  " + s + " # first\n]\n"},
		{"multi-line flow list with quoted entries", "plugins: [\n  \"a,b\", # q\n  'it''s',\n  c,\n]\n", []any{"a,b", "it's"}, "plugins: [\n  \"a,b\", # q\n  'it''s',\n]\n"},
		{"y07 multi-line flow list with a comment above the removed entry", "plugins: [\n  " + s + ",\n  # ruff\n  " + r + ",\n]\n", []any{s}, "plugins: [\n  " + s + ",\n]\n"},
		{"y02 single-line flow list with a trailing comment", "plugins: [" + s + ", " + r + "] # pinned\n", []any{s}, "plugins: [" + s + "] # pinned\n"},
		{"y03 first flow entry on the bracket line", "plugins: [" + s + ",\n  " + r + ",\n]\n", []any{s}, "plugins: [" + s + ",\n]\n"},
		{"y08 removed first flow entry", "plugins: [\n  " + r + ", # r\n  " + s + ", # s\n]\n", []any{s}, "plugins: [\n  " + s + ", # s\n]\n"},
		{"y09 flow list without a trailing comma", "plugins: [\n  " + s + ",\n  " + r + "\n]\n", []any{s}, "plugins: [\n  " + s + "\n]\n"},
		{"y10 indented root with every entry removed", "  lint:\n    experimental: true\n  plugins:\n    - " + r + "  # only\n", []any{}, "  lint:\n    experimental: true\n  plugins: []\n"},
		{"y11 indented root with CRLF, comments and a blank separator", "  plugins:\r\n    # sc\r\n    - " + s + "  # pinned\r\n\r\n    # ruff\r\n    - " + r + "\r\n  lint:\r\n    experimental: true\r\n", []any{s}, "  plugins:\r\n    # sc\r\n    - " + s + "  # pinned\r\n  lint:\r\n    experimental: true\r\n"},
		{"y12 anchor on a multi-line flow entry", "plugins: [\n  &a " + s + ",\n  " + r + ",\n]\n", []any{s}, "plugins: [\n  &a " + s + ",\n]\n"},
		{"y13 blank line before the removed first entry", "plugins:\n\n  - " + r + "\n\n  - " + s + "\n", []any{s}, "plugins:\n\n  - " + s + "\n"},
		{"y14 multi-line flow list under an indented root", "  plugins: [\n    " + s + ", # sc\n    " + r + ",\n  ]\n  lint:\n    experimental: true\n", []any{s}, "  plugins: [\n    " + s + ", # sc\n  ]\n  lint:\n    experimental: true\n"},
		{"tagged flow entry and flow mapping entry", "plugins: [\n  !!str " + s + ",\n  {name: custom, registry: 'https://example.test/'},\n  " + r + ",\n]\n", []any{s, map[string]any{"name": "custom", "registry": "https://example.test/"}}, "plugins: [\n  !!str " + s + ",\n  {name: custom, registry: 'https://example.test/'},\n]\n"},
		{"same-line flow entry moved after a line break", "plugins: [" + s + ", " + r + ",\n  third,\n]\n", []any{"third", r}, "plugins: [\n  third,\n  " + r + ",\n]\n"},
		{"f01 comment holding a comma and a bracket", "plugins: [\n  " + s + ", # a, b ] c\n  " + r + ",\n]\n", []any{s}, "plugins: [\n  " + s + ", # a, b ] c\n]\n"},
		{"f02 comment after the opening bracket", "plugins: [ # list\n  " + s + ",\n  " + r + ",\n]\n", []any{s}, "plugins: [ # list\n  " + s + ",\n]\n"},
		{"f04 removed first entry of a single-line flow list", "plugins: [" + r + ", " + s + "]\n", []any{s}, "plugins: [" + s + "]\n"},
		{"f05 comment line before the closing bracket", "plugins: [\n  " + s + ",\n  " + r + ",\n  # end\n]\n", []any{s}, "plugins: [\n  " + s + ",\n  # end\n]\n"},
		{"f06 removed entry on the opening bracket line", "plugins: [" + r + ",\n  " + s + ",\n]\n", []any{s}, "plugins: [\n  " + s + ",\n]\n"},
		{"f07 multi-line flow list with CRLF", "plugins: [\r\n  " + s + ", # sc\r\n  " + r + ",\r\n]\r\n", []any{s}, "plugins: [\r\n  " + s + ", # sc\r\n]\r\n"},
		{"f08 comma on the line after its entry", "plugins: [\n  " + s + "\n  , " + r + "\n]\n", []any{s}, "plugins: [\n  " + s + "\n]\n"},
		{"f09 last flow entry without a comma, with comments", "plugins: [\n  " + s + ", # s\n  " + r + " # r\n]\n", []any{s}, "plugins: [\n  " + s + " # s\n]\n"},
		{"f10 root flow mapping", "{plugins: [" + s + ", " + r + "], lint: {experimental: true}}\n", []any{s}, "{plugins: [" + s + "], lint: {experimental: true}}\n"},
		{"f11 multi-line double-quoted flow entry", "plugins: [\n  \"" + s + "\",\n  \"github.com/kjanat/\\\n  actionlint-plugin-ruff@v0.2.0\",\n]\n", []any{s}, "plugins: [\n  \"" + s + "\",\n]\n"},
		{"f12 alias flow entry", "x: &r " + r + "\nplugins: [\n  " + s + ",\n  *r,\n]\n", []any{s}, "x: &r " + r + "\nplugins: [\n  " + s + ",\n]\n"},
		{"same-line flow entries before a closing line", "plugins: [" + s + ", " + r + ",\n]\n", []any{s}, "plugins: [" + s + ",\n]\n"},
		{
			"multi-line flow mapping entry with quotes and a comment",
			"plugins: [\n  {name: \"a]\\\"b\", # note\n   owner: it's,\n   registry: 'https://example.test/'},\n  " + r + ",\n]\n",
			[]any{map[string]any{"name": "a]\"b", "owner": "it's", "registry": "https://example.test/"}},
			"plugins: [\n  {name: \"a]\\\"b\", # note\n   owner: it's,\n   registry: 'https://example.test/'},\n]\n",
		},
		{"flow comma on the line after its entry", "plugins: [\n  first # one\n  , second,\n  third\n]\n", []any{"first", "third"}, "plugins: [\n  first # one\n  ,\n  third\n]\n"},
		{"plain flow entry folded over two lines", "plugins: [\n  a\n  b,\n  second,\n]\n", []any{"a b"}, "plugins: [\n  a\n  b,\n]\n"},
		{"new entry after a final keep block scalar", "plugins:\n  - |+\n    first\n\nlint:\n  experimental: true\n", []any{"first\n\n", "second"}, "plugins:\n  - |+\n    first\n\n  - second\nlint:\n  experimental: true\n"},
		{"removed final keep block scalar", "plugins:\n  - first\n  - |+\n    second\n\n# lint\nlint:\n  experimental: true\n", []any{"first"}, "plugins:\n  - first\n# lint\nlint:\n  experimental: true\n"},
		{"new entry in a one-space list", "plugins:\n - first # kept\n", []any{"first", "second"}, "plugins:\n - first # kept\n - second\n"},
		{"new mapping entry in a one-space list", "plugins:\n - first\n", []any{"first", map[string]any{"name": "custom", "registry": "https://example.test/"}}, "plugins:\n - first\n - name: custom\n   registry: https://example.test/\n"},
		{"unchanged flow list without spaces", "plugins: [" + s + "," + r + "]\n", []any{s, r}, "plugins: [" + s + "," + r + "]\n"},
		{"reordered flow list without spaces", "plugins: [" + s + "," + r + "]\n", []any{r, s}, "plugins: [" + r + "," + s + "]\n"},
		{"new entry in a flow list without spaces", "plugins: [" + s + "," + r + "]\n", []any{s, r, "third"}, "plugins: [" + s + "," + r + ",third]\n"},
		{"comment before a removed comma", "plugins: [\n  first # pinned\n  , second\n]\n", []any{"first"}, "plugins: [\n  first # pinned\n]\n"},
		{"g01 removed entry with a comment on the opening bracket line", "plugins: [" + r + ", # r\n  " + s + ",\n]\n", []any{s}, "plugins: [\n  " + s + ",\n]\n"},
		{"g02 removed entry on the opening line with the bracket closed on the last entry", "plugins: [" + r + ",\n  " + s + "]\n", []any{s}, "plugins: [\n  " + s + "]\n"},
		{"g03 removed entry on the opening bracket line with CRLF", "plugins: [" + r + ",\r\n  " + s + ",\r\n]\r\n", []any{s}, "plugins: [\r\n  " + s + ",\r\n]\r\n"},
		{"g04 removed entry on the opening bracket line under an indented root", "  plugins: [" + r + ",\n    " + s + ",\n  ]\n  lint:\n    experimental: true\n", []any{s}, "  plugins: [\n    " + s + ",\n  ]\n  lint:\n    experimental: true\n"},
		{"h01 one-space block list", "plugins:\n - " + s + "\n - " + r + "\nlint:\n  experimental: true\n", []any{s}, "plugins:\n - " + s + "\nlint:\n  experimental: true\n"},
		{"h02 flow list without spaces, removed last entry", "plugins: [" + s + "," + r + "]\n", []any{s}, "plugins: [" + s + "]\n"},
		{"h03 flow list without spaces, removed first entry", "plugins: [" + r + "," + s + "]\n", []any{s}, "plugins: [" + s + "]\n"},
		{"h04 comment before a dropped comma", "plugins: [\n  " + s + " # pinned\n  , " + r + "\n]\n", []any{s}, "plugins: [\n  " + s + " # pinned\n]\n"},
		{"h06 tab after the comma", "plugins: [" + s + ",\t" + r + "]\n", []any{s}, "plugins: [" + s + "]\n"},
		{"h07 extra spaces around entries and brackets", "plugins: [ " + s + " ,  " + r + " ]\n", []any{s}, "plugins: [ " + s + " ]\n"},
		{
			"new entry after a final quoted entry continued on a line that starts with a hash",
			"plugins:\n  - \"https://example.com/p.wasm\\\n      #sha256=" + strings.Repeat("a", 64) + "\"\n",
			[]any{"https://example.com/p.wasm#sha256=" + strings.Repeat("a", 64), r},
			"plugins:\n  - \"https://example.com/p.wasm\\\n      #sha256=" + strings.Repeat("a", 64) + "\"\n  - " + r + "\n",
		},
		{
			"new entry after a final quoted continuation before the next key",
			"plugins:\n  - \"https://example.com/p.wasm\\\n      #sha256=" + strings.Repeat("a", 64) + "\"\n# lint\nlint:\n  experimental: true\n",
			[]any{"https://example.com/p.wasm#sha256=" + strings.Repeat("a", 64), r},
			"plugins:\n  - \"https://example.com/p.wasm\\\n      #sha256=" + strings.Repeat("a", 64) + "\"\n  - " + r + "\n# lint\nlint:\n  experimental: true\n",
		},
		{"k01 append after a folded scalar", "plugins:\n  - >-\n    " + r + "\n", []any{r, s}, "plugins:\n  - >-\n    " + r + "\n  - " + s + "\n"},
		{"k02 append after a multi-line double-quoted entry", "plugins:\n  - \"github.com/kjanat/\\\n    actionlint-plugin-ruff@v0.2.0\"\n", []any{r, s}, "plugins:\n  - \"github.com/kjanat/\\\n    actionlint-plugin-ruff@v0.2.0\"\n  - " + s + "\n"},
		{"k05 append after a deeper comment", "plugins:\n  - " + r + "\n    # note about ruff\nlint:\n  experimental: true\n", []any{r, s}, "plugins:\n  - " + r + "\n    # note about ruff\n  - " + s + "\nlint:\n  experimental: true\n"},
		{"k07 append to a multi-line flow list", "plugins: [\n  " + r + ", # r\n]\n", []any{r, s}, "plugins: [\n  " + r + ", # r\n  " + s + ",\n]\n"},
		{"k08 append to a single-entry flow list", "plugins: [" + r + "]\n", []any{r, s}, "plugins: [" + r + ", " + s + "]\n"},
		{"k09 append under an indented root", "  plugins:\n    - " + r + "  # r\n  lint:\n    experimental: true\n", []any{r, s}, "  plugins:\n    - " + r + "  # r\n    - " + s + "\n  lint:\n    experimental: true\n"},
		{"k10 append to a one-space list", "plugins:\n - " + r + "\nlint:\n  experimental: true\n", []any{r, s}, "plugins:\n - " + r + "\n - " + s + "\nlint:\n  experimental: true\n"},
		{"k11 append before a blank separator", "plugins:\n  - " + r + "\n\nlint:\n  experimental: true\n", []any{r, s}, "plugins:\n  - " + r + "\n  - " + s + "\n\nlint:\n  experimental: true\n"},
		{"k12 append with CRLF", "plugins:\r\n  # r\r\n  - " + r + "\r\n", []any{r, s}, "plugins:\r\n  # r\r\n  - " + r + "\r\n  - " + s + "\r\n"},
		{"k13 append to an empty flow list", "plugins: []\nlint:\n  experimental: true\n", []any{s}, "plugins: [" + s + "]\nlint:\n  experimental: true\n"},
		{"k14 append to a compact list", "plugins:\n- " + r + "\nlint:\n    experimental: true\n", []any{r, s}, "plugins:\n- " + r + "\n- " + s + "\nlint:\n    experimental: true\n"},
		{"k15 append to a null plugins key", "plugins:\nlint:\n  experimental: true\n", []any{s}, "plugins:\n  - " + s + "\nlint:\n  experimental: true\n"},
		{"k16 append after a strip block scalar and a list comment", "plugins:\n  - |-\n    " + r + "\n  # trailing\n", []any{r, s}, "plugins:\n  - |-\n    " + r + "\n  - " + s + "\n  # trailing\n"},
		{"alias in a flow list", "plugins: [&a " + s + ", *a, " + r + "]\n", []any{s, s}, "plugins: [&a " + s + ", " + s + "]\n"},
		{"reordered single-line flow list", "plugins: [" + s + ", " + r + "]\n", []any{r, s}, "plugins: [" + r + ", " + s + "]\n"},
		{"new entry in a single-line flow list", "plugins: [" + s + "]\n", []any{s, r}, "plugins: [" + s + ", " + r + "]\n"},
		{"multi-line quoted flow entry", "plugins: [\n  \"" + s + "\n    \",\n  " + r + ",\n]\n", []any{s + " "}, "plugins: [\n  \"" + s + "\n    \",\n]\n"},
		{"multi-line flow list with member anchor", "plugins: &p [\n  " + s + ",\n  " + r + ",\n]\n", []any{s}, "plugins: &p [\n  " + s + ",\n]\n"},
		{"y01 flow list closed on the last entry line", "plugins: [\n  " + s + ",\n  " + r + "]\nlint:\n  experimental: true\n", []any{s}, "plugins: [\n  " + s + "\n]\nlint:\n  experimental: true\n"},
		{"x04 blank line before the removed last entry", "plugins:\n  - " + s + "\n\n  - " + r + "\n\nlint:\n  experimental: true\n", []any{s}, "plugins:\n  - " + s + "\n\nlint:\n  experimental: true\n"},
		{"blank line after the removed first entry", "plugins:\n  - " + s + "\n\n  - " + r + "\n\nlint:\n  experimental: true\n", []any{r}, "plugins:\n  - " + r + "\n\nlint:\n  experimental: true\n"},
		{"blank line inside a kept block scalar", "plugins:\n  - name: a\n    note: |+\n      x\n\n  - b\n", []any{map[string]any{"name": "a", "note": "x\n\n"}}, "plugins:\n  - name: a\n    note: |+\n      x\n\n"},
		{"x09 quoted entries", "plugins:\n  - \"" + s + "\"\n  - '" + r + "'\n", []any{s}, "plugins:\n  - \"" + s + "\"\n"},
		{"x10 anchor in a flow entry", "plugins: [&a " + s + ", " + r + "]\n", []any{s}, "plugins: [&a " + s + "]\n"},
		{"x11 CRLF with comments", "plugins:\r\n  # sc\r\n  - " + s + "  # pinned\r\n  # ruff\r\n  - " + r + "\r\n", []any{s}, "plugins:\r\n  # sc\r\n  - " + s + "  # pinned\r\n"},
		{"x14 comment on the key line", "plugins: # pinned list\n  - " + s + "\n  - " + r + "\n", []any{s}, "plugins: # pinned list\n  - " + s + "\n"},
		{"x16 removed first entry keeps the comment above the second", "plugins:\n  - " + r + "\n  # sc note\n  - " + s + "  # pinned\n", []any{s}, "plugins:\n  # sc note\n  - " + s + "  # pinned\n"},
		{"x17 indented root mapping", "  plugins:\n    # sc\n    - " + s + "  # pinned\n    - " + r + "\n  lint:\n    experimental: true\n", []any{s}, "  plugins:\n    # sc\n    - " + s + "  # pinned\n  lint:\n    experimental: true\n"},
		{"indented root mapping with new entry", "  plugins:\n    - " + s + "\n  lint:\n    experimental: true\n", []any{s, r}, "  plugins:\n    - " + s + "\n    - " + r + "\n  lint:\n    experimental: true\n"},
		{"indented root mapping with empty plugins key", "  plugins:\n  lint:\n    experimental: true\n", []any{s}, "  plugins:\n    - " + s + "\n  lint:\n    experimental: true\n"},
		{"indented root mapping without plugins key", "  lint:\n    experimental: true\n", []any{s}, "  lint:\n    experimental: true\n  plugins:\n    - " + s + "\n"},
	} {
		editor, err := NewEditor("actionlint.yaml", []byte(test.source))
		if err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		got, err := editor.SetList("plugins", test.entries, orderedFields)
		if err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		if string(got) != test.want {
			t.Errorf("%s:\ngot  %q\nwant %q", test.name, got, test.want)
		}
		var decoded struct {
			Plugins []any `yaml:"plugins"`
		}
		if err := yaml.Unmarshal(got, &decoded); err != nil || !reflect.DeepEqual(decoded.Plugins, test.entries) {
			t.Errorf("%s: decoded plugins %#v, %v, want %#v", test.name, decoded.Plugins, err, test.entries)
		}
	}
}

func TestEditorSetListReencodesYAMLItemsItCannotKeep(t *testing.T) {
	t.Parallel()
	custom := func(name string) map[string]any {
		return map[string]any{"name": name, "registry": "https://example.test/"}
	}
	for _, test := range []struct {
		name, source string
		entries      []any
		want         string
	}{
		{"k03 append after a keep block scalar without a final line break", "plugins:\n  - |+\n    github.com/kjanat/actionlint-plugin-ruff@v0.2.0", []any{"github.com/kjanat/actionlint-plugin-ruff@v0.2.0", "github.com/kjanat/actionlint-plugin-shellcheck@v0.3.1"}, "plugins:\n  - |-\n    github.com/kjanat/actionlint-plugin-ruff@v0.2.0\n  - github.com/kjanat/actionlint-plugin-shellcheck@v0.3.1\n"},
		{"new entry after a keep block scalar without a final line break", "plugins:\n  - |+\n    first", []any{"first", "second"}, "plugins:\n  - |-\n    first\n  - second\n"},
		{"alias to a removed entry", "plugins:\n  - name: a\n    registry: &r https://example.test/\n  - name: b\n    registry: *r\n", []any{custom("b")}, "plugins:\n  - name: b\n    registry: https://example.test/\n"},
		{"alias to an entry moved after it", "plugins:\n  - name: a\n    registry: &r https://example.test/\n  - name: b\n    registry: *r\n", []any{custom("b"), custom("a")}, "plugins:\n  - name: b\n    registry: https://example.test/\n  - name: a\n    registry: &r https://example.test/\n"},
	} {
		editor, err := NewEditor("actionlint.yaml", []byte(test.source))
		if err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		got, err := editor.SetList("plugins", test.entries, orderedFields)
		if err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		if string(got) != test.want {
			t.Errorf("%s:\ngot  %q\nwant %q", test.name, got, test.want)
		}
		var decoded struct {
			Plugins []any `yaml:"plugins"`
		}
		if err := yaml.Unmarshal(got, &decoded); err != nil || !reflect.DeepEqual(decoded.Plugins, test.entries) {
			t.Errorf("%s: decoded plugins %#v, %v, want %#v", test.name, decoded.Plugins, err, test.entries)
		}
	}
}
