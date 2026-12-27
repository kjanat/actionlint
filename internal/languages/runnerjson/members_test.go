package runnerjson_test

import (
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/languages/runnerjson"
)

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

func TestCompareOrdinalIgnoreCase(t *testing.T) {
	t.Parallel()
	for _, pair := range []struct{ upper, lower string }{
		{"\ua7dc", "\u019b"},
		{"\ua7cb", "\u0264"},
		{"\u1c89", "\u1c8a"},
		{"\ua7cc", "\ua7cd"},
		{"\ua7da", "\ua7db"},
		{"\ua7ce", "\ua7cf"},
		{"\ua7d2", "\ua7d3"},
		{"\ua7d4", "\ua7d5"},
	} {
		for _, compare := range []func(string, string) bool{strings.Contains, strings.HasPrefix, strings.HasSuffix} {
			if _, known := runnerjson.CompareOrdinalIgnoreCase(pair.upper, pair.lower, compare); known {
				t.Errorf("comparison of %U and %U was treated as constant", []rune(pair.upper), []rune(pair.lower))
			}
		}
	}
	for _, tc := range []struct {
		left, right string
		want        bool
	}{
		{"\ua7d3xX", "Xx", true},
		{"\ua7d3aaa", "bbb", false},
		{"\ua7d3", "\ua7d3", true},
		{"\U00010d70", "\U00010d50", false},
		{"café", "É", true},
	} {
		if got, known := runnerjson.CompareOrdinalIgnoreCase(tc.left, tc.right, strings.Contains); !known || got != tc.want {
			t.Errorf("contains(%q, %q) = %v, known %v; want %v", tc.left, tc.right, got, known, tc.want)
		}
	}
}
