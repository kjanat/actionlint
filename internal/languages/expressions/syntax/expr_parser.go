package syntax

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"actionlint.kjanat.dev/v2/internal/languages/messages"
)

// Parser parses expression syntax. For the language reference, see
// https://docs.github.com/en/actions/learn-github-actions/expressions
type Parser struct {
	cur   *Token
	lexer *Lexer
	err   *SyntaxError
	last  *Token
}

func NewParser() *Parser {
	return &Parser{}
}

func (p *Parser) error(msg string) {
	if p.err == nil {
		token := p.tokenThatGitHubNamesForAnErrorAt(p.cur)
		p.err = issueAtToken(*token, locatedWithinExpression(msg, p.lexer.src, token.Offset))
	}
}

// GitHub names the last token before the end for an expression that ends too early:
// "Unexpected end of expression: '=='. Located at position 3 within expression: 1 ==".
func (p *Parser) tokenThatGitHubNamesForAnErrorAt(token *Token) *Token {
	if token.Kind == TokenKindEnd && p.last != nil {
		return p.last
	}
	return token
}

func (p *Parser) errorf(format string, args ...any) {
	p.error(fmt.Sprintf(format, args...))
}

func (p *Parser) unexpected(where string, expected []TokenKind) {
	if p.err != nil {
		return
	}
	qb := messages.QuotesBuilder{}
	for _, e := range expected {
		qb.Append(e.String())
	}
	var what string
	if p.cur.Kind == TokenKindEnd {
		what = "end of input"
	} else {
		what = fmt.Sprintf("token %q", p.cur.Kind.String())
	}
	msg := fmt.Sprintf("unexpected %s while parsing %s. expecting %s", what, where, qb.Build())
	p.error(msg)
}

func (p *Parser) next() *Token {
	ret := p.cur
	p.last = ret
	p.cur = p.lexer.Next()
	return ret
}

type parsedExprNode interface {
	Node
	location() *Location
}

func (p *Parser) node(n parsedExprNode, start *Token) parsedExprNode {
	n.location().Range = Span{start.Offset, p.last.Offset + len(p.last.Value), start.Position}
	return n
}

func (p *Parser) peek() *Token {
	return p.cur
}

func (p *Parser) parseIdent() parsedExprNode {
	ident := p.next() // eat ident
	if p.peek().Kind == TokenKindLeftParen {
		p.next()
		args := []Node{}
		if p.peek().Kind == TokenKindRightParen {
			p.next() // eat ')'
		} else {
		LoopArgs:
			for {
				arg := p.parseLogicalOr()
				if arg == nil {
					return nil
				}

				args = append(args, arg)

				if p.peek().Kind == TokenKindRightParen {
					p.next() // eat ')'
					break LoopArgs
				}
				if p.peek().Kind != TokenKindComma {
					p.unexpected("arguments of function call", []TokenKind{TokenKindComma, TokenKindRightParen})
					return nil
				}
				p.next() // eat ','
			}
		}
		return p.node(&FuncCallNode{First: *ident, Callee: ident.Value, Args: args}, ident)
	}
	// Note that keywords are case sensitive. TRUE, FALSE, NULL are invalid named value.
	switch ident.Value {
	case "null":
		return p.node(&NullNode{First: *ident}, ident)
	case "true":
		return p.node(&BoolNode{First: *ident, Value: true}, ident)
	case "false":
		return p.node(&BoolNode{First: *ident, Value: false}, ident)
	case "NaN":
		// https://github.com/actions/runner/blob/f9900d85bf95e738c59bb801af4757eac7c1cc26/src/Sdk/DTExpressions2/Expressions2/Tokens/LexicalAnalyzer.cs#L176-L180
		return p.node(&FloatNode{First: *ident, Value: math.NaN()}, ident)
	case "Infinity":
		// https://github.com/actions/runner/blob/f9900d85bf95e738c59bb801af4757eac7c1cc26/src/Sdk/DTExpressions2/Expressions2/Tokens/LexicalAnalyzer.cs#L181-L185
		return p.node(&FloatNode{First: *ident, Value: math.Inf(1)}, ident)
	default:
		// Variable name access is case insensitive. github.event and GITHUB.event are the same.
		return p.node(&VariableNode{First: *ident, Name: strings.ToLower(ident.Value)}, ident)
	}
}

