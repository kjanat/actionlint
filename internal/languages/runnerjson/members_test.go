package runnerjson_test

import (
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
