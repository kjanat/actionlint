package runnerjson_test

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/languages/runnerjson"
)

func TestOrdinalIgnoreCaseKeyRunnerCasePairs(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		upper, lower string
		equal        bool
	}{
		{"\ua7ce", "\ua7cf", false},
		{"\ua7d2", "\ua7d3", false},
		{"\ua7d4", "\ua7d5", false},
		{"\ua7dc", "\u019b", true},
		{"\ua7cb", "\u0264", true},
		{"\u1c89", "\u1c8a", true},
		{"\ua7cc", "\ua7cd", true},
		{"\ua7da", "\ua7db", true},
	} {
		upper := runnerjson.OrdinalIgnoreCaseKey(tc.upper)
		lower := runnerjson.OrdinalIgnoreCaseKey(tc.lower)
		if (upper == lower) != tc.equal {
			t.Errorf("runner keys of %q and %q: %q and %q, want equality %t", tc.upper, tc.lower, upper, lower, tc.equal)
		}
	}
}

func TestOrdinalIgnoreCaseKey(t *testing.T) {
	t.Parallel()
	if got := runnerjson.OrdinalIgnoreCaseKey("aéσıſ"); got != "AÉΣıſ" {
		t.Errorf("got %q, want AÉΣıſ", got)
	}

	// On Linux with ICU 78.1, .NET 8.0.33 keeps these pairs distinct.
	// See https://github.com/kjanat/actionlint/issues/615.
	for _, block := range []struct {
		capital, small rune
		count          int
	}{
		{0x10D50, 0x10D70, 22},
		{0x16EA0, 0x16EBB, 25},
	} {
		for i := range block.count {
			upper, lower := block.capital+rune(i), block.small+rune(i)
			if runnerjson.OrdinalIgnoreCaseKey(string(upper)) == runnerjson.OrdinalIgnoreCaseKey(string(lower)) {
				t.Errorf("%U and %U have the same key", upper, lower)
			}
		}
	}
}
