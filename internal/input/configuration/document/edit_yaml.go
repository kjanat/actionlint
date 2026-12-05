package document

import (
	"bytes"
	"reflect"
	"slices"
	"strings"

	"github.com/kjanat/go-yaml/v4"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
)

// setYAMLList re-encodes a flow-style root mapping and otherwise changes only the member's lines.
func setYAMLList(original []byte, key string, values []any) ([]byte, error) {
	var document yaml.Node
	if err := yaml.Unmarshal(original, &document); err != nil {
		return nil, err
	}
	root := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	if len(document.Content) > 0 {
		root = document.Content[0]
	}
	var sequence yaml.Node
	if err := sequence.Encode(values); err != nil {
		return nil, err
	}
	return setYAMLMember(original, root, key, &sequence)
}

func setYAMLMember(original []byte, root *yaml.Node, member string, sequence *yaml.Node) ([]byte, error) {
	if root.Style&yaml.FlowStyle != 0 {
		copyRoot := *root
		copyRoot.Content = slices.Clone(root.Content)
		root = &copyRoot
		for i := 0; i < len(root.Content); i += 2 {
			if root.Content[i].Value == member {
				root.Content[i+1] = sequence
				return yaml.Marshal(root)
			}
		}
		root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: member}, sequence)
		return yaml.Marshal(root)
	}
	replacement := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: member}, sequence,
	}}
	start, end := len(original), len(original)
	lines := bytes.SplitAfter(original, []byte{'\n'})
	var key, value *yaml.Node
	for i := 0; i < len(root.Content); i += 2 {
		if root.Content[i].Value != member {
			continue
		}
		key, value = root.Content[i], root.Content[i+1]
		replacement.Content[0].LineComment = key.LineComment
		sequence.LineComment = value.LineComment
		if value.Kind == yaml.SequenceNode {
			sequence.Content = reuseYAMLItems(value.Content, sequence.Content)
			sequence.Style = value.Style & yaml.FlowStyle
			sequence.Anchor = value.Anchor
		}
		start = lineOffset(lines, key.Line)
		if i+2 < len(root.Content) {
			end = lineOffset(lines, root.Content[i+2].Line)
		}
		// Keep comments/blank lines introducing the next setting or footer.
		for end > start {
			lineStart := bytes.LastIndexByte(original[:max(start, end-1)], '\n') + 1
			line := bytes.TrimSpace(original[lineStart:end])
			if len(line) != 0 && line[0] != '#' && !isYAMLDocumentEnd(original[lineStart:end]) {
				break
			}
			end = lineStart
		}
		break
	}
	indent, compact := yamlBlockIndent(lines, root, member)
	dump := func(node *yaml.Node) ([]byte, error) {
		data, err := yaml.Dump(node, yaml.WithV3Defaults(), yaml.WithLineWidth(-1), yaml.WithIndent(indent), yaml.WithCompactSeqIndent(compact))
		return bytes.ReplaceAll(data, []byte("\n"), lineEnding(original)), err
	}
	if key != nil && value.Kind == yaml.SequenceNode && value.Style&yaml.FlowStyle != 0 && len(value.Content) != 0 && len(sequence.Content) != 0 {
		if data, ok, err := spliceYAMLFlowItems(original, lines, key, value, sequence.Content, end); ok || err != nil {
			return data, err
		}
	}
	if key != nil && value.Kind == yaml.SequenceNode && value.Style&yaml.FlowStyle == 0 && len(value.Content) != 0 && len(sequence.Content) != 0 {
		if data, ok, err := spliceYAMLItems(original, lines, key, value.Content, sequence.Content, end, indent, compact, dump); ok || err != nil {
			return data, err
		}
	}
	data, err := dump(replacement)
	if err != nil {
		return nil, err
	}
	switch {
	case key != nil:
		data = indentYAMLLines(data, key.Column-1)
	case len(root.Content) != 0:
		data = indentYAMLLines(data, root.Content[0].Column-1)
	}
	if start == len(original) {
		// Append before an explicit document-end marker.
		for i, line := range lines {
			if isYAMLDocumentEnd(line) {
				start = lineOffset(lines, i+1)
				end = start
				break
			}
		}
		if start > 0 && original[start-1] != '\n' {
			data = append([]byte{'\n'}, data...)
		}
	}
	return splice(original, start, end, data), nil
}