func (p *Parser) parseNestedExpr() parsedExprNode {
	start := p.next() // eat '('

	nested := p.parseLogicalOr()
	if nested == nil {
		return nil
	}

	if p.peek().Kind == TokenKindRightParen {
		p.next() // eat ')'
	} else {
		p.unexpected("closing ')' of nested expression (...)", []TokenKind{TokenKindRightParen})
		return nil
	}

	return p.node(nested, start)
}

func wrappedToSigned32Bits(bits uint64) (int, bool) {
	if bits <= math.MaxInt32 {
		return int(bits), true
	}
	if below := math.MaxUint32 - bits; bits <= math.MaxUint32 && below <= math.MaxInt32 {
		return -int(below) - 1, true
	}
	return 0, false
}

func (p *Parser) parseInt() parsedExprNode {
	t := p.peek()
	if digits, hex := strings.CutPrefix(t.Value, "0x"); hex {
		// The runner reads a hex literal as a signed 32-bit integer and rejects one that does not fit.
		// https://github.com/actions/runner/blob/f9900d85bf95e738c59bb801af4757eac7c1cc26/src/Sdk/DTExpressions2/Expressions2/Sdk/ExpressionUtility.cs#L208-L220
		bits, err := strconv.ParseUint(digits, 16, 32)
		value, fits := wrappedToSigned32Bits(bits)
		if err != nil || !fits {
			p.errorf("parsing invalid integer literal %q: %v", t.Value, err)
			return nil
		}
		p.next()
		return p.node(&IntNode{First: *t, Value: value}, t)
	}
	if digits, octal := strings.CutPrefix(t.Value, "0o"); octal {
		// The runner reads a 0o literal with Convert.ToInt32(digits, 8), which wraps at 32 bits.
		bits, err := strconv.ParseUint(digits, 8, 32)
		value, fits := wrappedToSigned32Bits(bits)
		if err != nil || !fits {
			p.errorf("parsing invalid integer literal %q: %v", t.Value, err)
			return nil
		}
		p.next()
		return p.node(&IntNode{First: *t, Value: value}, t)
	}
	i, err := strconv.ParseInt(t.Value, 10, 32)
	if errors.Is(err, strconv.ErrRange) {
		// GitHub reads every number as a double, so an integer above the 32-bit range keeps its value.
		if wide, wideErr := strconv.ParseInt(t.Value, 10, 64); wideErr == nil {
			p.next()
			return p.node(&FloatNode{First: *t, Value: float64(wide)}, t)
		}
		if f, floatErr := strconv.ParseFloat(t.Value, 64); floatErr == nil {
			p.next()
			return p.node(&FloatNode{First: *t, Value: f}, t)
		}
	}
	if err != nil {
		p.errorf("parsing invalid integer literal %q: %s", t.Value, err)
		return nil
	}

	p.next() // eat int

	return p.node(&IntNode{First: *t, Value: int(i)}, t)
}

func (p *Parser) parseFloat() parsedExprNode {
	t := p.peek()
	f, err := strconv.ParseFloat(t.Value, 64)
	if err != nil {
		p.errorf("parsing invalid float literal %q: %s", t.Value, err)
		return nil
	}

	p.next() // eat float

	return p.node(&FloatNode{First: *t, Value: f}, t)
}

func (p *Parser) parseString() parsedExprNode {
	t := p.next() // eat string
	s := t.Value
	s = s[1 : len(s)-1]                  // strip first and last single quotes
	s = strings.ReplaceAll(s, "''", "'") // unescape ''
	return p.node(&StringNode{First: *t, Value: s}, t)
}

