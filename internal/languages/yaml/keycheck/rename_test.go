package keycheck

import (
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/languages/yaml/codec"
)

func TestConflictingSuggestionsAtOneSourceKey(t *testing.T) {
	t.Parallel()
	const source = "working-dir: /tmp"
	root, err := codec.ParseYAML([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	pos := sourcetext.Position{Line: 1, Column: 1}
	var requests Renames
	reject := func(replacement sourcetext.Replacement) {
		t.Fatalf("conflicting interpretation published a replacement: %+v", replacement)
	}
	requests.Add(pos, "working-dir", "working-directory", reject)
	requests.Add(pos, "working-dir", "working-direction", reject)
	requests.Add(pos, "working-dir", "working-directory", reject)
	requests.Resolve(root, []string{source})
	var unplaced Renames
	unplaced.Add(sourcetext.Position{}, "working-dir", "working-directory", reject)
	unplaced.Add(pos, "working-dir", "", reject)
	if unplaced.Pending() {
		t.Fatal("a rename without a source position or replacement is pending")
	}
}

func TestRenameResolvesOnlyLiteralStaticKeys(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source string
		key          sourcetext.Position
		want         *sourcetext.Replacement
	}{
		{"plain", "working-dir: /tmp", sourcetext.Position{Line: 1, Column: 1}, &sourcetext.Replacement{Start: sourcetext.Position{Line: 1, Column: 1}, End: sourcetext.Position{Line: 1, Column: 12}, Text: "working-directory"}},
		{"double quoted", `"working-dir": /tmp`, sourcetext.Position{Line: 1, Column: 1}, &sourcetext.Replacement{Start: sourcetext.Position{Line: 1, Column: 2}, End: sourcetext.Position{Line: 1, Column: 13}, Text: "working-directory"}},
		{"expression sibling", "working-dir: /tmp\n'${{ inputs.key }}': value", sourcetext.Position{Line: 1, Column: 1}, nil},
		{"merge sibling", "base: &base {shell: bash}\nstep:\n  working-dir: /tmp\n  <<: *base", sourcetext.Position{Line: 3, Column: 3}, nil},
		{"anchored mapping", "step: &step\n  working-dir: /tmp", sourcetext.Position{Line: 2, Column: 3}, nil},
		{"explicit key", "? working-dir\n: /tmp", sourcetext.Position{Line: 1, Column: 3}, nil},
		{"block scalar key", "? |-\n  working-dir\n: /tmp", sourcetext.Position{Line: 1, Column: 3}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, err := codec.ParseYAML([]byte(tc.source))
			if err != nil {
				t.Fatal(err)
			}
			found := false
			var find func(*codec.Node)
			find = func(n *codec.Node) {
				found = found || n.Value == "working-dir" && keyPosition(n) == tc.key
				for _, child := range n.Content {
					find(child)
				}
			}
			find(root)
			if !found {
				t.Fatalf("no key node at %+v", tc.key)
			}
			var got *sourcetext.Replacement
			var requests Renames
			requests.Add(tc.key, "working-dir", "working-directory", func(replacement sourcetext.Replacement) { got = &replacement })
			requests.Resolve(root, strings.Split(tc.source, "\n"))
			if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
				t.Fatalf("replacement = %+v, want %+v", got, tc.want)
			}
		})
	}
}
