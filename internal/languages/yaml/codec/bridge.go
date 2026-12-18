// Package codec parses YAML into Node trees and encodes Go values as Node trees and YAML.
package codec

import (
	"bytes"
	"errors"
	"io"
	"strings"

	upstream "github.com/kjanat/go-yaml/v4"
)

func fromParser(root *upstream.Node, seen map[*upstream.Node]*Node) (*Node, error) {
	if seen == nil {
		seen = map[*upstream.Node]*Node{}
	}
	var convert func(*upstream.Node) (*Node, error)
	convert = func(n *upstream.Node) (*Node, error) {
		if n == nil {
			return nil, nil
		}
		if old := seen[n]; old != nil {
			return old, nil
		}
		kind, err := codecKind(n.Kind)
		if err != nil {
			return nil, err
		}
		style, err := codecStyle(n.Style)
		if err != nil {
			return nil, err
		}
		r := &Node{Kind: kind, Style: style, Tag: coreSchemaTagOfParsedScalar(style, n.Tag, n.Value), Value: n.Value, Anchor: n.Anchor, HeadComment: n.HeadComment, LineComment: n.LineComment, FootComment: n.FootComment, Line: n.Line, Column: n.Column}
		seen[n] = r
		r.Alias, err = convert(n.Alias)
		if err != nil {
			return nil, err
		}
		for _, c := range n.Content {
			child, err := convert(c)
			if err != nil {
				return nil, err
			}
			r.Content = append(r.Content, child)
		}
		return r, nil
	}
	return convert(root)
}

type parserGraph struct {
	root      *upstream.Node
	originals map[*upstream.Node]*Node
}

func toParser(root *Node) (parserGraph, error) {
	if err := validateGraph(root); err != nil {
		return parserGraph{}, err
	}
	graph := parserGraph{originals: map[*upstream.Node]*Node{}}
	seen := map[*Node]*upstream.Node{}
	var convert func(*Node) (*upstream.Node, error)
	convert = func(n *Node) (*upstream.Node, error) {
		if n == nil {
			return nil, nil
		}
		if old := seen[n]; old != nil {
			return old, nil
		}
		kind, err := parserKind(n.Kind)
		if err != nil {
			return nil, err
		}
		style, err := parserStyle(n.Style)
		if err != nil {
			return nil, err
		}
		r := &upstream.Node{Kind: kind, Style: style, Tag: parserTagOfScalar(n.Style, n.Tag, n.Value), Value: n.Value, Anchor: n.Anchor, HeadComment: n.HeadComment, LineComment: n.LineComment, FootComment: n.FootComment, Line: n.Line, Column: n.Column}
		seen[n] = r
		graph.originals[r] = n
		r.Alias, err = convert(n.Alias)
		if err != nil {
			return nil, err
		}
		for _, c := range n.Content {
			child, err := convert(c)
			if err != nil {
				return nil, err
			}
			r.Content = append(r.Content, child)
		}
		return r, nil
	}
	var err error
	graph.root, err = convert(root)
	return graph, err
}

// A flow collection that stays open past its line is reported at its opening bracket.
// The parser stops at the token after the collection.
func loadErrorOf(e *upstream.LoadError) *LoadError {
	mark := e.Mark
	unclosed := strings.HasPrefix(e.Message, "did not find expected ',' or") && strings.HasPrefix(e.ContextMsg, "while parsing a flow")
	if unclosed && e.ContextMark.Line > 0 && e.ContextMark.Line < e.Mark.Line {
		mark = e.ContextMark
	}
	return &LoadError{message: e.Message, mark: Mark{mark.Index, mark.Line, mark.Column}, text: e.Error(), cause: e}
}

func translate(err error) error {
	if err == nil {
		return nil
	}
	if list, ok := errors.AsType[*upstream.LoadErrors](err); ok {
		r := &DecodeError{}
		for _, e := range list.Errors {
			r.Errors = append(r.Errors, loadErrorOf(e))
		}
		return r
	}
	if e, ok := errors.AsType[*upstream.LoadError](err); ok {
		return loadErrorOf(e)
	}
	return err
}

// ParseYAML returns a non-nil zero-kind node for empty input.
func ParseYAML(data []byte) (*Node, error) {
	var node upstream.Node
	if err := upstream.Unmarshal(data, &node); err != nil {
		return nil, translate(err)
	}
	if node.Kind == 0 {
		return &Node{}, nil
	}
	return fromParser(&node, nil)
}

// FollowingDocument reports where a second YAML document starts, and GitHub reads a workflow as exactly one document.
func FollowingDocument(data []byte) (Mark, bool) {
	decoder := upstream.NewDecoder(bytes.NewReader(data))
	var first, second upstream.Node
	if decoder.Decode(&first) != nil || decoder.Decode(&second) != nil {
		return Mark{}, false
	}
	return Mark{Line: second.Line, Column: second.Column}, true
}

func encodeError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[*EncodeError](err); ok {
		return err
	}
	return &EncodeError{message: err.Error(), cause: err}
}

func representation(value any) (*upstream.Node, error) {
	value, err := encodingValue(value)
	if err != nil {
		return nil, encodeError(err)
	}
	var raw upstream.Node
	if err := raw.Encode(value); err != nil {
		return nil, encodeError(err)
	}
	return &raw, nil
}

func Encode(value any) (*Node, error) {
	raw, err := representation(value)
	if err != nil {
		return nil, err
	}
	node, err := fromParser(raw, nil)
	return node, encodeError(err)
}

func Marshal(value any) ([]byte, error) {
	value, err := representation(value)
	if err != nil {
		return nil, err
	}
	data, err := upstream.Marshal(value)
	return data, encodeError(err)
}

type Encoder struct{ inner *upstream.Encoder }

func NewEncoder(out io.Writer) *Encoder { return &Encoder{upstream.NewEncoder(out)} }
func (e *Encoder) Encode(value any) error {
	value, err := representation(value)
	if err != nil {
		return err
	}
	return encodeError(e.inner.Encode(value))
}
func (e *Encoder) SetIndent(n int) { e.inner.SetIndent(n) }
func (e *Encoder) Close() error    { return encodeError(e.inner.Close()) }