func yamlBlockIndent(lines [][]byte, root *yaml.Node, member string) (int, bool) {
	var pairs [][2]*yaml.Node
	for i := 0; i+1 < len(root.Content); i += 2 {
		pair := [2]*yaml.Node{root.Content[i], root.Content[i+1]}
		if pair[0].Value == member {
			pairs = append([][2]*yaml.Node{pair}, pairs...)
		} else {
			pairs = append(pairs, pair)
		}
	}
	for _, pair := range pairs {
		key, value := pair[0], pair[1]
		if value.Style&yaml.FlowStyle != 0 || len(value.Content) == 0 {
			continue
		}
		first := value.Content[0]
		if first.Line <= key.Line || first.Line > len(lines) {
			continue
		}
		indent, compact := first.Column-key.Column, false
		if value.Kind == yaml.SequenceNode {
			dash := len(lines[first.Line-1]) - len(bytes.TrimLeft(lines[first.Line-1], " ")) + 1
			indent, compact = dash-key.Column, dash == key.Column
			if compact {
				indent = first.Column - dash
			}
		}
		if indent >= 2 && indent <= 9 {
			return indent, compact
		}
	}
	return 4, false
}

func reuseYAMLItems(previous, next []*yaml.Node) []*yaml.Node {
	values := make([]any, len(previous))
	decoded := make([]bool, len(previous))
	for i, item := range previous {
		decoded[i] = !containsYAMLAlias(item) && item.Decode(&values[i]) == nil
	}
	result := slices.Clone(next)
	for i, item := range next {
		var want any
		if item.Decode(&want) != nil {
			continue
		}
		for k := range previous {
			if decoded[k] && reflect.DeepEqual(values[k], want) {
				result[i], decoded[k] = previous[k], false
				break
			}
		}
	}
	return result
}

func containsYAMLAlias(node *yaml.Node) bool {
	return node.Kind == yaml.AliasNode || slices.ContainsFunc(node.Content, containsYAMLAlias)
}

type yamlItemSpans struct {
	separators, starts []int
}

func lineIndexAtOffset(lines [][]byte, end int) int {
	for i, offset := 0, 0; i < len(lines); i++ {
		if offset >= end {
			return i
		}
		offset += len(lines[i])
	}
	return len(lines)
}

func measureYAMLItemSpans(lines [][]byte, items []*yaml.Node, firstLower int, isHeadLine func(item *yaml.Node, remaining int, line []byte) bool) yamlItemSpans {
	spans := yamlItemSpans{separators: make([]int, len(items)), starts: make([]int, len(items))}
	for k, item := range items {
		lower := firstLower
		if k > 0 {
			lower = items[k-1].Line
		}
		start := item.Line - 1
		remaining := countYAMLCommentLines(item.HeadComment)
		if k > 0 {
			remaining += countYAMLCommentLines(items[k-1].FootComment)
		}
		for start > lower && isHeadLine(item, remaining, lines[start-1]) {
			start--
			remaining--
		}
		separator := start
		if k > 0 && !containsYAMLBlockScalar(items[k-1]) {
			for separator > lower && isYAMLBlank(lines[separator-1]) {
				separator--
			}
		}
		spans.separators[k], spans.starts[k] = separator, start
	}
	return spans
}

func spliceYAMLItems(original []byte, lines [][]byte, key *yaml.Node, items, next []*yaml.Node, end, indent int, compact bool, dump func(*yaml.Node) ([]byte, error)) ([]byte, bool, error) {
	if items[0].Line > len(lines) {
		return nil, false, nil
	}
	first := lines[items[0].Line-1]
	dash := len(first) - len(bytes.TrimLeft(first, " ")) + 1
	if compact && dash != key.Column || !compact && dash != key.Column+indent {
		for _, item := range next {
			if !slices.Contains(items, item) {
				return nil, false, nil
			}
		}
	}
	endLine := lineIndexAtOffset(lines, end)
	for k, item := range items {
		dash := item.Line - 1
		lower := key.Line
		if k > 0 {
			lower = items[k-1].Line
		}
		if dash < lower || dash >= endLine || !bytes.HasPrefix(bytes.TrimLeft(lines[dash], " "), []byte("-")) {
			return nil, false, nil
		}
	}
	spans := measureYAMLItemSpans(lines, items, key.Line, func(_ *yaml.Node, remaining int, line []byte) bool {
		return remaining > 0 && isYAMLComment(line)
	})
	return assembleYAMLItems(original, lines, key, items, next, spans, endLine, end, func(_ int, item *yaml.Node, body yamlItemBody) ([]byte, error) {
		if body.kept {
			return bytes.Join(body.lines, nil), nil
		}
		entry := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: key.Value},
			{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{item}},
		}}
		data, err := dump(entry)
		if err != nil {
			return nil, err
		}
		return indentYAMLLines(data[bytes.IndexByte(data, '\n')+1:], key.Column-1), nil
	})
}

