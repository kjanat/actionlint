package parser

import (
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"

	"actionlint.kjanat.dev/v2/internal/languages/yaml/codec"
)

// flowKeyHoldsItsColon reports a plain key of a flow mapping that is followed by ":" and then
// "," or "}" or "]" without a space, such as {pull_request:}.
// GitHub reads the colon as part of the key.
func (p *Parser) flowKeyHoldsItsColon(key, value *codec.Node) bool {
	if key.Kind != codec.ScalarNode || key.Value == "" || key.Style&(codec.SingleQuotedStyle|codec.DoubleQuotedStyle) != 0 ||
		value.Kind != codec.ScalarNode || value.Tag != definition.YamlTagNull || value.Value != "" {
		return false
	}
	row := value.Line - 1
	offset, ok := p.scalarDocument.ByteOffset(row, value.Column)
	if !ok {
		return false
	}
	line := p.sourceLines[row]
	if offset >= len(line) {
		return false
	}
	// The null of a pair inside a flow sequence sits at the colon, and the null of a flow
	// mapping entry sits at the delimiter after the colon.
	colon := offset - 1
	if line[offset] == ':' {
		colon = offset
	}
	if colon < 0 || colon+1 >= len(line) || line[colon] != ':' || !strings.ContainsRune(",}]", rune(line[colon+1])) {
		return false
	}
	source := p.ScriptSource(key)
	if source == nil {
		return false
	}
	// A comment or a line break between the key and the colon ends the plain scalar.
	for r := source.ScalarEnd.Line - 1; r <= row; r++ {
		start, end := 0, len(p.sourceLines[r])
		if r == source.ScalarEnd.Line-1 {
			start, ok = p.scalarDocument.ByteOffset(r, source.ScalarEnd.Column)
			if !ok {
				return false
			}
		}
		if r == row {
			end = colon
		}
		if start > end || strings.Trim(p.sourceLines[r][start:end], " \t") != "" {
			return false
		}
	}
	return true
}

// eventMappingAsGitHubReadsIt returns the "on" mapping with each such key spelled with its colon,
// and the position of each such key.
func (p *Parser) eventMappingAsGitHubReadsIt(on *codec.Node) (*codec.Node, map[sourcetext.Position]bool) {
	read := on
	var keys map[sourcetext.Position]bool
	for i := 0; i+1 < len(on.Content); i += 2 {
		key := on.Content[i]
		if !p.flowKeyHoldsItsColon(key, on.Content[i+1]) {
			continue
		}
		if keys == nil {
			keys = map[sourcetext.Position]bool{}
			copied := *on
			copied.Content = slices.Clone(on.Content)
			read = &copied
		}
		keys[sourcetext.Position{Line: key.Line, Column: key.Column}] = true
		spelled := *key
		spelled.Value += ":"
		read.Content[i] = &spelled
	}
	return read, keys
}
