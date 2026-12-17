package syntax

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

func TestParseExpressionSyntaxOK(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		what     string
		input    string
		expected Node
	}{
		{
			what:     "null literal",
			input:    "null",
			expected: &NullNode{},
		},
		{
			what:     "boolean literal true",
			input:    "true",
			expected: &BoolNode{Value: true},
		},
		{
			what:     "boolean literal false",
			input:    "false",
			expected: &BoolNode{Value: false},
		},
		{
			what:     "integer literal",
			input:    "711",
			expected: &IntNode{Value: 711},
		},
		// On github.com, `${{ 99999999999 }}` printed 99999999999.
		{
			what:     "integer literal above the 32-bit range",
			input:    "99999999999",
			expected: &FloatNode{Value: 99999999999},
		},
		{
			what:     "integer literal above the 64-bit range",
			input:    "99999999999999999999",
			expected: &FloatNode{Value: 99999999999999999999},
		},
		{
			what:     "negative integer literal",
			input:    "-10",
			expected: &IntNode{Value: -10},
		},
		{
			what:     "zero integer literal",
			input:    "0",
			expected: &IntNode{Value: 0},
		},
		{
			what:     "hex integer literal",
			input:    "0x1f",
			expected: &IntNode{Value: 0x1f},
		},
		{
			what:     "hex integer zero",
			input:    "0x0",
			expected: &IntNode{Value: 0x0},
		},
		{
			what:     "float literal",
			input:    "1234.567",
			expected: &FloatNode{Value: 1234.567},
		},
		{
			what:     "float literal smaller than 1",
			input:    "0.567",
			expected: &FloatNode{Value: 0.567},
		},
		{
			what:     "float literal zero",
			input:    "0.0",
			expected: &FloatNode{Value: 0.0},
		},
		{
			what:     "negative float literal",
			input:    "-1234.567",
			expected: &FloatNode{Value: -1234.567},
		},
		{
			what:     "float literal with exponent part",
			input:    "12e3",
			expected: &FloatNode{Value: 12e3},
		},
		{
			what:     "float literal with negative exponent part",
			input:    "-99e-1",
			expected: &FloatNode{Value: -99e-1},
		},
		{
			what:     "float literal with fraction and exponent part",
			input:    "1.2e3",
			expected: &FloatNode{Value: 1.2e3},
		},
		{
			what:     "float literal with fraction and negative exponent part",
			input:    "-0.123e-12",
			expected: &FloatNode{Value: -0.123e-12},
		},
		{
			what:     "float literal with positive exponent part",
			input:    "99e+1",
			expected: &FloatNode{Value: 99e+1},
		},
		{
			what:     "float literal with fraction and positive exponent part",
			input:    "0.123e+12",
			expected: &FloatNode{Value: 0.123e+12},
		},
		{
			what:     "float literal with zero-padded exponent part",
			input:    "1e01",
			expected: &FloatNode{Value: 1e01},
		},
		{
			what:     "float zero value with exponent part",
			input:    "0e3",
			expected: &FloatNode{Value: 0e3},
		},
		{
			what:     "string literal",
			input:    "'hello, world'",
			expected: &StringNode{Value: "hello, world"},
		},
		{
			what:     "empty string literal",
			input:    "''",
			expected: &StringNode{Value: ""},
		},
		{
			what:     "string literal with escapes",
			input:    "'''hello''world'''",
			expected: &StringNode{Value: "'hello'world'"},
		},
		{
			what:     "string literal with non-ascii chars",
			input:    "'こんにちは＼(^o^)／世界😊'",
			expected: &StringNode{Value: "こんにちは＼(^o^)／世界😊"},
		},
		{
			what:     "variable",
			input:    "github",
			expected: &VariableNode{Name: "github"},
		},
		{
			what:     "variable with uppercase name",
			input:    "GITHUB",
			expected: &VariableNode{Name: "github"},
		},
		{
			what:  "func call",
			input: "success()",
			expected: &FuncCallNode{
				Callee: "success",
				Args:   []Node{},
			},
		},
		{
			what:  "func call with 1 argument",
			input: "fromJSON(object)",
			expected: &FuncCallNode{
				Callee: "fromJSON",
				Args: []Node{
					&VariableNode{Name: "object"},
				},
			},
		},
		{
			what:  "func call with multiple arguments",
			input: "contains('hello, world', 'o, w')",
			expected: &FuncCallNode{
				Callee: "contains",
				Args: []Node{
					&StringNode{Value: "hello, world"},
					&StringNode{Value: "o, w"},
				},
			},
		},
		{
			what:  "index access",
			input: "obj['key']",
			expected: &IndexAccessNode{
				Operand: &VariableNode{Name: "obj"},
				Index:   &StringNode{Value: "key"},
			},
		},
		{
			what:  "index access with variable",
			input: "obj[a.b]",
			expected: &IndexAccessNode{
				Operand: &VariableNode{Name: "obj"},
				Index: &ObjectDerefNode{
					Receiver: &VariableNode{Name: "a"},
					Property: "b",
				},
			},
		},
		{
			what:  "context expression as index",
			input: "secrets[matrix.name]",
			expected: &IndexAccessNode{
				Operand: &VariableNode{Name: "secrets"},
				Index: &ObjectDerefNode{
					Receiver: &VariableNode{Name: "matrix"},
					Property: "name",
				},
			},
		},
		{
			what:  "function call as index",
			input: "vars[format('X_{0}', matrix.env)]",
			expected: &IndexAccessNode{
				Operand: &VariableNode{Name: "vars"},
				Index: &FuncCallNode{
					Callee: "format",
					Args: []Node{
						&StringNode{Value: "X_{0}"},
						&ObjectDerefNode{Receiver: &VariableNode{Name: "matrix"}, Property: "env"},
					},
				},
			},
		},
		{
			what:  "operator precedence inside index",
			input: "vars[matrix.env == 'DEV' && 'X_DEV' || 'X_PROD']",
			expected: &IndexAccessNode{
				Operand: &VariableNode{Name: "vars"},
				Index: &LogicalOpNode{
					Kind: LogicalOpNodeKindOr,
					Left: &LogicalOpNode{
						Kind: LogicalOpNodeKindAnd,
						Left: &CompareOpNode{
							Kind:  CompareOpNodeKindEq,
							Left:  &ObjectDerefNode{Receiver: &VariableNode{Name: "matrix"}, Property: "env"},
							Right: &StringNode{Value: "DEV"},
						},
						Right: &StringNode{Value: "X_DEV"},
					},
					Right: &StringNode{Value: "X_PROD"},
				},
			},
		},
		{
			what:  "chained dynamic indexes and property",
			input: "a[b][c].d",
			expected: &ObjectDerefNode{
				Receiver: &IndexAccessNode{
					Operand: &IndexAccessNode{Operand: &VariableNode{Name: "a"}, Index: &VariableNode{Name: "b"}},
					Index:   &VariableNode{Name: "c"},
				},
				Property: "d",
			},
		},
		{
			what:  "< operator",
			input: "0 < 1",
			expected: &CompareOpNode{
				Kind:  CompareOpNodeKindLess,
				Left:  &IntNode{Value: 0},
				Right: &IntNode{Value: 1},
			},
		},
		{
			what:  "! operator",
			input: "!true",
			expected: &NotOpNode{
				Operand: &BoolNode{Value: true},
			},
		},
		{
			what:  "! operator twice",
			input: "!!true",
			expected: &NotOpNode{
				Operand: &NotOpNode{
					Operand: &BoolNode{Value: true},
				},
			},
		},
		{
			what:  "<= operator",
			input: "0 <= 1",
			expected: &CompareOpNode{
				Kind:  CompareOpNodeKindLessEq,
				Left:  &IntNode{Value: 0},
				Right: &IntNode{Value: 1},
			},
		},
		{
			what:  "> operator",
			input: "0 > 1",
			expected: &CompareOpNode{
				Kind:  CompareOpNodeKindGreater,
				Left:  &IntNode{Value: 0},
				Right: &IntNode{Value: 1},
			},
		},
		{
			what:  ">= operator",
			input: "0 >= 1",
			expected: &CompareOpNode{
				Kind:  CompareOpNodeKindGreaterEq,
				Left:  &IntNode{Value: 0},
				Right: &IntNode{Value: 1},
			},
		},
		{
			what:  "== operator",
			input: "0 == 1",
			expected: &CompareOpNode{
				Kind:  CompareOpNodeKindEq,
				Left:  &IntNode{Value: 0},
				Right: &IntNode{Value: 1},
			},
		},
		{
			what:  "!= operator",
			input: "0 != 1",
			expected: &CompareOpNode{
				Kind:  CompareOpNodeKindNotEq,
				Left:  &IntNode{Value: 0},
				Right: &IntNode{Value: 1},
			},
		},
		{
			what:  "&& operator",
			input: "true && false",
			expected: &LogicalOpNode{
				Kind:  LogicalOpNodeKindAnd,
				Left:  &BoolNode{Value: true},
				Right: &BoolNode{Value: false},
			},
		},
		{
			what:  "|| operator",
			input: "true || false",
			expected: &LogicalOpNode{
				Kind:  LogicalOpNodeKindOr,
				Left:  &BoolNode{Value: true},
				Right: &BoolNode{Value: false},
			},
		},
		{
			what:     "nested value",
			input:    "(42)",
			expected: &IntNode{Value: 42},
		},
		{
			what:     "very nested value",
			input:    "((((((((((((((((((42))))))))))))))))))",
			expected: &IntNode{Value: 42},
		},
		{
			what:  "object property dereference",
			input: "a.b",
			expected: &ObjectDerefNode{
				Receiver: &VariableNode{Name: "a"},
				Property: "b",
			},
		},
		{
			what:  "object property dereference with uppercase name",
			input: "github.EVENT",
			expected: &ObjectDerefNode{
				Receiver: &VariableNode{Name: "github"},
				Property: "event",
			},
		},
		{
			what:  "nested object property dereference",
			input: "a.b.c.d",
			expected: &ObjectDerefNode{
				Property: "d",
				Receiver: &ObjectDerefNode{
					Property: "c",
					Receiver: &ObjectDerefNode{
						Property: "b",
						Receiver: &VariableNode{Name: "a"},
					},
				},
			},
		},
		{
			what:  "property includes uppercase character",
			input: "a.doSomething",
			expected: &ObjectDerefNode{
				Receiver: &VariableNode{Name: "a"},
				Property: "dosomething",
			},
		},
		{
			what:  "property includes -",
			input: "a.foo-bar",
			expected: &ObjectDerefNode{
				Receiver: &VariableNode{Name: "a"},
				Property: "foo-bar",
			},
		},
		{
			what:  "array element dereference",
			input: "a.*",
			expected: &ArrayDerefNode{
				Receiver: &VariableNode{Name: "a"},
			},
		},
		{
			what:  "nested array element dereference",
			input: "a.*.*.*",
			expected: &ArrayDerefNode{
				Receiver: &ArrayDerefNode{
					Receiver: &ArrayDerefNode{
						Receiver: &VariableNode{Name: "a"},
					},
				},
			},
		},
		{
			what:  "logical expressions",
			input: "0 == 0.1 && a < b || x >= !y && true != false",
			expected: &LogicalOpNode{
				Kind: LogicalOpNodeKindOr,
				Left: &LogicalOpNode{
					Kind: LogicalOpNodeKindAnd,
					Left: &CompareOpNode{
						Kind:  CompareOpNodeKindEq,
						Left:  &IntNode{Value: 0},
						Right: &FloatNode{Value: 0.1},
					},
					Right: &CompareOpNode{
						Kind:  CompareOpNodeKindLess,
						Left:  &VariableNode{Name: "a"},
						Right: &VariableNode{Name: "b"},
					},
				},
				Right: &LogicalOpNode{
					Kind: LogicalOpNodeKindAnd,
					Left: &CompareOpNode{
						Kind: CompareOpNodeKindGreaterEq,
						Left: &VariableNode{Name: "x"},
						Right: &NotOpNode{
							Operand: &VariableNode{Name: "y"},
						},
					},
					Right: &CompareOpNode{
						Kind:  CompareOpNodeKindNotEq,
						Left:  &BoolNode{Value: true},
						Right: &BoolNode{Value: false},
					},
				},
			},
		},
		{
			what:  "logical expressions with nested expressions",
			input: "(0 == 0.1) && (a < b || x >= !y) && (true != false)",
			expected: &LogicalOpNode{
				Kind: LogicalOpNodeKindAnd,
				Left: &CompareOpNode{
					Kind:  CompareOpNodeKindEq,
					Left:  &IntNode{Value: 0},
					Right: &FloatNode{Value: 0.1},
				},
				Right: &LogicalOpNode{
					Kind: LogicalOpNodeKindAnd,
					Left: &LogicalOpNode{
						Kind: LogicalOpNodeKindOr,
						Left: &CompareOpNode{
							Kind:  CompareOpNodeKindLess,
							Left:  &VariableNode{Name: "a"},
							Right: &VariableNode{Name: "b"},
						},
						Right: &CompareOpNode{
							Kind: CompareOpNodeKindGreaterEq,
							Left: &VariableNode{Name: "x"},
							Right: &NotOpNode{
								Operand: &VariableNode{Name: "y"},
							},
						},
					},
					Right: &CompareOpNode{
						Kind:  CompareOpNodeKindNotEq,
						Left:  &BoolNode{Value: true},
						Right: &BoolNode{Value: false},
					},
				},
			},
		},
		{
			what:  "logical expressions with more nested expressions",
			input: "((0 == 0.1) && (a < b || x >= !y)) && (true != false)",
			expected: &LogicalOpNode{
				Kind: LogicalOpNodeKindAnd,
				Left: &LogicalOpNode{
					Kind: LogicalOpNodeKindAnd,
					Left: &CompareOpNode{
						Kind:  CompareOpNodeKindEq,
						Left:  &IntNode{Value: 0},
						Right: &FloatNode{Value: 0.1},
					},
					Right: &LogicalOpNode{
						Kind: LogicalOpNodeKindOr,
						Left: &CompareOpNode{
							Kind:  CompareOpNodeKindLess,
							Left:  &VariableNode{Name: "a"},
							Right: &VariableNode{Name: "b"},
						},
						Right: &CompareOpNode{
							Kind: CompareOpNodeKindGreaterEq,
							Left: &VariableNode{Name: "x"},
							Right: &NotOpNode{
								Operand: &VariableNode{Name: "y"},
							},
						},
					},
				},
				Right: &CompareOpNode{
					Kind:  CompareOpNodeKindNotEq,
					Left:  &BoolNode{Value: true},
					Right: &BoolNode{Value: false},
				},
			},
		},
		{
			what:  "nested function calls",
			input: "!contains(some.value, 'foo') && endsWith(join(x.*.y, ', '), 'bar')",
			expected: &LogicalOpNode{
				Kind: LogicalOpNodeKindAnd,
				Left: &NotOpNode{
					Operand: &FuncCallNode{
						Callee: "contains",
						Args: []Node{
							&ObjectDerefNode{
								Receiver: &VariableNode{Name: "some"},
								Property: "value",
							},
							&StringNode{Value: "foo"},
						},
					},
				},
				Right: &FuncCallNode{
					Callee: "endsWith",
					Args: []Node{
						&FuncCallNode{
							Callee: "join",
							Args: []Node{
								&ObjectDerefNode{
									Receiver: &ArrayDerefNode{
										Receiver: &VariableNode{Name: "x"},
									},
									Property: "y",
								},
								&StringNode{Value: ", "},
							},
						},
						&StringNode{Value: "bar"},
					},
				},
			},
		},
		{
			what:  "nested function calls with nested expressions",
			input: "!((contains((some.value), ('foo'))) && (endsWith((join((x.*.y), (', '))), ('bar'))))",
			expected: &NotOpNode{
				Operand: &LogicalOpNode{
					Kind: LogicalOpNodeKindAnd,
					Left: &FuncCallNode{
						Callee: "contains",
						Args: []Node{
							&ObjectDerefNode{
								Receiver: &VariableNode{Name: "some"},
								Property: "value",
							},
							&StringNode{Value: "foo"},
						},
					},
					Right: &FuncCallNode{
						Callee: "endsWith",
						Args: []Node{
							&FuncCallNode{
								Callee: "join",
								Args: []Node{
									&ObjectDerefNode{
										Receiver: &ArrayDerefNode{
											Receiver: &VariableNode{Name: "x"},
										},
										Property: "y",
									},
									&StringNode{Value: ", "},
								},
							},
							&StringNode{Value: "bar"},
						},
					},
				},
			},
		},
		{
			what:  "nested dereferences",
			input: "contains(github.event['issue'].labels.*.name, 'bug')",
			expected: &FuncCallNode{
				Callee: "contains",
				Args: []Node{
					&ObjectDerefNode{
						Property: "name",
						Receiver: &ArrayDerefNode{
							Receiver: &ObjectDerefNode{
								Property: "labels",
								Receiver: &IndexAccessNode{
									Index: &StringNode{Value: "issue"},
									Operand: &ObjectDerefNode{
										Property: "event",
										Receiver: &VariableNode{Name: "github"},
									},
								},
							},
						},
					},
					&StringNode{Value: "bug"},
				},
			},
		},
		{
			what:  "nested dereferences with nested expressions",
			input: "(((((github.event)['issue']).labels).*).name)",
			expected: &ObjectDerefNode{
				Property: "name",
				Receiver: &ArrayDerefNode{
					Receiver: &ObjectDerefNode{
						Property: "labels",
						Receiver: &IndexAccessNode{
							Index: &StringNode{Value: "issue"},
							Operand: &ObjectDerefNode{
								Property: "event",
								Receiver: &VariableNode{Name: "github"},
							},
						},
					},
				},
			},
		},
	}

	opts := []cmp.Option{
		cmpopts.IgnoreTypes(Location{}),
		cmpopts.IgnoreFields(ObjectDerefNode{}, "PropertyToken"),
	}

	for _, tc := range testCases {
		t.Run(tc.what, func(t *testing.T) {
			t.Parallel()
			p := NewParser()
			n, err := p.ParseExpression(NewLexer(tc.input + "}}"))
			if err != nil {
				t.Fatal("Parse error:", err)
			}

			if diff := cmp.Diff(tc.expected, n, opts...); diff != "" {
				t.Fatalf(`wanted:
%#v

but got:
%#v

diff:
%s
`, tc.expected, n, diff)
			}
		})
	}
}