type yamlItemBody struct {
	kept  bool
	start int
	lines [][]byte
}

func assembleYAMLItems(original []byte, lines [][]byte, key *yaml.Node, items, next []*yaml.Node, spans yamlItemSpans, bodyEnd, end int, render func(position int, item *yaml.Node, body yamlItemBody) ([]byte, error)) ([]byte, bool, error) {
	index := make(map[*yaml.Node]int, len(items))
	for k, item := range items {
		index[item] = k
	}
	out := bytes.Join(lines[key.Line-1:spans.separators[0]], nil)
	for position, item := range next {
		var body yamlItemBody
		if k, kept := index[item]; kept {
			stop := bodyEnd
			if k+1 < len(items) {
				stop = spans.separators[k+1]
			}
			if position > 0 {
				out = append(out, bytes.Join(lines[spans.separators[k]:spans.starts[k]], nil)...)
			}
			body = yamlItemBody{kept: true, start: spans.starts[k], lines: lines[spans.starts[k]:stop]}
		}
		chunk, err := render(position, item, body)
		if err != nil {
			return nil, true, err
		}
		if !bytes.HasSuffix(out, []byte("\n")) {
			out = append(out, lineEnding(original)...)
		}
		out = append(out, chunk...)
	}
	if bodyEnd < len(lines) {
		out = append(out, bytes.Join(lines[bodyEnd:lineIndexAtOffset(lines, end)], nil)...)
	}
	return splice(original, lineOffset(lines, key.Line), end, out), true, nil
}

type yamlFlowItemLine struct {
	value, rest []byte
	comma       bool
}

func spliceYAMLFlowItems(original []byte, lines [][]byte, key, sequence *yaml.Node, next []*yaml.Node, end int) ([]byte, bool, error) {
	items := sequence.Content
	endLine := lineIndexAtOffset(lines, end)
	open := sequence.Line - 1
	if open < key.Line-1 || open >= endLine || sequence.Column-1 >= len(lines[open]) {
		return nil, false, nil
	}
	bracket := lines[open][sequence.Column-1:]
	if sequence.Anchor != "" {
		if !bytes.HasPrefix(bracket, []byte("&"+sequence.Anchor)) {
			return nil, false, nil
		}
		bracket = bytes.TrimLeft(bracket[len(sequence.Anchor)+1:], " \t")
	}
	if !bytes.HasPrefix(bracket, []byte("[")) || !isYAMLBlankOrComment(bracket[1:]) {
		return nil, false, nil
	}
	parsed := make(map[*yaml.Node]yamlFlowItemLine, len(items))
	previous := open
	for _, item := range items {
		line := item.Line - 1
		if line <= previous || line >= endLine {
			return nil, false, nil
		}
		parts, ok := splitYAMLFlowItemLine(lines[line], item)
		if !ok {
			return nil, false, nil
		}
		parsed[item], previous = parts, line
	}
	closing := previous + 1
	for closing < endLine && isYAMLBlankOrComment(lines[closing]) {
		closing++
	}
	if closing >= endLine || !bytes.HasPrefix(bytes.TrimLeft(lines[closing], " \t"), []byte("]")) {
		return nil, false, nil
	}
	spans := measureYAMLItemSpans(lines, items, sequence.Line, func(_ *yaml.Node, _ int, line []byte) bool {
		return isYAMLComment(line)
	})
	last := items[len(items)-1]
	trailingComma := parsed[last].comma
	first := lines[items[0].Line-1]
	indent := first[:items[0].Column-1]
	eol := lineEnding(original)
	return assembleYAMLItems(original, lines, key, items, next, spans, last.Line, end, func(position int, item *yaml.Node, body yamlItemBody) ([]byte, error) {
		comma := position+1 < len(next) || trailingComma
		if !body.kept {
			text, err := yamlFlowItemText(item)
			if err != nil {
				return nil, err
			}
			line := append(slices.Clone(indent), text...)
			if comma {
				line = append(line, ',')
			}
			return append(line, eol...), nil
		}
		parts := parsed[item]
		line := slices.Clone(parts.value)
		if comma {
			line = append(line, ',')
		}
		line = append(line, parts.rest...)
		at := item.Line - 1 - body.start
		return slices.Concat(bytes.Join(body.lines[:at], nil), line, bytes.Join(body.lines[at+1:], nil)), nil
	})
}

