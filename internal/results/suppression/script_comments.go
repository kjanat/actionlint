package suppression

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/languages/yaml/codec"
	"actionlint.kjanat.dev/v2/internal/model/commands"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"
)

var javaScriptRuntimes = []string{"node", "nodejs", "deno", "bun", "tsx", "ts-node"}

var operandKeywords = []string{"await", "delete", "in", "instanceof", "new", "of", "return", "throw", "typeof", "void", "yield"}

var statementKeywords = []string{"do", "else", "finally", "try"}

var controlKeywords = []string{"for", "if", "while", "with"}

type braceKind uint8

const (
	blockBrace braceKind = iota
	objectBrace
	functionExpressionBrace
	templateBrace
)

type tokenPosition uint8

const (
	statementPosition tokenPosition = iota
	operandPosition
	operatorPosition
)

func identifierByte(c byte) bool {
	return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= utf8.RuneSelf
}

type scriptComment struct {
	offset int
	text   string
	block  bool
}

func collectScriptSuppressionComments(root *codec.Node, p *parser.Parser, lines []string) []inlineSuppressionComment {
	var comments []inlineSuppressionComment
	scanned := map[*codec.Node]bool{}
	var steps func(*codec.Node, string)
	steps = func(node *codec.Node, shell string) {
		if node == nil || node.Kind != codec.SequenceNode {
			return
		}
		for _, step := range node.Content {
			if run := mappingEntry(step, "run"); run != nil && run.Kind == codec.ScalarNode && !scanned[run] {
				scanned[run] = true
				if source := p.ScriptSource(run); source != nil {
					comments = append(comments, scriptSuppressionComments(source, javaScriptShell(scalarValue(mappingValue(step, "shell"), shell)), lines)...)
				}
			}
			steps(mappingValue(step, "parallel"), shell)
		}
	}
	for _, document := range root.Content {
		steps(mappingValue(mappingValue(document, "runs"), "steps"), "")
		workflowShell := defaultShell(document, "")
		if jobs := mappingValue(document, "jobs"); jobs != nil && jobs.Kind == codec.MappingNode {
			for i := 1; i < len(jobs.Content); i += 2 {
				steps(mappingValue(jobs.Content[i], "steps"), defaultShell(jobs.Content[i], workflowShell))
			}
		}
	}
	return comments
}

func defaultShell(node *codec.Node, inherited string) string {
	return scalarValue(mappingValue(mappingValue(mappingValue(node, "defaults"), "run"), "shell"), inherited)
}

func scalarValue(node *codec.Node, fallback string) string {
	if node == nil || node.Kind != codec.ScalarNode {
		return fallback
	}
	return node.Value
}

func mappingValue(node *codec.Node, key string) *codec.Node {
	return resolveAlias(mappingEntry(node, key))
}