func TestParseExpressionSyntaxError(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		what     string
		input    string
		expected string
	}{
		{
			what:     "remaining inputs",
			input:    "42 foo bar",
			expected: "2 remaining token(s) in the input: \"IDENT\", \"IDENT\"",
		},
		{
			what:     "missing operand in || operator",
			input:    "true ||",
			expected: "unexpected end of input",
		},
		{
			what:     "missing operand in && operator",
			input:    "true &&",
			expected: "unexpected end of input",
		},
		{
			what:     "missing operand in < operator",
			input:    "0 <",
			expected: "unexpected end of input",
		},
		{
			what:     "missing operand in <= operator",
			input:    "0 <=",
			expected: "unexpected end of input",
		},
		{
			what:     "missing operand in > operator",
			input:    "0 >",
			expected: "unexpected end of input",
		},
		{
			what:     "missing operand in >= operator",
			input:    "0 >=",
			expected: "unexpected end of input",
		},
		{
			what:     "missing operand in == operator",
			input:    "0 ==",
			expected: "unexpected end of input",
		},
		{
			what:     "missing operand in != operator",
			input:    "0 !=",
			expected: "unexpected end of input",
		},
		{
			what:     "missing operand after ! operator",
			input:    "!",
			expected: "unexpected end of input",
		},
		{
			what:     "missing operand after . operator",
			input:    "foo.",
			expected: "unexpected end of input",
		},
		{
			what:     "ident must come after .",
			input:    "foo.42",
			expected: "unexpected token \"INTEGER\" while parsing object property dereference",
		},
		{
			what:     "broken index access part1",
			input:    "foo[0",
			expected: "unexpected end of input",
		},
		{
			what:     "broken index access part2",
			input:    "foo[",
			expected: "unexpected end of input",
		},
		{
			what:     "unexpected closing at index access",
			input:    "foo[0)",
			expected: "unexpected token \")\" while parsing closing bracket ']' for index access",
		},
		{
			what:     "starting with invalid token",
			input:    "[",
			expected: "unexpected token \"[\" while parsing variable access, function call, null, bool, int, float or string",
		},
		{
			what:     "missing closing ) for nested expression",
			input:    "(a",
			expected: "unexpected end of input",
		},
		{
			what:     "invalid token at closing nested expression",
			input:    "(a]",
			expected: "unexpected token \"]\" while parsing closing ')'",
		},
		{
			what:     "unexpected end of input while function call part1",
			input:    "foo(",
			expected: "unexpected end of input",
		},
		{
			what:     "unexpected end of input while function call part2",
			input:    "foo(0",
			expected: "unexpected end of input",
		},
		{
			what:     "unexpected end of input while function call part3",
			input:    "foo(0,",
			expected: "unexpected end of input",
		},
		{
			what:     "unexpected end of input while function call part4",
			input:    "foo(0, a",
			expected: "unexpected end of input",
		},
		{
			what:     "unexpected closing at function call",
			input:    "foo(0]",
			expected: "unexpected token \"]\" while parsing arguments of function call",
		},
		{
			what:     "error while parsing nested expression",
			input:    "([",
			expected: "unexpected token \"[\"",
		},
		{
			what:     "empty expression",
			input:    "",
			expected: "unexpected end of input while parsing",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.what, func(t *testing.T) {
			t.Parallel()
			p := NewParser()
			_, err := p.ParseExpression(NewLexer(tc.input + "}}"))
			if err == nil {
				t.Fatal("Parse error did not occur:", tc.input)
			}

			if !strings.Contains(err.Error(), tc.expected) {
				t.Fatalf("error message %q does not contain expected string %q", err.Error(), tc.expected)
			}
		})
	}
}

