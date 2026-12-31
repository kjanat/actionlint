package syntax

import "strings"

// VisitEmbedded visits every node of the ${{ }} expressions in text. It stops at a syntax error and returns false.
func VisitEmbedded(text string, visit func(Node)) (complete bool) {
	for {
		start := strings.Index(text, "${{")
		if start < 0 {
			return true
		}
		text = text[start+3:]
		lexer := NewLexer(text)
		expr, err := NewParser().ParseExpression(lexer)
		if err != nil {
			return false
		}
		Visit(expr, func(node, _ Node, entering bool) {
			if entering {
				visit(node)
			}
		})
		text = text[lexer.Offset():]
	}
}
