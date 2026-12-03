package filterpattern

import (
	"fmt"
	"strings"
	"unicode"
)

type filterPatternSegment struct {
	elements               []filterPatternElement
	openingSeparatorColumn int
	closingSeparatorColumn int
}

func (pattern parsedFilterPattern) segments() []filterPatternSegment {
	var segments []filterPatternSegment
	current := filterPatternSegment{}
	for _, element := range pattern.elements {
		if element.separatesSegments() {
			current.closingSeparatorColumn = element.column
			segments = append(segments, current)
			current = filterPatternSegment{openingSeparatorColumn: element.column}
			continue
		}
		if _, ok := element.atom.(leadingDirectoriesWildcard); ok {
			current = filterPatternSegment{openingSeparatorColumn: element.column + 2}
			continue
		}
		current.elements = append(current.elements, element)
	}
	return append(segments, current)
}

func (segment filterPatternSegment) exactLiteralText() (string, bool) {
	var text strings.Builder
	for _, element := range segment.elements {
		literal, ok := element.atom.(literalCharacter)
		if !ok || element.repetition != exactlyOnce {
			return "", false
		}
		text.WriteRune(literal.character)
	}
	return text.String(), true
}

func (segment filterPatternSegment) endsWithExactLiteral(suffix string) (int, bool) {
	suffixCharacters := []rune(suffix)
	if len(segment.elements) < len(suffixCharacters) {
		return 0, false
	}
	tail := segment.elements[len(segment.elements)-len(suffixCharacters):]
	for i, element := range tail {
		literal, ok := element.atom.(literalCharacter)
		if !ok || element.repetition != exactlyOnce || literal.character != suffixCharacters[i] {
			return 0, false
		}
	}
	return tail[0].column, true
}

type emptySegmentMessages struct{ leading, consecutive, trailing func(column int) }

func reportEmptySegments(segments []filterPatternSegment, messages emptySegmentMessages) {
	for i, segment := range segments {
		if len(segment.elements) != 0 || len(segments) == 1 {
			continue
		}
		switch {
		case i == 0 && segment.openingSeparatorColumn == 0:
			messages.leading(segment.closingSeparatorColumn)
		case i == len(segments)-1:
			messages.trailing(segment.openingSeparatorColumn)
		default:
			messages.consecutive(segment.closingSeparatorColumn)
		}
	}
}

func (parser *filterPatternParser) reportSingleCharacterClasses(pattern parsedFilterPattern) {
	for _, element := range pattern.elements {
		if class, ok := element.atom.(characterClass); ok && class.singleCharacterClosingColumn != 0 {
			parser.reportUnexpected(class.singleCharacterClosingColumn, ']', "character match []", "character match with single character is useless. simply use x instead of [x]")
		}
	}
}

func (parser *filterPatternParser) reportRepositoryFilePathProblems(pattern parsedFilterPattern) {
	if len(pattern.elements) != 0 {
		for _, element := range []filterPatternElement{pattern.elements[0], pattern.elements[len(pattern.elements)-1]} {
			if literal, ok := element.atom.(literalCharacter); ok && !literal.escaped && unicode.IsSpace(literal.character) {
				parser.reportAt(element.column, 0, "leading and trailing spaces are not allowed in glob path")
				break
			}
		}
	}
	segments := pattern.segments()
	reportEmptySegments(segments, emptySegmentMessages{
		leading: func(column int) {
			parser.report(column, "leading '/' is not allowed in glob path. paths are relative to the repository root")
		},
		consecutive: func(column int) {
			parser.report(column, "consecutive '/' are not allowed in glob path. a changed file path has no empty directory name")
		},
		trailing: func(column int) {
			parser.report(column, "trailing '/' is not allowed in glob path. paths name files, so use dir/** to match the files under dir")
		},
	})
	for _, segment := range segments {
		if text, ok := segment.exactLiteralText(); ok && (text == "." || text == "..") {
			parser.report(segment.elements[0].column, "'.' and '..' are not allowed in glob path")
		}
	}
}

