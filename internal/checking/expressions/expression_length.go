package expressions

import (
	"fmt"
	"strings"
	"unicode/utf16"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
)

// maximumExpressionLength is the longest expression the runner parses, in UTF-16 code units of the
// expression without its surrounding whitespace. GitHub rejects a longer expression when it loads
// the workflow file.
//
//   - the check: [ExpressionParser.cs, line 443]
//   - the limit: [ExpressionConstants.cs, line 32]
//
// [ExpressionParser.cs, line 443]: https://github.com/actions/runner/blob/4f3a1023d8715cf4e18d94a16429ba99901182ac/src/Sdk/Expressions/ExpressionParser.cs#L443
// [ExpressionConstants.cs, line 32]: https://github.com/actions/runner/blob/4f3a1023d8715cf4e18d94a16429ba99901182ac/src/Sdk/Expressions/ExpressionConstants.cs#L32
const maximumExpressionLength = 21000

func expressionTooLongMessage(length int) string {
	return fmt.Sprintf("the expression is %d characters long, and GitHub rejects an expression longer than %d characters when it loads the workflow", length, maximumExpressionLength)
}

func runnerExpressionLength(text string) int {
	return len(utf16.Encode([]rune(strings.TrimSpace(text))))
}

// formatCall is the format() expression the runner builds from a value that joins text and
// expressions, and it parses that expression with the same length limit.
//
//   - building the call: [TemplateReader.cs, lines 598 to 621]
//   - validating the call: [TemplateReader.cs, line 622]
//
// [TemplateReader.cs, lines 598 to 621]: https://github.com/actions/runner/blob/34c96b712197f3952e87e3c45135824c8d3b96ab/src/Sdk/WorkflowParser/ObjectTemplating/TemplateReader.cs#L598-L621
// [TemplateReader.cs, line 622]: https://github.com/actions/runner/blob/34c96b712197f3952e87e3c45135824c8d3b96ab/src/Sdk/WorkflowParser/ObjectTemplating/TemplateReader.cs#L622
type formatCall struct {
	format, arguments strings.Builder
	expressions       int
	hasText           bool
	// firstTooLong records that the first expression already exceeds the limit on its own.
	firstTooLong bool
}

func (c *formatCall) addText(text string) {
	if text == "" {
		return
	}
	c.hasText = true
	for _, r := range text {
		switch r {
		case '\'':
			c.format.WriteString("''")
		case '{':
			c.format.WriteString("{{")
		case '}':
			c.format.WriteString("}}")
		default:
			c.format.WriteRune(r)
		}
	}
}

func (c *formatCall) addExpression(inner string) {
	fmt.Fprintf(&c.format, "{%d}", c.expressions)
	c.expressions++
	c.arguments.WriteString(", ")
	c.arguments.WriteString(strings.TrimSpace(inner))
}

// joinsTextAndExpressions is false for a value that is one expression, which the runner parses
// without a format() call.
func (c *formatCall) joinsTextAndExpressions() bool {
	return c.expressions > 1 || c.expressions == 1 && c.hasText
}

func (c *formatCall) length() int {
	return runnerExpressionLength("format('" + c.format.String() + "'" + c.arguments.String() + ")")
}

func (rule *Visitor) lengthFinding(position sourcetext.Position, message string) {
	rule.errs = append(rule.errs, report{rule: "expression-syntax", code: "expression-exceeds-maximum-length", message: message, start: position})
}