func TestParseExpressionNumberLiteralsError(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		what  string
		tok   *Token
		parse func(*Parser) Node
	}{
		{
			what: "integer literal",
			tok: &Token{
				Kind:  TokenKindInt,
				Value: "abc",
			},
			parse: func(p *Parser) Node {
				return p.parseInt()
			},
		},
		{
			what: "float literal",
			tok: &Token{
				Kind:  TokenKindFloat,
				Value: "abc",
			},
			parse: func(p *Parser) Node {
				return p.parseFloat()
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.what, func(t *testing.T) {
			t.Parallel()
			// Parsing an int or float token never fails, so the test injects an invalid token.
			p := NewParser()
			p.lexer = NewLexer(tc.tok.Value)
			p.cur = tc.tok
			tc.parse(p)
			err := p.err

			if err == nil {
				t.Fatal("Parse error did not occur:", tc.tok.Value)
			}
			want := "parsing invalid " + tc.what
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error message %q does not contain %q", err.Error(), want)
			}
		})
	}
}

func TestParseExpressionTokenPosition(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		what   string
		input  string
		offset int
	}{
		{
			what:  "null",
			input: "null",
		},
		{
			what:  "bool literal",
			input: "true",
		},
		{
			what:  "variable",
			input: "foo",
		},
		{
			what:  "function call",
			input: "foo(1, 2, 3)",
		},
		{
			what:   "nested expression",
			input:  "(42)",
			offset: 1,
		},
		{
			what:  "int",
			input: "-10",
		},
		{
			what:  "float",
			input: "-1.0e3",
		},
		{
			what:  "object property dereference",
			input: "github.issue.label.name",
		},
		{
			what:  "array element dereference",
			input: "labels.*",
		},
		{
			what:  "index access",
			input: "arr[idx]",
		},
		{
			what:  "! op",
			input: "!true",
		},
		{
			what:  "< op",
			input: "0 < 1",
		},
		{
			what:  "<= op",
			input: "0 <= 1",
		},
		{
			what:  "> op",
			input: "0 > 1",
		},
		{
			what:  "== op",
			input: "0 == 1",
		},
		{
			what:  "!= op",
			input: "0 != 1",
		},
		{
			what:  "&& op",
			input: "true && false",
		},
		{
			what:  "|| op",
			input: "true || false",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.what, func(t *testing.T) {
			t.Parallel()
			p := NewParser()
			e, err := p.ParseExpression(NewLexer("  " + tc.input + "}}"))
			if err != nil {
				t.Fatal("Parse error:", err)
			}

			offset := tc.offset + len("  ")

			got := e.Token()
			if got.Offset != offset {
				t.Error("Offset of token of parsed node was not 2:", got)
			}
			if got.Position.Line != 1 {
				t.Error("Line of token of parsed node was not 0:", got)
			}
			if got.Position.Column != offset+1 {
				t.Error("Column of token of parsed node was not 2:", got)
			}
		})
	}
}