const gitReferenceNameCharacterReason = "ref name cannot contain spaces, ~, ^, :, [, ?, *"

func (parser *filterPatternParser) reportInvalidGitReferenceNameCharacter(column int, character rune, why string) {
	format := "character %q is invalid for branch and tag names. %s. see `man git-check-ref-format` for more details. note that regular expression is unavailable"
	if unicode.IsPrint(character) {
		format = "character '%c' is invalid for branch and tag names. %s. see `man git-check-ref-format` for more details. note that regular expression is unavailable"
	}
	parser.report(column, fmt.Sprintf(format, character, why))
}

func (parser *filterPatternParser) reportGitReferenceNameProblems(pattern parsedFilterPattern) {
	for i, element := range pattern.elements {
		literal, ok := element.atom.(literalCharacter)
		if !ok {
			continue
		}
		switch {
		case !literal.escaped && literal.character == '\\':
			parser.reportInvalidGitReferenceNameCharacter(element.column, '\\', `only special characters [, ], ?, +, *, \, ! can be escaped with \`)
		case literal.escaped && strings.ContainsRune("[?*", literal.character),
			!literal.escaped && strings.ContainsRune(" \t~^:", literal.character):
			parser.reportInvalidGitReferenceNameCharacter(element.column, literal.character, gitReferenceNameCharacterReason)
		case literal.character == '\\':
			parser.reportInvalidGitReferenceNameCharacter(element.column, '\\', `ref name cannot contain \`)
		case literal.character < 0x20 || literal.character == 0x7f:
			parser.reportInvalidGitReferenceNameCharacter(element.column, literal.character, "ref name cannot contain ASCII control characters")
		}
		if i == 0 {
			continue
		}
		previous, current := pattern.elements[i-1], element
		previousCharacter, previousRequired := previous.requiredLiteral()
		currentCharacter, currentRequired := current.requiredLiteral()
		if !previousRequired || !currentRequired {
			continue
		}
		switch {
		case previousCharacter == '.' && currentCharacter == '.':
			parser.reportInvalidGitReferenceNameCharacter(current.column, '.', "ref name cannot contain two consecutive dots")
		case previousCharacter == '@' && currentCharacter == '{':
			parser.reportInvalidGitReferenceNameCharacter(current.column, '{', "ref name cannot contain @{")
		}
	}
	if text, ok := (filterPatternSegment{elements: pattern.elements}).exactLiteralText(); ok && text == "@" {
		parser.reportInvalidGitReferenceNameCharacter(pattern.elements[0].column, '@', "ref name cannot be @")
	}
	segments := pattern.segments()
	reportEmptySegments(segments, emptySegmentMessages{
		leading: func(column int) {
			parser.reportInvalidGitReferenceNameCharacter(column, '/', "ref name must not start with /")
		},
		consecutive: func(column int) {
			parser.reportInvalidGitReferenceNameCharacter(column, '/', "ref name cannot contain consecutive slashes")
		},
		trailing: func(column int) {
			parser.reportInvalidGitReferenceNameCharacter(column, '/', "ref name must not end with / and .")
		},
	})
	for _, segment := range segments {
		if len(segment.elements) == 0 {
			continue
		}
		if character, ok := segment.elements[0].requiredLiteral(); ok && character == '.' {
			parser.reportInvalidGitReferenceNameCharacter(segment.elements[0].column, '.', "a slash-separated component of a ref name cannot begin with .")
		}
		if column, ok := segment.endsWithExactLiteral(".lock"); ok {
			parser.reportInvalidGitReferenceNameCharacter(column, '.', "a slash-separated component of a ref name cannot end with .lock")
		}
	}
	if len(pattern.elements) != 0 {
		last := pattern.elements[len(pattern.elements)-1]
		if character, ok := last.requiredLiteral(); ok && character == '.' {
			parser.reportInvalidGitReferenceNameCharacter(last.column, '.', "ref name must not end with / and .")
		}
	}
}
