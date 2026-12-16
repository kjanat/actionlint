package parser

import (
	"bytes"
	"slices"
	"strings"
	"unicode/utf8"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/languages/yaml/codec"
)

// parseYAMLPastUndeclaredAliases reads an alias to an anchor that is not declared as null and
// returns one finding for each. The YAML reader stops at the first such alias.
// The returned source holds a null in place of each such alias, and the returned tree was read from it.
func parseYAMLPastUndeclaredAliases(source []byte) (*codec.Node, []byte, []*SyntaxError, error) {
	var undeclared []*SyntaxError
	remaining := source
	for {
		root, err := codec.ParseYAML(remaining)
		if err == nil {
			return root, remaining, undeclared, nil
		}
		diagnostics := codec.LoadDiagnostics(err)
		if len(diagnostics) != 1 || !strings.HasPrefix(diagnostics[0].Message(), "unknown anchor '") {
			return nil, nil, undeclared, err
		}
		mark := diagnostics[0].Mark()
		withoutAlias, replaced := replaceAliasWithNull(remaining, mark.Line, mark.Column)
		if !replaced {
			return nil, nil, undeclared, err
		}
		undeclared = append(undeclared, HandleYAMLUnmarshalError(err)...)
		remaining = withoutAlias
	}
}

func replaceAliasWithNull(source []byte, line, column int) ([]byte, bool) {
	start := 0
	for range line - 1 {
		next := bytes.IndexByte(source[start:], '\n')
		if next < 0 {
			return nil, false
		}
		start += next + 1
	}
	for range column - 1 {
		_, size := utf8.DecodeRune(source[start:])
		if size == 0 {
			return nil, false
		}
		start += size
	}
	if start >= len(source) || source[start] != '*' {
		return nil, false
	}
	end := start + 1
	for end < len(source) && !strings.ContainsRune(" \t\r\n,[]{}", rune(source[end])) {
		end++
	}
	replacement := "~" + strings.Repeat(" ", utf8.RuneCount(source[start:end])-1)
	return slices.Concat(source[:start], []byte(replacement), source[end:]), true
}

func withoutFindingsAt(findings, reported []*SyntaxError) []*SyntaxError {
	positions := make(map[sourcetext.Position]bool, len(reported))
	for _, finding := range reported {
		positions[finding.Position] = true
	}
	return slices.DeleteFunc(findings, func(finding *SyntaxError) bool { return positions[finding.Position] })
}