func TestParseReturnFirstErrorOnMultipleErrors(t *testing.T) {
	t.Parallel()
	p := NewParser()
	_, want := p.ParseExpression(NewLexer(".}}"))
	if want == nil {
		t.Fatal("error did not occur")
	}
	p.unexpected("foo", nil)
	have := p.Err()
	if *want != *have {
		t.Fatalf("first error %q was expected but got %q", want, have)
	}
}

// On github.com, `${{ 1e999 }}` failed the workflow file with "Unexpected symbol: '1e999'".
func TestParseExpressionRejectsAFloatLiteralAboveTheDoubleRange(t *testing.T) {
	t.Parallel()
	_, err := NewParser().ParseExpression(NewLexer("1e999 }}"))
	if err == nil || !strings.Contains(err.Message, `parsing invalid float literal "1e999"`) {
		t.Fatalf("error: %v", err)
	}
}

// The runner reads a hex literal as a signed 32-bit integer and rejects one that does not fit.
// https://github.com/actions/runner/blob/f9900d85bf95e738c59bb801af4757eac7c1cc26/src/Sdk/DTExpressions2/Expressions2/Sdk/ExpressionUtility.cs#L208-L220
func TestHexLiteralIsASigned32BitInteger(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		input string
		value int
		valid bool
	}{
		{"0x0ff", 0xff, true},
		{"0x7fffffff", 0x7fffffff, true},
		{"0x80000000", -0x80000000, true},
		{"0xffffffff", -1, true},
		{"0x100000000", 0, false},
		{"0xFFFFFFFFF", 0, false},
	} {
		t.Run(tc.input, func(t *testing.T) {
			t.Parallel()
			node, err := NewParser().ParseExpression(NewLexer(tc.input + "}}"))
			if !tc.valid {
				if err == nil {
					t.Fatalf("parsed %#v, want a parse error", node)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			integer, ok := node.(*IntNode)
			if !ok || integer.Value != tc.value {
				t.Fatalf("parsed %#v, want the integer %d", node, tc.value)
			}
		})
	}
}

// The runner reads 0o digits as a signed 32-bit octal integer and a decimal literal with
// Double.TryParse, which accepts leading zeros.
// https://github.com/actions/runner/blob/f9900d85bf95e738c59bb801af4757eac7c1cc26/src/Sdk/DTExpressions2/Expressions2/Sdk/ExpressionUtility.cs#L193-L257
func TestOctalAndLeadingZeroDecimalLiterals(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		input string
		value int
		valid bool
	}{
		{"0o17", 0o17, true},
		{"0o37777777777", -1, true},
		{"0o40000000000", 0, false},
		{"0123", 123, true},
		{"-0123", -123, true},
		{"007", 7, true},
	} {
		t.Run(tc.input, func(t *testing.T) {
			t.Parallel()
			node, err := NewParser().ParseExpression(NewLexer(tc.input + "}}"))
			if !tc.valid {
				if err == nil {
					t.Fatalf("parsed %#v, want a parse error", node)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			integer, ok := node.(*IntNode)
			if !ok || integer.Value != tc.value {
				t.Fatalf("parsed %#v, want the integer %d", node, tc.value)
			}
		})
	}
}

// The runner reads a decimal number with Double.TryParse, which accepts a sign and a number without
// an integer part or without a fraction part. A '.' starts a number only where no value precedes it.
// https://github.com/actions/runner/blob/f9900d85bf95e738c59bb801af4757eac7c1cc26/src/Sdk/DTExpressions2/Expressions2/Tokens/LexicalAnalyzer.cs#L86-L106
func TestSignedAndDotDecimalLiterals(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		input, want string
	}{
		{"+1", "1"},
		{".5", "0.5"},
		{"-.5", "-0.5"},
		{"1.", "1"},
		{"0.e1", "0"},
		{"format('{0}', .5)", "format('{0}', 0.5)"},
		{"foo[.5]", "foo[0.5]"},
		{"!.5", "!0.5"},
		{"a.b", "a.b"},
		{"a[0].b", "a[0].b"},
		{"Infinity", "+Inf"},
		// https://github.com/kjanat/actionlint-rs/actions/runs/50148310969
		{"-Infinity", "-Inf"},
		{"+Infinity", "+Inf"},
		{"format('{0}', -Infinity)", "format('{0}', -Inf)"},
		{"a.Infinity", "a.infinity"},
		{"NaN", "NaN"},
		{"nan", "nan"},
		{"a.NaN", "a.nan"},
		{"infinity", "infinity"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			t.Parallel()
			node, err := NewParser().ParseExpression(NewLexer(tc.input + "}}"))
			if err != nil {
				t.Fatal(err)
			}
			if got := numberLiteralsAndShape(node); got != tc.want {
				t.Fatalf("parsed %q as %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func numberLiteralsAndShape(node Node) string {
	switch node := node.(type) {
	case *IntNode:
		return strconv.Itoa(node.Value)
	case *FloatNode:
		return strconv.FormatFloat(node.Value, 'g', -1, 64)
	case *StringNode:
		return "'" + node.Value + "'"
	case *VariableNode:
		return node.Name
	case *ObjectDerefNode:
		return numberLiteralsAndShape(node.Receiver) + "." + node.Property
	case *IndexAccessNode:
		return numberLiteralsAndShape(node.Operand) + "[" + numberLiteralsAndShape(node.Index) + "]"
	case *NotOpNode:
		return "!" + numberLiteralsAndShape(node.Operand)
	case *FuncCallNode:
		args := make([]string, 0, len(node.Args))
		for _, arg := range node.Args {
			args = append(args, numberLiteralsAndShape(arg))
		}
		return node.Callee + "(" + strings.Join(args, ", ") + ")"
	default:
		return fmt.Sprintf("%T", node)
	}
}
