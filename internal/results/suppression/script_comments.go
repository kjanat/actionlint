package suppression

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"actionlint.kjanat.dev/v2/internal/languages/yaml/codec"
	"actionlint.kjanat.dev/v2/internal/model/commands"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"
)

var javaScriptRuntimes = []string{"node", "nodejs", "deno", "bun", "tsx", "ts-node"}

type scriptComment struct {
	offset int
	text   string
	block  bool
}

func collectScriptSuppressionComments(root *codec.Node, p *parser.Parser) []inlineSuppressionComment {
	var comments []inlineSuppressionComment
	var visit func(*codec.Node, string)
	visit = func(node *codec.Node, shell string) {
		if node.Kind == codec.MappingNode {
			if defaults := mappingValue(mappingValue(node, "defaults"), "run"); defaults != nil {
				if inherited := mappingValue(defaults, "shell"); inherited != nil && inherited.Kind == codec.ScalarNode {
					shell = inherited.Value
				}
			}
			if run := mappingValue(node, "run"); run != nil && run.Kind == codec.ScalarNode {
				stepShell := shell
				if own := mappingValue(node, "shell"); own != nil && own.Kind == codec.ScalarNode {
					stepShell = own.Value
				}
				if source := p.ScriptSource(run); source != nil {
					comments = append(comments, scriptSuppressionComments(source, javaScriptShell(stepShell))...)
				}
			}
		}
		for _, child := range node.Content {
			visit(child, shell)
		}
	}
	visit(root, "")
	return comments
}

func mappingValue(node *codec.Node, key string) *codec.Node {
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

func scriptSuppressionComments(source *definition.ScriptSource, javaScript bool) []inlineSuppressionComment {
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
		case !mapped && strings.HasSuffix(command, "ignore-next-line"):
			problem = strconv.Quote(command) + " must be immediately followed by a script line"
		}
		comments = append(comments, inlineSuppressionComment{pos: *pos, text: text, standalone: standalone, startLine: first, endLine: last, problem: problem})
	}
	return comments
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
	var templates []int
	depth := 0
	regex := true
	template := func(i int) int {
		next, expression := skipTemplate(script, i)
		if expression {
			templates = append(templates, depth)
		}
		regex = expression
		return next
	}
	for i := 0; i < len(script); {
		c := script[i]
		switch {
		case strings.HasPrefix(script[i:], "${{"):
			i = skipExpression(script, i)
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
			regex = false
		case c == '`':
			i = template(i + 1)
		case c == '/' && regex:
			i = skipRegex(script, i+1)
			regex = false
		case c == '{':
			depth++
			i++
			regex = true
		case c == '}' && len(templates) > 0 && templates[len(templates)-1] == depth:
			templates = templates[:len(templates)-1]
			i = template(i + 1)
		case c == '}':
			depth--
			i++
			regex = false
		default:
			if c != ' ' && c != '\t' && c != '\r' && c != '\n' {
				regex = strings.IndexByte("(,=:[!&|?;+-*%<>~^", c) >= 0
			}
			i++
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
