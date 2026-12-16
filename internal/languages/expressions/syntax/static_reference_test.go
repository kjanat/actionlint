package syntax

import (
	"slices"
	"testing"
)

func TestReferencePath(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		expression string
		want       []string
	}{
		{`github.event`, []string{"github", "event"}},
		{`GITHUB['Event']`, []string{"github", "event"}},
		{`matrix['a.b']`, []string{"matrix", "a.b"}},
		{`matrix.a.b`, []string{"matrix", "a", "b"}},
		{`matrix['']`, []string{"matrix", ""}},
		{`matrix[inputs.key]`, nil},
		{`matrix.*.name`, nil},
		{`fromJSON('{}')`, nil},
	} {
		t.Run(tc.expression, func(t *testing.T) {
			t.Parallel()
			node, err := NewParser().ParseExpression(NewLexer(tc.expression + "}}"))
			if err != nil {
				t.Fatal(err)
			}
			got, ok := ReferencePath(node)
			if ok != (tc.want != nil) || !slices.Equal(got, tc.want) {
				t.Fatalf("ReferencePath = %q, %t; want %q", got, ok, tc.want)
			}
		})
	}
}

func TestSpelledReferencePath(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		expression string
		want       []string
	}{
		{`env.Safe_Value`, []string{"env", "Safe_Value"}},
		{`ENV['safe_value']`, []string{"ENV", "safe_value"}},
		{`GitHub.Event.Issue`, []string{"GitHub", "Event", "Issue"}},
		{`matrix['a.b']`, []string{"matrix", "a.b"}},
		{`matrix[inputs.key]`, nil},
		{`matrix.*.name`, nil},
		{`fromJSON('{}')`, nil},
	} {
		t.Run(tc.expression, func(t *testing.T) {
			t.Parallel()
			node, err := NewParser().ParseExpression(NewLexer(tc.expression + "}}"))
			if err != nil {
				t.Fatal(err)
			}
			got, ok := SpelledReferencePath(node)
			if ok != (tc.want != nil) || !slices.Equal(got, tc.want) {
				t.Fatalf("SpelledReferencePath = %q, %t; want %q", got, ok, tc.want)
			}
		})
	}
	if got, ok := SpelledReferencePath(&VariableNode{Name: "env"}); !ok || !slices.Equal(got, []string{"env"}) {
		t.Fatalf("synthetic variable spelled as %q, %t", got, ok)
	}
}
