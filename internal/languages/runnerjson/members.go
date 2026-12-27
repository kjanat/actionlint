package runnerjson

import (
	"errors"
	"strings"
	"unicode"
)

type MemberCollision struct {
	First, Second string
	Offset        int64
}

// OrdinalIgnoreCaseKey does not equate non-ASCII characters with ASCII letters,
// even when Unicode uppercasing maps dotless i or long s to I or S.
func OrdinalIgnoreCaseKey(s string) string {
	return strings.Map(ordinalUpper, s)
}

func ordinalUpper(r rune) rune {
	// .NET 8 leaves lowercase Garay and Beria Erfe letters unchanged.
	if (0x10D70 <= r && r <= 0x10D85) || (0x16EBB <= r && r <= 0x16ED3) {
		return r
	}
	upper := unicode.ToUpper(r)
	if r >= 128 && upper < 128 {
		return r
	}
	return upper
}

// CompareOrdinalIgnoreCase evaluates a comparison of case keys only when it
// agrees across the case mappings measured on .NET 8.0.33 with ICU 74, 76 and 78.
func CompareOrdinalIgnoreCase(left, right string, compare func(string, string) bool) (value, known bool) {
	var minimumICU int
	key := func(r rune) rune {
		minimumICU = max(minimumICU, uppercaseICU(r))
		return ordinalUpper(r)
	}
	value = compare(strings.Map(key, left), strings.Map(key, right))
	for _, version := range []int{74, 76} {
		if minimumICU <= version {
			break
		}
		key := func(r rune) rune {
			if uppercaseICU(r) > version {
				return r
			}
			return ordinalUpper(r)
		}
		if compare(strings.Map(key, left), strings.Map(key, right)) != value {
			return false, false
		}
	}
	return value, true
}

// uppercaseICU gives the first measured profile that uppercases these letters.
// ICU 74 kept all eight unchanged; ICU 76 uppercased five.
func uppercaseICU(r rune) int {
	switch r {
	case '\u019b', '\u0264', '\u1c8a', '\ua7cd', '\ua7db':
		return 76
	case '\ua7cf', '\ua7d3', '\ua7d5':
		return 78
	default:
		return 0
	}
}

func JSONMemberCollisions(source string) []MemberCollision {
	_, collisions, err := Read(source)
	if err != nil && !errors.Is(err, ErrUnsupportedValue) {
		return nil
	}
	return collisions
}
