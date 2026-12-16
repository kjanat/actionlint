package syntax

import (
	"strings"
	"unicode/utf8"
)

// ConditionSource unwraps a single string literal and defaults blank conditions to success().
func ConditionSource(source string) string {
	if literal := LiteralExpressionValue(source); literal != nil {
		source = *literal
	}
	if strings.TrimSpace(source) == "" {
		return "success()"
	}
	return source
}

// ParseConditionExpression folds the original template once. The offset refers to
// the original expression when possible. A nil expression and error indicate a
// template with surrounding text.
func ParseConditionExpression(source string) (Node, *SyntaxError, int) {
	if LiteralExpressionValue(source) != nil || !ContainsExpression(source) {
		folded := ConditionSource(source) + "}}"
		lex := NewLexer(folded)
		parser := NewParser()
		expr, err := parser.ParseExpression(lex)
		if err != nil && err.EndOffset > len(folded)-2 {
			// The closing delimiter is synthetic for a bare condition.
			err.EndOffset = len(folded) - 2
			if err.Offset > err.EndOffset {
				body := folded[:err.EndOffset]
				err.Offset = err.EndOffset
				err.Position.Line = strings.Count(body, "\n") + 1
				err.Position.Column = utf8.RuneCountInString(body[strings.LastIndexByte(body, '\n')+1:]) + 1
			}
		}
		if err == nil && lex.Offset() != len(folded) {
			closingBraces := *parser.cur
			return nil, issueAtToken(closingBraces, locatedWithinExpression("unexpected trailing text in condition", folded, closingBraces.Offset)), 0
		}
		return expr, err, 0
	}
	if !strings.HasPrefix(source, "${{") {
		return nil, nil, 0
	}
	lex := NewLexer(source[3:])
	expr, err := NewParser().ParseExpression(lex)
	if err == nil && lex.Offset() != len(source)-3 {
		return nil, nil, 0
	}
	return expr, err, 3
}

func ContainsExpression(s string) bool {
	i := strings.Index(s, "${{")
	return i >= 0 && i < strings.Index(s, "}}")
}
