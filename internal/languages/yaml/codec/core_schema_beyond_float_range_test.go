package codec

import (
	"strings"
	"testing"
)

var digitsBeyondTheFloatRange = strings.Repeat("9", 400)

func TestPlainNumberBeyondTheFloatRangeKeepsItsCoreSchemaTag(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		scalar, tag string
	}{
		{digitsBeyondTheFloatRange, "!!int"},
		{"+" + digitsBeyondTheFloatRange, "!!int"},
		{"-" + digitsBeyondTheFloatRange, "!!int"},
		{digitsBeyondTheFloatRange + ".12", "!!float"},
		{"1e400", "!!float"},
		{"-1e400", "!!float"},
		{"'" + digitsBeyondTheFloatRange + "'", "!!str"},
		{"!!str " + digitsBeyondTheFloatRange, "!!str"},
		{"0x" + digitsBeyondTheFloatRange, "!!str"},
	} {
		root, err := ParseYAML([]byte("n: " + tc.scalar + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		if got := root.Content[0].Content[1].Tag; got != tc.tag {
			t.Errorf("tag of %.20s = %q, want %q", tc.scalar, got, tc.tag)
		}
	}
}

func TestPlainNumberBeyondTheFloatRangeDecodesIntoAString(t *testing.T) {
	t.Parallel()
	root, err := ParseYAML([]byte("n: " + digitsBeyondTheFloatRange + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	session, cursor, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	var target struct {
		N string `yaml:"n"`
	}
	if err := session.Finish(cursor.Decode(&target)); err != nil {
		t.Fatal(err)
	}
	if target.N != digitsBeyondTheFloatRange {
		t.Errorf("decoded %.20s, want the digits", target.N)
	}
}
