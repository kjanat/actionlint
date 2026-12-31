package byteoffset

import (
	"fmt"
	"unicode/utf8"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/languages/yaml/sourcemap"
)

type YAMLIndex struct {
	document   *sourcemap.Document
	lineStarts []int
}

func NewYAMLIndex(content string) YAMLIndex {
	if !utf8.ValidString(content) {
		return YAMLIndex{}
	}
	document := sourcemap.NewDocument(content)
	index := YAMLIndex{document, make([]int, document.LineCount())}
	end := len(content)
	for row := document.LineCount() - 1; row >= 0; row-- {
		text, ending := document.Line(row)
		end -= len(text) + len(ending)
		index.lineStarts[row] = end
	}
	return index
}

func (i YAMLIndex) Offset(p sourcetext.Position) (int, error) {
	if p.Line >= 1 && p.Line <= len(i.lineStarts) {
		if column, ok := i.document.ByteOffset(p.Line-1, p.Column); ok {
			return i.lineStarts[p.Line-1] + column, nil
		}
	}
	return 0, fmt.Errorf("source position %v is outside the document", p)
}
