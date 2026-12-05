package document

import (
	"strings"
	"testing"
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
		{"new entry in a one-space list", "plugins:\n - first # kept\n", []any{"first", "second"}, "plugins:\n    - first # kept\n    - second\n"},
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
	}
}
