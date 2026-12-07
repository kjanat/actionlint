package suppression

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/languages/yaml/codec"
	"actionlint.kjanat.dev/v2/internal/languages/yaml/sourcemap"
	"actionlint.kjanat.dev/v2/internal/model/commands"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"
)

var javaScriptRuntimes = []string{"node", "nodejs", "deno", "bun", "tsx", "ts-node"}

func collectScriptSuppressionComments(root *codec.Node, p *parser.Parser, lines []string) []inlineSuppressionComment {
	type stepListVisit struct {
		steps *codec.Node
		shell string
	}
	visited := map[stepListVisit]bool{}
	shells := map[*codec.Node]scriptShells{}
	var scripts []*codec.Node
	var steps func(*codec.Node, string)
	steps = func(node *codec.Node, shell string) {
		if node == nil || node.Kind != codec.SequenceNode || visited[stepListVisit{node, shell}] {
			return
		}
		visited[stepListVisit{node, shell}] = true
		for _, step := range node.Content {
			if run := mappingValue(step, "run"); run != nil && run.Kind == codec.ScalarNode {
				if _, seen := shells[run]; !seen {
					scripts = append(scripts, run)
				}
				uses := shells[run]
				if javaScriptShell(scalarValue(mappingValue(step, "shell"), shell)) {
					uses.javaScript = true
				} else {
					uses.other = true
				}
				shells[run] = uses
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
	var comments []inlineSuppressionComment
	for _, run := range scripts {
		if source := p.ScriptSource(run); source != nil {
			comments = append(comments, scriptSuppressionComments(source, shells[run], lines)...)
		}
	}
	return comments
}

type scriptShells struct{ javaScript, other bool }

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

func scriptSuppressionComments(source *definition.ScriptSource, shells scriptShells, lines []string) []inlineSuppressionComment {
	var scanned []scriptComment
	if shells.javaScript {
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
		case !shells.javaScript:
			problem = `actionlint reads "//" suppression comments only in scripts that run with node, deno, bun, tsx or ts-node. put a "#" directive on the "run" line to cover the whole script`
		case shells.other:
			problem = `this script also runs with a shell other than node, deno, bun, tsx or ts-node. put a "#" directive on the "run" line to cover the whole script`
		case comment.block:
			problem = `use a "//" line comment for a suppression inside a script`
		case comment.ambiguous && comment.ambiguityCharacter == '<':
			problem = `the directive position is ambiguous. an earlier "<" can start JSX markup or compare. put the directive on its own line as "// actionlint:ignore-next-line RULE", outside strings, templates, comments and markup`
		case comment.ambiguous:
			problem = `the directive position is ambiguous. an earlier "/" can start a regular expression or divide. put the directive on its own line as "// actionlint:ignore-next-line RULE", outside strings, templates and comments`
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

func blockIndentationDependsOnLine(content []byte, document *sourcemap.Document, line int) bool {
	root, err := codec.ParseYAML(content)
	if err != nil {
		return false
	}
	nextContentLine := func(after int) int {
		for next := after; next < document.LineCount(); next++ {
			if text, _ := document.Line(next); strings.TrimSpace(text) != "" {
				return next + 1
			}
		}
		return 0
	}
	firstContentLine := false
	var visit func(*codec.Node)
	visit = func(node *codec.Node) {
		if node.Kind == codec.ScalarNode && node.Style&(codec.LiteralStyle|codec.FoldedStyle) != 0 && nextContentLine(node.Line) == line {
			firstContentLine = true
		}
		for _, child := range node.Content {
			visit(child)
		}
	}
	visit(root)
	following := nextContentLine(line)
	if !firstContentLine || following == 0 {
		return false
	}
	indentation := func(number int) int {
		text, _ := document.Line(number - 1)
		return len(text) - len(strings.TrimLeft(text, " "))
	}
	return indentation(following) > indentation(line)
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