func splitYAMLFlowItemLine(line []byte, item *yaml.Node) (yamlFlowItemLine, bool) {
	start := item.Column - 1
	if item.Kind != yaml.ScalarNode || item.Anchor != "" || item.Style&yaml.TaggedStyle != 0 || start >= len(line) || len(bytes.TrimLeft(line[:start], " ")) != 0 {
		return yamlFlowItemLine{}, false
	}
	stop := -1
	switch item.Style {
	case yaml.DoubleQuotedStyle:
		for i := start + 1; i < len(line) && line[start] == '"'; i++ {
			if line[i] == '\\' {
				i++
			} else if line[i] == '"' {
				stop = i + 1
				break
			}
		}
	case yaml.SingleQuotedStyle:
		for i := start + 1; i < len(line) && line[start] == '\''; i++ {
			if line[i] != '\'' {
				continue
			}
			if i+1 < len(line) && line[i+1] == '\'' {
				i++
				continue
			}
			stop = i + 1
			break
		}
	case 0:
		if item.Value != "" && bytes.HasPrefix(line[start:], []byte(item.Value)) {
			stop = start + len(item.Value)
		}
	case yaml.TaggedStyle, yaml.LiteralStyle, yaml.FoldedStyle, yaml.FlowStyle:
	}
	if stop < 0 {
		return yamlFlowItemLine{}, false
	}
	rest := line[stop:]
	gap := len(rest) - len(bytes.TrimLeft(rest, " \t"))
	comma := gap < len(rest) && rest[gap] == ','
	if comma {
		rest = slices.Concat(rest[:gap], rest[gap+1:])
	}
	if !isYAMLBlankOrComment(rest) {
		return yamlFlowItemLine{}, false
	}
	return yamlFlowItemLine{value: line[:stop], rest: rest, comma: comma}, true
}

func yamlFlowItemText(item *yaml.Node) ([]byte, error) {
	data, err := yaml.Dump(&yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle, Content: []*yaml.Node{item}}, yaml.WithV3Defaults(), yaml.WithLineWidth(-1))
	if err != nil {
		return nil, err
	}
	data = bytes.TrimSpace(data)
	return data[1 : len(data)-1], nil
}

func indentYAMLLines(data []byte, width int) []byte {
	if width <= 0 {
		return data
	}
	prefix := bytes.Repeat([]byte{' '}, width)
	var out []byte
	for _, line := range bytes.SplitAfter(data, []byte{'\n'}) {
		if !isYAMLBlank(line) {
			out = append(out, prefix...)
		}
		out = append(out, line...)
	}
	return out
}

func countYAMLCommentLines(comment string) int {
	count := 0
	for line := range strings.SplitSeq(comment, "\n") {
		if strings.TrimSpace(line) != "" {
			count++
		}
	}
	return count
}

func containsYAMLBlockScalar(node *yaml.Node) bool {
	return node.Kind == yaml.ScalarNode && node.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 || slices.ContainsFunc(node.Content, containsYAMLBlockScalar)
}

func isYAMLBlank(line []byte) bool {
	return len(bytes.TrimSpace(line)) == 0
}

func isYAMLBlankOrComment(line []byte) bool {
	return isYAMLBlank(line) || isYAMLComment(line)
}

func isYAMLComment(line []byte) bool {
	return bytes.HasPrefix(bytes.TrimLeft(line, " \t"), []byte("#"))
}