func (p *Parser) parsePrimaryExpr() parsedExprNode {
	kind := p.peek().Kind
	if kind == TokenKindIdent {
		return p.parseIdent()
	}
	if kind == TokenKindLeftParen {
		return p.parseNestedExpr()
	}
	if kind == TokenKindInt {
		return p.parseInt()
	}
	if kind == TokenKindFloat {
		return p.parseFloat()
	}
	if kind == TokenKindString {
		return p.parseString()
	}
	p.unexpected(
		"variable access, function call, null, bool, int, float or string",
		[]TokenKind{
			TokenKindIdent,
			TokenKindLeftParen,
			TokenKindInt,
			TokenKindFloat,
			TokenKindString,
		},
	)
	return nil
}

func (p *Parser) parsePostfixOp() parsedExprNode {
	start := p.peek()
	ret := p.parsePrimaryExpr()
	if ret == nil {
		return nil
	}

	for {
		kind := p.peek().Kind
		if kind == TokenKindDot {
			p.next() // eat '.'
			ret = p.parseDeref(ret, start)
			if ret == nil {
				return nil
			}
			continue
		}
		if kind != TokenKindLeftBracket {
			return ret
		}
		p.next() // eat '['
		idx := p.parseLogicalOr()
		if idx == nil {
			return nil
		}
		if p.peek().Kind != TokenKindRightBracket {
			p.unexpected("closing bracket ']' for index access", []TokenKind{TokenKindRightBracket})
			return nil
		}
		p.next() // eat ']'
		ret = p.node(&IndexAccessNode{First: ret.Token(), Operand: ret, Index: idx}, start)
	}
}

func (p *Parser) parseDeref(receiver Node, start *Token) parsedExprNode {
	if p.peek().Kind == TokenKindStar {
		p.next() // eat '*'
		return p.node(&ArrayDerefNode{First: receiver.Token(), Receiver: receiver}, start)
	}
	if p.peek().Kind == TokenKindIdent {
		t := p.next() // eat 'b' of 'a.b'
		// Property name is case insensitive. github.event and github.EVENT are the same
		return p.node(&ObjectDerefNode{First: receiver.Token(), Receiver: receiver, Property: strings.ToLower(t.Value), PropertyToken: *t}, start)
	}
	p.unexpected(
		"object property dereference like 'a.b' or array element dereference like 'a.*'",
		[]TokenKind{TokenKindIdent, TokenKindStar},
	)
	return nil
}

func (p *Parser) parsePrefixOp() parsedExprNode {
	t := p.peek()
	if t.Kind != TokenKindNot {
		return p.parsePostfixOp()
	}
	p.next() // eat '!' token

	o := p.parsePrefixOp()
	if o == nil {
		return nil
	}

	return p.node(&NotOpNode{First: *t, Operand: o}, t)
}

var compareOpTokens = map[TokenKind]CompareOpNodeKind{
	TokenKindLess:      CompareOpNodeKindLess,
	TokenKindLessEq:    CompareOpNodeKindLessEq,
	TokenKindGreater:   CompareOpNodeKindGreater,
	TokenKindGreaterEq: CompareOpNodeKindGreaterEq,
	TokenKindEq:        CompareOpNodeKindEq,
	TokenKindNotEq:     CompareOpNodeKindNotEq,
}

func (p *Parser) parseCompareBinOp() parsedExprNode {
	start := p.peek()
	l := p.parsePrefixOp()
	if l == nil {
		return nil
	}

	k, ok := compareOpTokens[p.peek().Kind]
	if !ok {
		return l
	}
	p.next() // eat the operator token

	r := p.parseCompareBinOp()
	if r == nil {
		return nil
	}

	return p.node(&CompareOpNode{First: l.Token(), Kind: k, Left: l, Right: r}, start)
}

func (p *Parser) parseLogicalAnd() parsedExprNode {
	start := p.peek()
	l := p.parseCompareBinOp()
	if l == nil {
		return nil
	}
	if p.peek().Kind != TokenKindAnd {
		return l
	}
	p.next() // eat &&
	r := p.parseLogicalAnd()
	if r == nil {
		return nil
	}
	return p.node(&LogicalOpNode{First: l.Token(), Kind: LogicalOpNodeKindAnd, Left: l, Right: r}, start)
}

