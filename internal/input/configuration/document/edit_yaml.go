package document

import (
	"bytes"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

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
		itemIndent := -1
		if value.Kind == yaml.SequenceNode && value.Style&yaml.FlowStyle == 0 && len(value.Content) != 0 && value.Content[len(value.Content)-1].Line <= len(lines) {
			last := lines[value.Content[len(value.Content)-1].Line-1]
			itemIndent = len(last) - len(bytes.TrimLeft(last, " "))
		}
		// Keep comments/blank lines introducing the next setting or footer.
		for end > start {
			lineStart := bytes.LastIndexByte(original[:max(start, end-1)], '\n') + 1
			raw := original[lineStart:end]
			line := bytes.TrimSpace(raw)
			if len(line) != 0 && (line[0] != '#' || itemIndent >= 0 && len(raw)-len(bytes.TrimLeft(raw, " ")) > itemIndent) && !isYAMLDocumentEnd(raw) {
				break
			}
			end = lineStart
		}
		if value.Kind == yaml.SequenceNode && len(value.Content) != 0 && containsYAMLBlockScalar(value.Content[len(value.Content)-1]) {
			for end < len(original) {
				line := original[end:]
				if newline := bytes.IndexByte(line, '\n'); newline >= 0 {
					line = line[:newline+1]
				}
				if !isYAMLBlank(line) {
					break
				}
				end += len(line)
			}
		}
		break
	}
	indent, compact := yamlBlockIndent(lines, root, member)
	dump := func(node *yaml.Node) ([]byte, error) {
		data, err := yaml.Dump(node, yaml.WithV3Defaults(), yaml.WithLineWidth(-1), yaml.WithIndent(indent), yaml.WithCompactSeqIndent(compact))
		return bytes.ReplaceAll(data, []byte("\n"), lineEnding(original)), err
	}
	if key != nil && value.Kind == yaml.SequenceNode && len(value.Content) != 0 && len(sequence.Content) != 0 {
		var data []byte
		var ok bool
		var err error
		if value.Style&yaml.FlowStyle != 0 {
			data, ok, err = spliceYAMLFlowItems(original, lines, value, sequence.Content, end)
		} else {
			data, ok, err = spliceYAMLItems(original, lines, key, value.Content, sequence.Content, end, dump)
		}
		if err != nil {
			return nil, err
		}
		if ok && yamlMemberDecodesTo(data, member, sequence) {
			return data, nil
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

func yamlMemberDecodesTo(data []byte, member string, want *yaml.Node) bool {
	var expected any
	if want.Decode(&expected) != nil {
		return false
	}
	var document yaml.Node
	if yaml.Unmarshal(data, &document) != nil || len(document.Content) == 0 {
		return false
	}
	root := document.Content[0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == member {
			var got any
			return root.Content[i+1].Decode(&got) == nil && reflect.DeepEqual(got, expected)
		}
	}
	return false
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

func lineIndexAtOffset(lines [][]byte, end int) int {
	for i, offset := 0, 0; i < len(lines); i++ {
		if offset >= end {
			return i
		}
		offset += len(lines[i])
	}
	return len(lines)
}

func spliceYAMLItems(original []byte, lines [][]byte, key *yaml.Node, items, next []*yaml.Node, end int, dump func(*yaml.Node) ([]byte, error)) ([]byte, bool, error) {
	if items[0].Line > len(lines) {
		return nil, false, nil
	}
	first := lines[items[0].Line-1]
	dash := len(first) - len(bytes.TrimLeft(first, " "))
	endLine := lineIndexAtOffset(lines, end)
	separators, starts := make([]int, len(items)), make([]int, len(items))
	index := make(map[*yaml.Node]int, len(items))
	for k, item := range items {
		lower := key.Line
		if k > 0 {
			lower = items[k-1].Line
		}
		start := item.Line - 1
		if start < lower || start >= endLine || !bytes.HasPrefix(bytes.TrimLeft(lines[start], " "), []byte("-")) {
			return nil, false, nil
		}
		remaining := countYAMLCommentLines(item.HeadComment)
		if k > 0 {
			remaining += countYAMLCommentLines(items[k-1].FootComment)
		}
		for ; remaining > 0 && start > lower && isYAMLComment(lines[start-1]); remaining-- {
			start--
		}
		separator := start
		if k > 0 && !containsYAMLBlockScalar(items[k-1]) {
			for separator > lower && isYAMLBlank(lines[separator-1]) {
				separator--
			}
		}
		separators[k], starts[k], index[item] = separator, start, k
	}
	out := bytes.Join(lines[key.Line-1:separators[0]], nil)
	for position, item := range next {
		var chunk []byte
		if k, kept := index[item]; kept {
			stop := endLine
			if k+1 < len(items) {
				stop = separators[k+1]
			}
			if position > 0 {
				out = append(out, bytes.Join(lines[separators[k]:starts[k]], nil)...)
			}
			chunk = bytes.Join(lines[starts[k]:stop], nil)
		} else {
			entry := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{
				{Kind: yaml.ScalarNode, Tag: "!!str", Value: key.Value},
				{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{item}},
			}}
			data, err := dump(entry)
			if err != nil {
				return nil, true, err
			}
			chunk = data[bytes.IndexByte(data, '\n')+1:]
			chunk = shiftYAMLLines(chunk, dash-(len(chunk)-len(bytes.TrimLeft(chunk, " "))))
		}
		if !bytes.HasSuffix(out, []byte("\n")) {
			out = append(out, lineEnding(original)...)
		}
		out = append(out, chunk...)
	}
	return splice(original, lineOffset(lines, key.Line), end, out), true, nil
}

type yamlFlowEntry struct {
	lead, body, mid, trail []byte
	leadAtLineStart, comma bool
}

func spliceYAMLFlowItems(original []byte, lines [][]byte, sequence *yaml.Node, next []*yaml.Node, end int) ([]byte, bool, error) {
	items := sequence.Content
	start, ok := yamlNodeOffset(lines, sequence)
	if !ok {
		return nil, false, nil
	}
	open, ok := skipYAMLNodeProperties(original, start, sequence)
	if !ok || open >= end || original[open] != '[' {
		return nil, false, nil
	}
	var openTrail []byte
	entries := make([]yamlFlowEntry, len(items))
	index := make(map[*yaml.Node]int, len(items))
	cursor := open + 1
	for k, item := range items {
		itemStart, ok := yamlNodeOffset(lines, item)
		if !ok || itemStart >= end || scanYAMLFlowGap(original, cursor) != itemStart {
			return nil, false, nil
		}
		valueStart, ok := skipYAMLNodeProperties(original, itemStart, item)
		if !ok {
			return nil, false, nil
		}
		bodyEnd, ok := yamlFlowNodeEnd(original, valueStart, item)
		if !ok || bodyEnd >= end {
			return nil, false, nil
		}
		trail, lead := splitYAMLFlowGap(original[cursor:itemStart])
		if k == 0 {
			openTrail = trail
		} else {
			entries[k-1].trail = trail
		}
		comma := scanYAMLFlowGap(original, bodyEnd)
		entry := yamlFlowEntry{lead: lead, body: original[itemStart:bodyEnd], leadAtLineStart: len(trail) != 0}
		switch {
		case comma < end && original[comma] == ',':
			entry.comma, entry.mid, cursor = true, original[bodyEnd:comma], comma+1
		case k+1 < len(items):
			return nil, false, nil
		default:
			cursor = bodyEnd
		}
		entries[k], index[item] = entry, k
	}
	closing := scanYAMLFlowGap(original, cursor)
	if closing >= end || original[closing] != ']' {
		return nil, false, nil
	}
	lastTrail, closeLead := splitYAMLFlowGap(original[cursor:closing])
	entries[len(entries)-1].trail = lastTrail
	var indentation []byte
	multiline := len(lastTrail) != 0
	separator := []byte(" ")
	for k, entry := range entries {
		switch {
		case entry.leadAtLineStart:
			multiline = true
			if indentation == nil {
				indentation = entry.lead[bytes.LastIndexByte(entry.lead, '\n')+1:]
			}
		case k > 0:
			separator = entry.lead
		}
	}
	eol := lineEnding(original)
	newline := []byte("\n")
	out := slices.Clone(openTrail)
	for position, item := range next {
		var entry yamlFlowEntry
		if k, kept := index[item]; kept {
			entry = entries[k]
			switch {
			case entry.leadAtLineStart:
			case position == 0:
				entry.lead, entry.leadAtLineStart = entries[0].lead, entries[0].leadAtLineStart
			case k == 0:
				entry.lead = separator
			}
		} else {
			text, err := yamlFlowItemText(item)
			if err != nil {
				return nil, true, err
			}
			entry = yamlFlowEntry{lead: indentation, body: text, leadAtLineStart: multiline}
			switch {
			case multiline:
				entry.trail = eol
			case position > 0:
				entry.lead = separator
			}
		}
		if entry.leadAtLineStart && !bytes.HasSuffix(out, newline) {
			out = append(out, eol...)
		} else if !entry.leadAtLineStart && bytes.HasSuffix(out, newline) {
			entry.lead = indentation
		}
		out = append(out, entry.lead...)
		out = append(out, entry.body...)
		switch {
		case position+1 < len(next) || entries[len(entries)-1].comma:
			if entry.comma {
				out = append(out, entry.mid...)
			}
			out = append(out, ',')
		case entry.comma:
			out = append(out, entry.mid[:bytes.LastIndexByte(entry.mid, '\n')+1]...)
		}
		out = append(out, entry.trail...)
	}
	if len(lastTrail) != 0 && !bytes.HasSuffix(out, newline) {
		out = append(out, eol...)
	}
	out = append(out, closeLead...)
	return splice(original, open+1, closing, out), true, nil
}

func yamlNodeOffset(lines [][]byte, node *yaml.Node) (int, bool) {
	if node.Line < 1 || node.Line > len(lines) || node.Column < 1 {
		return 0, false
	}
	line := lines[node.Line-1]
	at := 0
	for column := 1; column < node.Column; column++ {
		if at >= len(line) {
			return 0, false
		}
		_, size := utf8.DecodeRune(line[at:])
		at += size
	}
	return lineOffset(lines, node.Line) + at, true
}

func skipYAMLNodeProperties(data []byte, at int, node *yaml.Node) (int, bool) {
	for at < len(data) && (data[at] == '&' || data[at] == '!') {
		if data[at] == '&' {
			if node.Anchor == "" || !bytes.HasPrefix(data[at+1:], []byte(node.Anchor)) {
				return 0, false
			}
			at += 1 + len(node.Anchor)
		} else {
			for at < len(data) && !isYAMLFlowSpace(data[at]) {
				at++
			}
		}
		if at >= len(data) || !isYAMLFlowSpace(data[at]) {
			return 0, false
		}
		for at < len(data) && (data[at] == ' ' || data[at] == '\t') {
			at++
		}
	}
	return at, at < len(data)
}

func yamlFlowNodeEnd(data []byte, at int, node *yaml.Node) (int, bool) {
	switch node.Kind {
	case yaml.ScalarNode:
		switch {
		case node.Style&yaml.DoubleQuotedStyle != 0 && data[at] == '"':
			return skipYAMLQuoted(data, at)
		case node.Style&yaml.SingleQuotedStyle != 0 && data[at] == '\'':
			return skipYAMLQuoted(data, at)
		case node.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle|yaml.LiteralStyle|yaml.FoldedStyle) == 0 && node.Value != "":
			stop := scanYAMLPlainFlowScalar(data, at)
			if strings.Join(strings.Fields(string(data[at:stop])), " ") == strings.Join(strings.Fields(node.Value), " ") {
				return stop, true
			}
		}
	case yaml.AliasNode:
		if bytes.HasPrefix(data[at:], []byte("*"+node.Value)) {
			return at + 1 + len(node.Value), true
		}
	case yaml.MappingNode, yaml.SequenceNode:
		if node.Style&yaml.FlowStyle != 0 && (data[at] == '[' || data[at] == '{') {
			return matchYAMLFlowBracket(data, at)
		}
	case yaml.DocumentNode, yaml.StreamNode:
	}
	return 0, false
}

func scanYAMLPlainFlowScalar(data []byte, at int) int {
	stop := at
	for i := at; i < len(data); i++ {
		c := data[i]
		switch {
		case strings.IndexByte(",[]{}", c) >= 0,
			c == '#' && i > at && isYAMLFlowSpace(data[i-1]),
			c == ':' && (i+1 == len(data) || isYAMLFlowSpace(data[i+1]) || strings.IndexByte(",[]{}", data[i+1]) >= 0):
			return stop
		case !isYAMLFlowSpace(c):
			stop = i + 1
		}
	}
	return stop
}

func skipYAMLQuoted(data []byte, at int) (int, bool) {
	quote := data[at]
	for i := at + 1; i < len(data); i++ {
		switch {
		case quote == '"' && data[i] == '\\':
			i++
		case data[i] == quote && quote == '\'' && i+1 < len(data) && data[i+1] == '\'':
			i++
		case data[i] == quote:
			return i + 1, true
		}
	}
	return 0, false
}

func matchYAMLFlowBracket(data []byte, at int) (int, bool) {
	depth := 0
	for i := at; i < len(data); i++ {
		switch c := data[i]; c {
		case '[', '{':
			depth++
		case ']', '}':
			depth--
			if depth == 0 {
				return i + 1, true
			}
		case '"', '\'':
			if i > at && strings.IndexByte(" \t\r\n[{,:", data[i-1]) < 0 {
				continue
			}
			end, ok := skipYAMLQuoted(data, i)
			if !ok {
				return 0, false
			}
			i = end - 1
		case '#':
			if isYAMLFlowSpace(data[i-1]) {
				for i < len(data) && data[i] != '\n' {
					i++
				}
			}
		}
	}
	return 0, false
}

func scanYAMLFlowGap(data []byte, at int) int {
	for at < len(data) {
		switch {
		case isYAMLFlowSpace(data[at]):
			at++
		case data[at] == '#':
			for at < len(data) && data[at] != '\n' {
				at++
			}
		default:
			return at
		}
	}
	return at
}

func splitYAMLFlowGap(gap []byte) (trail, lead []byte) {
	if newline := bytes.IndexByte(gap, '\n'); newline >= 0 {
		return gap[:newline+1], gap[newline+1:]
	}
	return nil, gap
}

func isYAMLFlowSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n'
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

func shiftYAMLLines(data []byte, width int) []byte {
	if width >= 0 {
		return indentYAMLLines(data, width)
	}
	var out []byte
	for _, line := range bytes.SplitAfter(data, []byte{'\n'}) {
		trimmed := bytes.TrimLeft(line, " ")
		out = append(out, line[min(-width, len(line)-len(trimmed)):]...)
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
