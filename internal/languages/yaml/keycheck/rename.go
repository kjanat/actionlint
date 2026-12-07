// Package keycheck validates source edits for YAML key renames.
package keycheck

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/languages/yaml/codec"
)

type rename struct {
	original, replacement string
	accept                []func(sourcetext.Replacement)
}

// Renames collects proposed renames in a document. It publishes a source
// replacement only after checking the literal key and its siblings.
type Renames struct {
	byPosition map[sourcetext.Position]*rename
}

func (requests *Renames) Add(pos sourcetext.Position, original, replacement string, accept func(sourcetext.Replacement)) {
	if pos.Line <= 0 || replacement == "" {
		return
	}
	if requests.byPosition == nil {
		requests.byPosition = make(map[sourcetext.Position]*rename)
	}
	previous, found := requests.byPosition[pos]
	switch {
	case !found:
		requests.byPosition[pos] = &rename{original, replacement, []func(sourcetext.Replacement){accept}}
	case previous != nil && previous.original == original && previous.replacement == replacement:
		previous.accept = append(previous.accept, accept)
	default:
		// Different interpretations of one source key cannot agree on an edit.
		requests.byPosition[pos] = nil
	}
}

func Hint(replacement string) string {
	if replacement == "" {
		return ""
	}
	return fmt.Sprintf(". did you mean %q?", replacement)
}

func (requests *Renames) Pending() bool { return len(requests.byPosition) > 0 }

func keyPosition(k *codec.Node) sourcetext.Position {
	return sourcetext.Position{Line: k.Line, Column: k.Column}
}

// Resolve publishes the verified replacements for this document.
func (requests *Renames) Resolve(root *codec.Node, lines []string) {
	edits := requests.byPosition
	if len(edits) == 0 {
		return
	}
	var visit func(*codec.Node)
	visit = func(n *codec.Node) {
		if n == nil || n.Anchor != "" {
			return
		}
		if n.Kind == codec.MappingNode {
			count := map[string]int{}
			dynamic := false
			for i := 0; i < len(n.Content); i += 2 {
				k := n.Content[i]
				if k.Kind != codec.ScalarNode || strings.Contains(k.Value, "${{") || k.Value == "<<" {
					dynamic = true
				}
				count[strings.ToLower(k.Value)]++
				if edit := edits[keyPosition(k)]; edit != nil && edit.original == k.Value {
					if !strings.EqualFold(edit.replacement, k.Value) {
						count[strings.ToLower(edit.replacement)]++
					}
				}
			}
			for i := 0; i < len(n.Content); i += 2 {
				k := n.Content[i]
				if edit := edits[keyPosition(k)]; edit != nil && edit.original == k.Value && !dynamic && count[strings.ToLower(edit.replacement)] == 1 && count[strings.ToLower(k.Value)] == 1 {
					start, end, ok := literalKeyRange(lines, k)
					if ok {
						for _, accept := range edit.accept {
							accept(sourcetext.Replacement{Start: start, End: end, Text: edit.replacement})
						}
					}
				}
				visit(n.Content[i+1])
			}
			return
		}
		for _, child := range n.Content {
			visit(child)
		}
	}
	visit(root)
}

func literalKeyRange(lines []string, k *codec.Node) (sourcetext.Position, sourcetext.Position, bool) {
	var zero sourcetext.Position
	start := keyPosition(k)
	if k.Anchor != "" || start.Line < 1 || start.Line > len(lines) {
		return zero, zero, false
	}
	line := []rune(lines[start.Line-1])
	if start.Column < 1 || start.Column > len(line) {
		return zero, zero, false
	}
	tail := string(line[start.Column-1:])
	token := k.Value
	switch k.Style {
	case 0:
	case codec.SingleQuotedStyle:
		token = "'" + token + "'"
		start.Column++
	case codec.DoubleQuotedStyle:
		token = `"` + token + `"`
		start.Column++
	default:
		return zero, zero, false
	}
	if !strings.HasPrefix(tail, token) || !strings.HasPrefix(strings.TrimLeft(tail[len(token):], " \t"), ":") {
		return zero, zero, false
	}
	end := start
	end.Column += utf8.RuneCountInString(k.Value)
	return start, end, true
}
