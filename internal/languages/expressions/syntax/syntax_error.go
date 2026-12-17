package syntax

import (
	"fmt"
	"strings"
	"unicode/utf16"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
)

type SyntaxError struct {
	Message           string
	Offset, EndOffset int
	Position          sourcetext.Position
	// Unclosed marks an expression or a string literal that runs to the end of its text. GitHub
	// reports that at the start of the YAML value.
	Unclosed bool
}

func (issue *SyntaxError) Error() string {
	return fmt.Sprintf("%d:%d:%d: %s", issue.Position.Line, issue.Position.Column, issue.Offset, issue.Message)
}

func (issue *SyntaxError) String() string { return issue.Error() }

func (issue *SyntaxError) detached() *SyntaxError {
	if issue == nil {
		return nil
	}
	detached := *issue
	return &detached
}

func issueAtToken(token Token, message string) *SyntaxError {
	return &SyntaxError{Message: message, Offset: token.Offset, EndOffset: token.Offset + len(token.Value), Position: token.Position}
}

// GitHub names the place of a syntax error as a position within the expression, counted from 1
// at its first character that is no white space, in UTF-16 code units.
func locatedWithinExpression(message, source string, offset int) string {
	leading := len(source) - len(strings.TrimLeft(source, " \t\r\n"))
	position := 1
	if offset > leading {
		position += len(utf16.Encode([]rune(source[leading:offset])))
	}
	return fmt.Sprintf("%s. located at position %d within the expression", message, position)
}