func mappingEntry(node *codec.Node, key string) *codec.Node {
	node = resolveAlias(node)
	if node == nil || node.Kind != codec.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

func resolveAlias(node *codec.Node) *codec.Node {
	for node != nil && node.Kind == codec.AliasNode && node.Alias != nil && node.Alias.Kind != codec.AliasNode {
		node = node.Alias
	}
	return node
}

func javaScriptShell(shell string) bool {
	arguments := commands.Arguments(strings.TrimSpace(shell), 0)
	if len(arguments) == 0 {
		return false
	}
	name := runtimeName(arguments[0].Value)
	if (name == "actions-shell" || name == "actions-shells") && len(arguments) > 1 {
		name = runtimeName(arguments[1].Value)
	}
	return slices.Contains(javaScriptRuntimes, name)
}

func runtimeName(program string) string {
	name := strings.ToLower(commands.ExecutableName(program))
	return strings.TrimSuffix(strings.TrimSuffix(name, ".exe"), ".cmd")
}

func scriptSuppressionComments(source *definition.ScriptSource, javaScript bool, lines []string) []inlineSuppressionComment {
	var scanned []scriptComment
	if javaScript {
		scanned = javaScriptComments(source.Value)
	} else {
		for _, line := range source.Lines {
			text := source.Value[line.Start:line.End]
			if trimmed := strings.TrimLeft(text, " \t"); strings.HasPrefix(trimmed, "//") {
				scanned = append(scanned, scriptComment{offset: line.Start + len(text) - len(trimmed), text: strings.TrimSpace(trimmed[2:])})
			}
		}
	}
	var comments []inlineSuppressionComment
	for _, comment := range scanned {
		text, problem := comment.text, ""
		if unmarked := strings.TrimSpace(strings.TrimPrefix(text, "#")); unmarked != text && isInlineSuppressionComment(unmarked) {
			text, problem = unmarked, `remove "#" from the "//" suppression comment`
		} else if !isInlineSuppressionComment(text) {
			continue
		}
		index := 0
		for index+1 < len(source.Lines) && source.Lines[index].End < comment.offset {
			index++
		}
		prefix := source.Value[source.Lines[index].Start:comment.offset]
		pos, ok := source.Position(index+1, utf8.RuneCountInString(prefix)+1)
		if !ok {
			continue
		}
		standalone := strings.TrimSpace(prefix) == ""
		target := index
		if standalone {
			target++
		}
		first, last, mapped := scriptLineRange(source, target)
		command, _, _ := strings.Cut(strings.ReplaceAll(text, "\t", " "), " ")
		switch {
		case problem != "":
		case !javaScript:
			problem = `actionlint reads "//" suppression comments only in scripts that run with node, deno, bun, tsx or ts-node. put a "#" directive on the "run" line to cover the whole script`
		case comment.block:
			problem = `use a "//" line comment for a suppression inside a script`
		case !endsPhysicalLine(source, index, *pos, lines):
			problem = `a "//" suppression comment must end its YAML line. write the script as a block scalar such as "run: |"`
		case !mapped && strings.HasSuffix(command, "ignore-next-line"):
			problem = strconv.Quote(command) + " must be immediately followed by a script line"
		}
		textColumn := pos.Column + utf8.RuneCountInString(source.Value[comment.offset:comment.offset+strings.Index(source.Value[comment.offset:], text)])
		comments = append(comments, inlineSuppressionComment{pos: *pos, text: text, textColumn: textColumn, standalone: standalone, startLine: first, endLine: last, problem: problem})
	}
	return comments
}

func endsPhysicalLine(source *definition.ScriptSource, index int, start sourcetext.Position, lines []string) bool {
	line := source.Lines[index]
	end, ok := source.EndPos(index+1, utf8.RuneCountInString(source.Value[line.Start:line.End])+1)
	if !ok || end.Line != start.Line || end.Line > len(lines) {
		return false
	}
	physical := []rune(lines[end.Line-1])
	return strings.TrimSpace(string(physical[min(end.Column-1, len(physical)):])) == ""
}

func commentBody(comment string) string {
	comment = strings.TrimSpace(comment)
	if body, script := strings.CutPrefix(comment, "//"); script {
		return strings.TrimSpace(body)
	}
	return strings.TrimSpace(strings.TrimPrefix(comment, "#"))
}

func scriptLineRange(source *definition.ScriptSource, index int) (int, int, bool) {
	if index >= len(source.Lines) {
		return 0, 0, false
	}
	line := source.Lines[index]
	if strings.TrimSpace(source.Value[line.Start:line.End]) == "" {
		return 0, 0, false
	}
	first, firstMapped := source.Position(index+1, 1)
	last, lastMapped := source.EndPos(index+1, utf8.RuneCountInString(source.Value[line.Start:line.End])+1)
	if !firstMapped || !lastMapped {
		return 0, 0, false
	}
	return first.Line, last.Line, true
}

func javaScriptComments(script string) []scriptComment {
	var comments []scriptComment
	var braces []braceKind
	var parentheses []bool
	position, previous := statementPosition, ""
	var pendingBody *braceKind
	ternaries, caseLabel, label := 0, false, false
	value := func() { position, previous, label = operatorPosition, "", false }
	template := func(i int) int {
		next, expression := skipTemplate(script, i)
		if expression {
			braces = append(braces, templateBrace)
			position, previous = operandPosition, "${"
		} else {
			value()
		}
		return next
	}
	for i := 0; i < len(script); {
		c := script[i]
		switch {
		case strings.HasPrefix(script[i:], "${{"):
			i = skipExpression(script, i)
			value()
		case strings.HasPrefix(script[i:], "++"), strings.HasPrefix(script[i:], "--"):
			i += 2
			value()
		case strings.HasPrefix(script[i:], "=>"), strings.HasPrefix(script[i:], "??"):
			position, previous = operandPosition, script[i:i+2]
			i += 2
		case strings.HasPrefix(script[i:], "..."):
			position, previous = operandPosition, "..."
			i += 3
		case strings.HasPrefix(script[i:], "?."), c == '.':
			i += strings.IndexByte(script[i:], '.') + 1
			position, previous = operatorPosition, "."
		case strings.HasPrefix(script[i:], "//"):
			end := i + strings.IndexByte(script[i:]+"\n", '\n')
			comments = append(comments, scriptComment{offset: i, text: strings.TrimSpace(script[i+2 : end])})
			i = end
		case strings.HasPrefix(script[i:], "/*"):
			end := len(script)
			if closing := strings.Index(script[i+2:], "*/"); closing >= 0 {
				end = i + 2 + closing
			}
			comments = append(comments, scriptComment{offset: i, text: strings.TrimSpace(script[i+2 : end]), block: true})
			i = min(end+2, len(script))
		case c == '\'' || c == '"':
			i = skipQuoted(script, i+1, c)
			value()
		case c == '`':
			i = template(i + 1)
		case c == '/' && position != operatorPosition:
			i = skipRegex(script, i+1)
			value()
		case c == '{':
			kind := blockBrace
			switch {
			case pendingBody != nil && (previous == ")" || previous != "" && identifierByte(previous[0])):
				kind, pendingBody = *pendingBody, nil
			case position == operandPosition && previous != "=>":
				kind = objectBrace
			}
			braces = append(braces, kind)
			i++
			position, previous, label = statementPosition, "{", false
			if kind == objectBrace {
				position = operandPosition
			}
		case c == '}':
			kind := blockBrace
			if len(braces) > 0 {
				kind = braces[len(braces)-1]
				braces = braces[:len(braces)-1]
			}
			switch kind {
			case templateBrace:
				i = template(i + 1)
			case objectBrace, functionExpressionBrace:
				i++
				value()
			case blockBrace:
				i++
				position, previous = statementPosition, "}"
			}
		case c == '(':
			parentheses = append(parentheses, slices.Contains(controlKeywords, previous))
			i++
			position, previous = operandPosition, "("
		case c == ')':
			position = operatorPosition
			if len(parentheses) > 0 && parentheses[len(parentheses)-1] {
				position = statementPosition
			}
			if len(parentheses) > 0 {
				parentheses = parentheses[:len(parentheses)-1]
			}
			i++
			previous = ")"
		case c == ':':
			switch {
			case ternaries > 0:
				ternaries--
				position = operandPosition
			case caseLabel || label:
				caseLabel = false
				position = statementPosition
			default:
				position = operandPosition
			}
			i++
			previous, label = ":", false
		case c == '?':
			ternaries++
			i++
			position, previous = operandPosition, "?"
		case c == ';':
			i++
			position, previous = statementPosition, ";"
		case identifierByte(c):
			end := i + 1
			for end < len(script) && identifierByte(script[end]) {
				end++
			}
			word := script[i:end]
			statement := position == statementPosition
			switch {
			case previous == ".":
				value()
			case word == "function" || word == "class":
				body := blockBrace
				if !statement {
					body = functionExpressionBrace
				}
				pendingBody = &body
				position, previous = operatorPosition, word
			case slices.Contains(statementKeywords, word):
				position, previous = statementPosition, word
			case word == "case" || word == "default":
				caseLabel = true
				position, previous = operandPosition, word
			case slices.Contains(operandKeywords, word):
				position, previous = operandPosition, word
			default:
				value()
				previous, label = word, statement
			}
			i = end
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			i++
		case strings.IndexByte(",=[!&|+-*%<>~^", c) >= 0:
			i++
			position, previous = operandPosition, string(c)
		default:
			i++
			value()
		}
	}
	return comments
}

func skipExpression(script string, i int) int {
	if end := strings.Index(script[i+3:], "}}"); end >= 0 {
		return i + 3 + end + 2
	}
	return len(script)
}

func skipQuoted(script string, i int, quote byte) int {
	for i < len(script) {
		switch script[i] {
		case '\\':
			i += 2
		case quote:
			return i + 1
		case '\n':
			return i
		default:
			i++
		}
	}
	return len(script)
}

func skipTemplate(script string, i int) (int, bool) {
	for i < len(script) {
		switch {
		case script[i] == '\\':
			i += 2
		case script[i] == '`':
			return i + 1, false
		case strings.HasPrefix(script[i:], "${{"):
			i = skipExpression(script, i)
		case strings.HasPrefix(script[i:], "${"):
			return i + 2, true
		default:
			i++
		}
	}
	return len(script), false
}

func skipRegex(script string, i int) int {
	class := false
	for i < len(script) {
		switch script[i] {
		case '\\':
			i += 2
			continue
		case '[':
			class = true
		case ']':
			class = false
		case '/':
			if !class {
				return i + 1
			}
		case '\n':
			return i
		}
		i++
	}
	return len(script)
}
