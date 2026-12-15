// Package filterpattern implements https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#filter-pattern-cheat-sheet.
package filterpattern

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

type FilterPatternKind int

const (
	GitReferenceNameFilterPattern FilterPatternKind = iota + 1
	RepositoryFilePathFilterPattern
	WorkflowNameFilterPattern
)

type FilterPatternProblem struct {
	Message string
	Column  int
}

type MatchableFilterPattern struct {
	negated    bool
	expression *regexp.Regexp
}

func (pattern MatchableFilterPattern) Negated() bool { return pattern.negated }

func (pattern MatchableFilterPattern) MatchString(value string) bool {
	return pattern.expression.MatchString(value)
}

func ParseFilterPattern(text string, kind FilterPatternKind) (*MatchableFilterPattern, []FilterPatternProblem) {
	if text == "" {
		return nil, []FilterPatternProblem{{"glob pattern cannot be empty", 0}}
	}
	parser := filterPatternParser{characters: []rune(text), acceptsLineBreaks: kind == RepositoryFilePathFilterPattern}
	parsed := parser.parse()
	switch kind {
	case GitReferenceNameFilterPattern:
		parser.reportGitReferenceNameProblems(parsed)
	case RepositoryFilePathFilterPattern:
		parser.reportRepositoryFilePathProblems(parsed)
	case WorkflowNameFilterPattern:
	}
	if len(parser.problems) != 0 {
		slices.SortStableFunc(parser.problems, func(a, b locatedFilterPatternProblem) int { return cmp.Compare(a.offset, b.offset) })
		problems := make([]FilterPatternProblem, len(parser.problems))
		for i, located := range parser.problems {
			problems[i] = located.FilterPatternProblem
		}
		return nil, problems
	}
	return &MatchableFilterPattern{negated: parsed.negated, expression: parsed.compileMatchingExpression()}, nil
}

type parsedFilterPattern struct {
	negated  bool
	elements []filterPatternElement
}

type elementRepetition int

const (
	exactlyOnce elementRepetition = iota
	zeroOrOnce
	oneOrMore
)

type filterPatternElement struct {
	atom       filterPatternAtom
	repetition elementRepetition
	column     int
}

type filterPatternAtom interface {
	appendMatchingExpression(*strings.Builder)
}

type literalCharacter struct {
	character rune
	escaped   bool
}

type characterClass struct {
	negated bool
	members []characterRange
}

type characterRange struct{ first, last rune }

type singleSegmentWildcard struct{}

type anyCharacterWildcard struct{}

func (literal literalCharacter) appendMatchingExpression(out *strings.Builder) {
	out.WriteString(regexp.QuoteMeta(string(literal.character)))
}

func (class characterClass) appendMatchingExpression(out *strings.Builder) {
	out.WriteByte('[')
	if class.negated {
		out.WriteByte('^')
	}
	for _, member := range class.members {
		out.WriteRune(member.first)
		if member.last != member.first {
			out.WriteByte('-')
			out.WriteRune(member.last)
		}
	}
	out.WriteByte(']')
}

func (singleSegmentWildcard) appendMatchingExpression(out *strings.Builder) {
	out.WriteString("[^/]*")
}

func (anyCharacterWildcard) appendMatchingExpression(out *strings.Builder) {
	out.WriteString(".*")
}

func (pattern parsedFilterPattern) compileMatchingExpression() *regexp.Regexp {
	var out strings.Builder
	out.WriteString("(?s)^")
	for _, element := range pattern.elements {
		element.atom.appendMatchingExpression(&out)
		switch element.repetition {
		case exactlyOnce:
		case zeroOrOnce:
			out.WriteByte('?')
		case oneOrMore:
			out.WriteByte('+')
		}
	}
	out.WriteByte('$')
	return regexp.MustCompile(out.String())
}

func (element filterPatternElement) requiredLiteral() (rune, bool) {
	literal, ok := element.atom.(literalCharacter)
	if !ok || element.repetition == zeroOrOnce {
		return 0, false
	}
	return literal.character, true
}

func (element filterPatternElement) separatesSegments() bool {
	character, ok := element.requiredLiteral()
	return ok && character == '/'
}

type locatedFilterPatternProblem struct {
	FilterPatternProblem
	offset int
}

type filterPatternParser struct {
	characters               []rune
	position                 int
	patternBodyStartPosition int
	problems                 []locatedFilterPatternProblem
	// GitHub loads a line break in a path pattern, and Git allows one in a file name.
	acceptsLineBreaks bool
}

func (parser *filterPatternParser) report(column int, message string) {
	parser.reportAt(column, column, message)
}

func (parser *filterPatternParser) reportAt(offset, column int, message string) {
	parser.problems = append(parser.problems, locatedFilterPatternProblem{FilterPatternProblem{message, column}, offset})
}

const endOfPattern rune = -1

func (parser *filterPatternParser) reportUnexpected(column int, character rune, what, why string) {
	parser.reportUnexpectedAt(column, column, character, what, why)
}

func (parser *filterPatternParser) reportUnexpectedAt(offset, column int, character rune, what, why string) {
	unexpected := "unexpected EOF"
	if character != endOfPattern {
		unexpected = fmt.Sprintf("unexpected character %q", character)
	}
	while := ""
	if what != "" {
		while = " while checking " + what
	}
	parser.reportAt(offset, column, fmt.Sprintf("invalid glob pattern. %s%s. %s", unexpected, while, why))
}

func (parser *filterPatternParser) peek() (rune, bool) {
	if parser.position >= len(parser.characters) {
		return 0, false
	}
	return parser.characters[parser.position], true
}

func (parser *filterPatternParser) next() (rune, int) {
	character := parser.characters[parser.position]
	parser.position++
	return character, parser.position
}

