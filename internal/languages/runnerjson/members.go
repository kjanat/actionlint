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
	return strings.Map(func(r rune) rune {
		// Runner 2.338.2 keeps these lowercase forms distinct from their capitals.
		switch r {
		case '\ua7cf', '\ua7d3', '\ua7d5':
			return r
		}
		// The runner also leaves lowercase Garay and Beria Erfe unchanged.
		if (0x10D70 <= r && r <= 0x10D85) || (0x16EBB <= r && r <= 0x16ED3) {
			return r
		}
		upper := unicode.ToUpper(r)
		if r >= 128 && upper < 128 {
			return r
		}
		return upper
	}, s)
}

func JSONMemberCollisions(source string) []MemberCollision {
	_, collisions, err := Read(source)
	if err != nil && !errors.Is(err, ErrUnsupportedValue) {
		return nil
	}
	return collisions
}