func (p *Parser) parseLogicalOr() parsedExprNode {
	start := p.peek()
	l := p.parseLogicalAnd()
	if l == nil {
		return nil
	}
	if p.peek().Kind != TokenKindOr {
		return l
	}
	p.next() // eat ||
	r := p.parseLogicalOr()
	if r == nil {
		return nil
	}
	return p.node(&LogicalOpNode{First: l.Token(), Kind: LogicalOpNodeKindOr, Left: l, Right: r}, start)
}

func (p *Parser) Err() *SyntaxError {
	if err := p.lexer.Err(); err != nil {
		return err
	}
	return p.err.detached()
}

func (p *Parser) ParseExpression(l *Lexer) (Node, *SyntaxError) {
	p.err = nil
	p.last = nil
	p.lexer = l
	p.cur = l.Next()

	root := p.parseLogicalOr()
	if err := p.Err(); err != nil {
		return nil, err
	}

	if t := p.peek(); t.Kind != TokenKindEnd {
		qb := messages.QuotesBuilder{}
		qb.Append(t.Kind.String())
		c := 1
		for {
			t := l.Next()
			if t.Kind == TokenKindEnd {
				break
			}
			qb.Append(t.Kind.String())
			c++
		}
		p.errorf("parser did not reach end of input after parsing the expression. %d remaining token(s) in the input: %s", c, qb.Build())
		return nil, p.err.detached()
	}
	if node := expressionExceedingDepth(root); node != nil {
		p.err = issueAtToken(node.Token(), "exceeded max expression depth 50")
		return nil, p.err.detached()
	}

	return root, nil
}

// The runner limits the evaluated expression tree to 50 levels. Its Parser
// flattens adjacent && and || nodes, so a long chain of one logical operator
// consumes only one level. Parentheses themselves do not add tree nodes.
func expressionExceedingDepth(root Node) Node {
	type entry struct {
		node  Node
		depth int
	}
	stack := []entry{{root, 1}}
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if current.depth > 50 {
			return current.node
		}
		push := func(child Node) {
			depth := current.depth + 1
			if parent, ok := current.node.(*LogicalOpNode); ok {
				if nested, ok := child.(*LogicalOpNode); ok && nested.Kind == parent.Kind {
					depth = current.depth
				}
			}
			stack = append(stack, entry{child, depth})
		}
		switch node := current.node.(type) {
		case *ObjectDerefNode:
			push(node.Receiver)
		case *ArrayDerefNode:
			push(node.Receiver)
		case *IndexAccessNode:
			push(node.Operand)
			push(node.Index)
		case *NotOpNode:
			push(node.Operand)
		case *CompareOpNode:
			push(node.Left)
			push(node.Right)
		case *LogicalOpNode:
			push(node.Left)
			push(node.Right)
		case *FuncCallNode:
			for _, arg := range node.Args {
				push(arg)
			}
		}
	}
	return nil
}

func ParseAssignedExpression(s string) Node {
	if !strings.HasPrefix(s, "${{") {
		return nil
	}
	lex := NewLexer(s[3:])
	expr, err := NewParser().ParseExpression(lex)
	if err != nil || lex.Offset() != len(s)-3 {
		return nil
	}
	return expr
}

// IsMappingInsertion recognizes insert only as the complete expression in a mapping key.
// https://learn.microsoft.com/en-us/azure/devops/pipelines/process/template-expressions?view=azure-devops&source=recommendations#insertion
func IsMappingInsertion(s string) bool {
	node, ok := ParseAssignedExpression(strings.TrimSpace(s)).(*VariableNode)
	return ok && node.Token().Value == "insert"
}

func LiteralExpressionValue(s string) *string {
	if !strings.HasPrefix(s, "${{") {
		return nil
	}
	lex := NewLexer(s[3:])
	expr, err := NewParser().ParseExpression(lex)
	if err != nil || lex.Offset() != len(s)-3 {
		return nil
	}
	if literal, ok := expr.(*StringNode); ok {
		return &literal.Value
	}
	return nil
}