const escapableFilterPatternCharacters = `[]?*+\!`

func (parser *filterPatternParser) parse() parsedFilterPattern {
	var pattern parsedFilterPattern
	if parser.characters[0] == '!' {
		pattern.negated = true
		parser.position = 1
		parser.patternBodyStartPosition = 1
		if len(parser.characters) == 1 {
			parser.reportUnexpected(1, '!', "! at first character (negate pattern)", "at least one character must follow !")
			return pattern
		}
	}
	for parser.position < len(parser.characters) {
		character, column := parser.next()
		switch character {
		case '\\':
			if escaped, ok := parser.peek(); ok && strings.ContainsRune(escapableFilterPatternCharacters, escaped) {
				_, column = parser.next()
				pattern.elements = append(pattern.elements, filterPatternElement{atom: literalCharacter{escaped, true}, column: column})
			} else {
				pattern.elements = append(pattern.elements, filterPatternElement{atom: literalCharacter{'\\', false}, column: column})
			}
		case '?', '+':
			parser.applyRepetition(&pattern, character, column)
		case '*':
			pattern.elements = append(pattern.elements, filterPatternElement{atom: parser.parseWildcard(), column: column})
		case '[':
			pattern.elements = append(pattern.elements, filterPatternElement{atom: parser.parseCharacterClass(), column: column})
		case '\r', '\n':
			if parser.acceptsLineBreaks {
				pattern.elements = append(pattern.elements, filterPatternElement{atom: literalCharacter{character, false}, column: column})
				continue
			}
			if following, ok := parser.peek(); character == '\r' && ok && following == '\n' {
				character, _ = parser.next()
			}
			parser.reportUnexpectedAt(column, 0, character, "", "newline cannot be contained")
		default:
			pattern.elements = append(pattern.elements, filterPatternElement{atom: literalCharacter{character, false}, column: column})
		}
	}
	if len(pattern.elements) == 0 && len(parser.problems) == 0 {
		parser.report(len(parser.characters), "a leading + is ignored, so a pattern of only + matches nothing")
	}
	return pattern
}

func (parser *filterPatternParser) applyRepetition(pattern *parsedFilterPattern, character rune, column int) {
	what := "special character ? (zero or one)"
	repetition := zeroOrOnce
	if character == '+' {
		what = "special character + (one or more)"
		repetition = oneOrMore
	}
	if len(pattern.elements) == 0 && column-1 == parser.patternBodyStartPosition {
		if repetition == zeroOrOnce {
			pattern.elements = append(pattern.elements, filterPatternElement{atom: anyCharacterWildcard{}, column: column})
		}
		return
	}
	if len(pattern.elements) != 0 {
		previous := &pattern.elements[len(pattern.elements)-1]
		switch previous.atom.(type) {
		case literalCharacter, characterClass:
			if previous.repetition == exactlyOnce {
				previous.repetition = repetition
				return
			}
		}
	}
	parser.reportUnexpected(column, character, what, "the preceding character must not be special character")
}

func (parser *filterPatternParser) parseWildcard() filterPatternAtom {
	if following, ok := parser.peek(); !ok || following != '*' {
		return singleSegmentWildcard{}
	}
	parser.next()
	if following, ok := parser.peek(); ok && following == '/' {
		parser.next()
	}
	return anyCharacterWildcard{}
}

func (parser *filterPatternParser) reportMissingClassEnd() {
	parser.reportUnexpected(len(parser.characters), endOfPattern, "end of character match []", "missing ]")
}

func (parser *filterPatternParser) parseCharacterClass() characterClass {
	class := characterClass{}
	if following, ok := parser.peek(); ok && following == '^' {
		parser.next()
		class.negated = true
	}
	if following, ok := parser.peek(); ok && following == ']' {
		_, column := parser.next()
		parser.reportUnexpected(column, ']', "content of character match []", "character match must not be empty")
		return class
	}
	for {
		first, ok := parser.peek()
		if !ok {
			parser.reportMissingClassEnd()
			return class
		}
		_, firstColumn := parser.next()
		if first == ']' {
			return class
		}
		if dash, ok := parser.peek(); !ok || dash != '-' {
			if !isASCIIAlphanumeric(first) {
				parser.reportUnexpected(firstColumn, first, "character match []", "character match can only contain the alphanumeric characters a-z, A-Z and 0-9, ranges of them, and ^ as its first character")
			}
			class.members = append(class.members, characterRange{first, first})
			continue
		}
		parser.next()
		last, ok := parser.peek()
		if !ok {
			parser.reportMissingClassEnd()
			return class
		}
		_, lastColumn := parser.next()
		if last == ']' {
			parser.reportUnexpected(lastColumn, ']', "character range in []", "end of range is missing")
			return class
		}
		switch {
		case !rangeEndsShareCharacterFamily(first, last):
			parser.reportUnexpected(lastColumn, last, "character range in []", fmt.Sprintf("range %c-%c must start and end with two letters or two digits", first, last))
		case first > last:
			parser.reportUnexpected(lastColumn, last, "character range in []", fmt.Sprintf("start of range %q (%d) is larger than end of range %q (%d)", first, first, last, last))
		}
		class.members = append(class.members, characterRange{first, last})
	}
}

func isASCIILetter(character rune) bool {
	return character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z'
}

func isASCIIDigit(character rune) bool { return character >= '0' && character <= '9' }

func isASCIIAlphanumeric(character rune) bool {
	return isASCIILetter(character) || isASCIIDigit(character)
}

func rangeEndsShareCharacterFamily(first, last rune) bool {
	return isASCIILetter(first) && isASCIILetter(last) || isASCIIDigit(first) && isASCIIDigit(last)
}
