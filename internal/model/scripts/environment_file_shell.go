package scripts

import (
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// maximumFunctionCalls bounds functions that call each other.
const maximumFunctionCalls = 100

var (
	printfDirective     = regexp.MustCompile(`%[^%A-Za-z]*[A-Za-z%]`)
	decimalInteger      = regexp.MustCompile(`^(?:0|-?[1-9][0-9]*)$`)
	echoOption          = regexp.MustCompile(`^-[neE]+$`)
	leadingTabs         = regexp.MustCompile(`(?m)^\t+`)
	unquotedEscape      = regexp.MustCompile(`\\(.)`)
	escapeSequences     = strings.NewReplacer(`\\`, `\`, `\n`, "\n", `\r`, "\r", `\t`, "\t")
	doubleQuotedEscapes = strings.NewReplacer(`\\`, `\`, `\"`, `"`, `\$`, `$`, "\\`", "`")
)

type shellFlow uint8

const (
	shellContinues shellFlow = iota
	shellLeftLoop
	shellLeftFunction
	shellLeftScript
)

// shellStreams holds the unread input and the collected output of a command.
type shellStreams struct{ input, output *string }

// shellRun follows a script and collects the text that it writes to GITHUB_ENV.
type shellRun struct {
	file      string
	flow      shellFlow
	functions map[string]*syntax.Stmt
	active    map[string]bool
	calls     int
	// overwriting is set inside a command whose output replaces the file.
	overwriting bool
	// overlapping is set when a second write happens inside such a command. The file then depends on byte offsets.
	overlapping bool
}

func shellEnvironmentFile(text string) string {
	if !strings.Contains(text, "GITHUB_ENV") {
		return ""
	}
	script, err := syntax.NewParser().Parse(strings.NewReader(text), "")
	if err != nil {
		return ""
	}
	run := shellRun{functions: make(map[string]*syntax.Stmt), active: make(map[string]bool)}
	run.statements(script.Stmts, shellStreams{new(string), new(string)})
	if run.overlapping {
		return ""
	}
	return run.file
}

func (r *shellRun) open(word *syntax.Word, appends bool) *string {
	if !namesEnvironmentFile(word) {
		return new(string)
	}
	r.overlapping = r.overlapping || r.overwriting
	if !appends {
		r.file = ""
	}
	return &r.file
}

func (r *shellRun) statements(statements []*syntax.Stmt, streams shellStreams) {
	for _, statement := range statements {
		if r.flow != shellContinues {
			return
		}
		r.statement(statement, streams)
	}
}

func (r *shellRun) statement(statement *syntax.Stmt, streams shellStreams) {
	overwriting := r.overwriting
	replaces := false
	for _, redirect := range statement.Redirs {
		standardOutput := redirect.N == nil || redirect.N.Value == "1"
		appends := redirect.Op == syntax.AppOut || redirect.Op == syntax.AppAll
		switch {
		case redirect.Hdoc != nil:
			streams.input = new(hereDocumentText(redirect))
		case redirect.Op == syntax.WordHdoc:
			streams.input = new(wordText(redirect.Word.Parts, false) + "\n")
		case redirect.Op == syntax.RdrIn:
			streams.input = new(unknownText + "\n")
		case appends || redirect.Op == syntax.RdrOut || redirect.Op == syntax.RdrClob || redirect.Op == syntax.RdrAll:
			if target := r.open(redirect.Word, appends); standardOutput {
				streams.output, replaces = target, !appends && target == &r.file
			}
		case redirect.Op == syntax.DplOut && standardOutput && wordText(redirect.Word.Parts, false) != "1":
			streams.output, replaces = new(string), false
		}
	}
	r.overwriting = overwriting || replaces
	r.command(statement.Cmd, streams)
	r.overwriting = overwriting
	if statement.Background {
		r.flow = shellContinues
	}
}

func (r *shellRun) command(command syntax.Command, streams shellStreams) {
	switch command := command.(type) {
	case *syntax.CallExpr:
		r.call(command, streams)
	case *syntax.FuncDecl:
		if command.Name != nil {
			r.functions[command.Name.Value] = command.Body
		}
	case *syntax.Block:
		r.statements(command.Stmts, streams)
	case *syntax.Subshell:
		r.statements(command.Stmts, streams)
		r.flow = shellContinues
	case *syntax.TimeClause:
		if command.Stmt != nil {
			r.statement(command.Stmt, streams)
		}
	case *syntax.BinaryCmd:
		r.binary(command, streams)
	case *syntax.IfClause:
		r.conditional(command, streams)
	case *syntax.WhileClause:
		r.statements(command.Cond, streams)
		succeeds, known := constantStatus(command.Cond)
		r.when(succeeds != command.Until, known, streams, func() { r.loopBody(command.Do, streams) }, func() {})
	case *syntax.ForClause:
		r.either(streams, func() { r.loopBody(command.Do, streams) }, func() {})
	case *syntax.CaseClause:
		r.cases(command.Items, streams)
	}
}

func (r *shellRun) loopBody(body []*syntax.Stmt, streams shellStreams) {
	r.statements(body, streams)
	r.mark(streams, unknownLineEnd)
	if r.flow == shellLeftLoop {
		r.flow = shellContinues
	}
}

func (r *shellRun) mark(streams shellStreams, marker string) {
	r.file += marker
	if streams.output != &r.file {
		*streams.output += marker
	}
}

func (r *shellRun) cases(items []*syntax.CaseItem, streams shellStreams) {
	if len(items) == 0 {
		return
	}
	matches := slices.ContainsFunc(items[0].Patterns, func(pattern *syntax.Word) bool { return pattern.Lit() == "*" })
	r.when(true, matches, streams, func() { r.statements(items[0].Stmts, streams) }, func() { r.cases(items[1:], streams) })
}

func (r *shellRun) binary(command *syntax.BinaryCmd, streams shellStreams) {
	if command.Op == syntax.Pipe || command.Op == syntax.PipeAll {
		pipe := new(string)
		r.statement(command.X, shellStreams{streams.input, pipe})
		r.flow = shellContinues
		r.statement(command.Y, shellStreams{pipe, streams.output})
		r.flow = shellContinues
		return
	}
	r.statement(command.X, streams)
	if r.flow != shellContinues {
		return
	}
	succeeds, known := constantStatus([]*syntax.Stmt{command.X})
	r.when(succeeds == (command.Op == syntax.AndStmt), known, streams, func() { r.statement(command.Y, streams) }, func() {})
}

func (r *shellRun) conditional(clause *syntax.IfClause, streams shellStreams) {
	r.statements(clause.Cond, streams)
	succeeds, known := constantStatus(clause.Cond)
	r.when(succeeds, known, streams, func() { r.statements(clause.Then, streams) }, func() {
		if clause.Else != nil {
			r.conditional(clause.Else, streams)
		}
	})
}

func (r *shellRun) when(condition, known bool, streams shellStreams, yes, no func()) {
	switch {
	case !known:
		r.either(streams, yes, no)
	case condition:
		yes()
	default:
		no()
	}
}

// either follows two paths of which the script takes one.
func (r *shellRun) either(streams shellStreams, first, second func()) {
	if r.flow != shellContinues {
		return
	}
	texts := []*string{&r.file}
	if streams.output != &r.file {
		texts = append(texts, streams.output)
	}
	input, before, after := *streams.input, make([]string, len(texts)), make([]string, len(texts))
	for i, text := range texts {
		before[i] = *text
	}
	r.path(streams, first)
	flow := r.flow
	for i, text := range texts {
		after[i], *text = *text, before[i]
	}
	unread := *streams.input
	*streams.input, r.flow = input, shellContinues
	r.path(streams, second)
	if *streams.input != unread {
		*streams.input = unknownText + "\n"
	}
	for i, text := range texts {
		*text = joinPaths(before[i], after[i], *text)
	}
	r.flow = min(flow, r.flow)
}

func (r *shellRun) path(streams shellStreams, follow func()) {
	follow()
	switch r.flow {
	case shellContinues:
	case shellLeftLoop, shellLeftFunction:
		r.mark(streams, unknownLineEnd)
	case shellLeftScript:
		r.mark(streams, pathStop)
	}
}

func joinPaths(before, first, second string) string {
	if first == second {
		return first
	}
	if strings.HasPrefix(first, before) && strings.HasPrefix(second, before) {
		return before + pathStart + first[len(before):] + pathNext + second[len(before):] + pathEnd
	}
	return pathStart + first + pathNext + second + pathEnd
}

// constantStatus reads the exit status of a condition such as "true". An else branch has no condition.
func constantStatus(statements []*syntax.Stmt) (succeeds, known bool) {
	if len(statements) == 0 {
		return true, true
	}
	last := statements[len(statements)-1]
	call, ok := last.Cmd.(*syntax.CallExpr)
	if !ok || len(call.Args) != 1 {
		return false, false
	}
	name := wordText(call.Args[0].Parts, false)
	return (name != "false") != last.Negated, slices.Contains([]string{":", "true", "false"}, name)
}

func (r *shellRun) call(call *syntax.CallExpr, streams shellStreams) {
	if len(call.Args) == 0 {
		return
	}
	name := wordText(call.Args[0].Parts, false)
	var args []string
	for _, arg := range call.Args[1:] {
		args = append(args, wordText(arg.Parts, false))
	}
	if body, declared := r.functions[name]; declared {
		r.function(name, body, streams)
		return
	}
	switch name {
	case ":", "true", "false":
	case "exit":
		r.flow = shellLeftScript
	case "return":
		r.flow = shellLeftFunction
	case "break", "continue":
		r.flow = shellLeftLoop
	case "echo":
		*streams.output += echoText(args)
	case "printf":
		*streams.output += printfText(args)
	case "tee":
		text := readInput(streams.input)
		for _, word := range call.Args[1:] {
			*r.open(word, slices.Contains(args, "-a") || slices.Contains(args, "--append")) += text
		}
		*streams.output += text
	default:
		if name == "cat" && len(args) == 0 {
			*streams.output += readInput(streams.input)
			return
		}
		*streams.output += unknownText + "\n"
	}
}

func (r *shellRun) function(name string, body *syntax.Stmt, streams shellStreams) {
	if r.active[name] || r.calls == maximumFunctionCalls {
		*streams.output += unknownText + "\n"
		return
	}
	r.calls++
	r.active[name] = true
	r.statement(body, streams)
	r.active[name] = false
	if r.flow != shellLeftScript {
		r.flow = shellContinues
	}
}

// readInput empties the input. The next command that reads it gets nothing.
func readInput(input *string) string {
	text := *input
	*input = ""
	return text
}

func echoText(args []string) string {
	end, escapes := "\n", false
	for len(args) > 0 && echoOption.MatchString(args[0]) {
		for _, option := range args[0][1:] {
			switch option {
			case 'n':
				end = ""
			case 'e':
				escapes = true
			case 'E':
				escapes = false
			}
		}
		args = args[1:]
	}
	text := strings.Join(args, " ")
	if escapes {
		text = escapeSequences.Replace(text)
	}
	return text + end
}

func printfText(args []string) string {
	if len(args) == 0 || args[0] == "-v" {
		return ""
	}
	if args[0] == "--" && len(args) > 1 {
		args = args[1:]
	}
	format, values := escapeSequences.Replace(args[0]), args[1:]
	var out strings.Builder
	for {
		before := len(values)
		out.WriteString(printfDirective.ReplaceAllStringFunc(format, func(directive string) string {
			if directive == "%%" {
				return "%"
			}
			value := ""
			if len(values) > 0 {
				value, values = values[0], values[1:]
			}
			return printfValue(directive, value)
		}))
		if len(values) == 0 || len(values) == before {
			return out.String()
		}
	}
}

func printfValue(directive, value string) string {
	switch directive {
	case "%s":
		return value
	case "%b":
		return escapeSequences.Replace(value)
	case "%d", "%i":
		if value == "" {
			return "0"
		}
		if decimalInteger.MatchString(value) {
			return value
		}
	}
	return unknownText
}

func hereDocumentText(redirect *syntax.Redirect) string {
	text := wordText(redirect.Hdoc.Parts, true)
	if redirect.Op == syntax.DashHdoc {
		text = leadingTabs.ReplaceAllString(text, "")
	}
	return text
}

func wordText(parts []syntax.WordPart, quoted bool) string {
	var out strings.Builder
	for _, part := range parts {
		switch part := part.(type) {
		case *syntax.Lit:
			if quoted {
				out.WriteString(doubleQuotedEscapes.Replace(part.Value))
			} else {
				out.WriteString(unquotedEscape.ReplaceAllString(part.Value, "$1"))
			}
		case *syntax.SglQuoted:
			if part.Dollar {
				out.WriteString(escapeSequences.Replace(part.Value))
			} else {
				out.WriteString(part.Value)
			}
		case *syntax.DblQuoted:
			out.WriteString(wordText(part.Parts, true))
		default:
			out.WriteString(unknownText)
		}
	}
	return out.String()
}

func namesEnvironmentFile(word *syntax.Word) bool {
	parts := word.Parts
	if len(parts) == 1 {
		if quoted, ok := parts[0].(*syntax.DblQuoted); ok && !quoted.Dollar {
			parts = quoted.Parts
		}
	}
	return plainParameter(parts, "GITHUB_ENV")
}