func isYAMLDocumentEnd(line []byte) bool {
	line = bytes.TrimSuffix(line, []byte("\n"))
	line = bytes.TrimSuffix(line, []byte("\r"))
	if !bytes.HasPrefix(line, []byte("...")) {
		return false
	}
	rest := line[3:]
	if len(rest) == 0 {
		return true
	}
	if rest[0] != ' ' && rest[0] != '\t' {
		return false
	}
	rest = bytes.TrimLeft(rest, " \t")
	return len(rest) == 0 || rest[0] == '#'
}

// lineOffset takes a 1-based line.
func lineOffset(lines [][]byte, line int) int {
	offset := 0
	for i := 0; i < line-1 && i < len(lines); i++ {
		offset += len(lines[i])
	}
	return offset
}

func rewriteYAML(original []byte, value any, origins map[string]Location) ([]byte, error) {
	var source yaml.Node
	if err := yaml.Unmarshal(original, &source); err != nil {
		return nil, err
	}
	encoded, err := marshalValue(value, true)
	if err != nil {
		return nil, err
	}
	var target yaml.Node
	if err := target.Encode(encoded); err != nil {
		return nil, err
	}
	type pair struct{ key, value *yaml.Node }
	positions := map[sourcetext.Position]pair{}
	var collect func(*yaml.Node)
	collect = func(node *yaml.Node) {
		if node == nil {
			return
		}
		if node.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(node.Content); i += 2 {
				key, val := node.Content[i], node.Content[i+1]
				p := pair{key, val}
				positions[sourcetext.Position{Line: key.Line, Column: key.Column}] = p
				positions[sourcetext.Position{Line: val.Line, Column: val.Column}] = p
				collect(val)
			}
		} else {
			for _, child := range node.Content {
				collect(child)
			}
		}
	}
	collect(&source)
	used := map[*yaml.Node]bool{}
	copyComments := func(dst, src *yaml.Node) {
		if src == nil || used[src] {
			return
		}
		used[src] = true
		dst.HeadComment = src.HeadComment
		dst.LineComment = src.LineComment
		dst.FootComment = src.FootComment
	}
	var apply func(*yaml.Node, string)
	apply = func(node *yaml.Node, path string) {
		switch node.Kind {
		case yaml.MappingNode:
			for i := 0; i+1 < len(node.Content); i += 2 {
				key, val := node.Content[i], node.Content[i+1]
				child := Path(path, key.Value)
				if origin, ok := origins[child]; ok {
					at := origin.Key
					if at.Line == 0 {
						at = origin.Value
					}
					p := positions[at]
					copyComments(key, p.key)
					copyComments(val, p.value)
					if val.LineComment != "" && (val.Kind == yaml.MappingNode || val.Kind == yaml.SequenceNode) {
						if key.LineComment == "" {
							key.LineComment = val.LineComment
						} else {
							key.HeadComment = strings.TrimSpace(key.HeadComment + "\n" + val.LineComment)
						}
						val.LineComment = ""
					}
				}
				apply(val, child)
			}
		case yaml.DocumentNode, yaml.ScalarNode, yaml.AliasNode, yaml.StreamNode:
		case yaml.SequenceNode:
			for i, child := range node.Content {
				apply(child, Index(path, i))
			}
		}
	}
	apply(&target, "")
	var unattached []string
	var leftovers func(*yaml.Node)
	leftovers = func(node *yaml.Node) {
		if node == nil {
			return
		}
		if !used[node] {
			for _, comment := range []string{node.HeadComment, node.LineComment, node.FootComment} {
				if comment != "" {
					unattached = append(unattached, comment)
				}
			}
		}
		for _, child := range node.Content {
			leftovers(child)
		}
	}
	leftovers(&source)
	if len(unattached) > 0 {
		target.HeadComment = strings.Join(append(unattached, target.HeadComment), "\n")
	}
	indent, compact := 4, false
	if len(source.Content) > 0 && source.Content[0].Kind == yaml.MappingNode {
		indent, compact = yamlBlockIndent(bytes.SplitAfter(original, []byte{'\n'}), source.Content[0], "")
	}
	return yaml.Dump(&target, yaml.WithV3Defaults(), yaml.WithLineWidth(-1), yaml.WithIndent(indent), yaml.WithCompactSeqIndent(compact))
}
