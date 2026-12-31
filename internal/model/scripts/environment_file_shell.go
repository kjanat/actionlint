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

type shellOutput func(text string)

func discardOutput(string) {}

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
	script, err := syntax.NewParser().Parse(strings.NewReader(text), "")
	if err != nil {
		return ""
	}
	run := shellRun{functions: make(map[string]*syntax.Stmt), active: make(map[string]bool)}
	run.statements(script.Stmts, new(string), discardOutput)
	if run.overlapping {
		return ""
	}
	return run.file
}

func (r *shellRun) open(word *syntax.Word, appends bool) shellOutput {
	if !namesEnvironmentFile(word) {
		return discardOutput
	}
	r.overlapping = r.overlapping || r.overwriting
	if !appends {
		r.file = ""
	}
	return func(text string) { r.file += text }
}

func (r *shellRun) statements(statements []*syntax.Stmt, input *string, output shellOutput) {
	for _, statement := range statements {
		if r.flow != shellContinues {
			return
		}
		r.statement(statement, input, output)
	}
}

func (r *shellRun) statement(statement *syntax.Stmt, input *string, output shellOutput) {
	overwriting := r.overwriting
	replaces := false
	for _, redirect := range statement.Redirs {
		if redirect.Hdoc != nil {
			input = new(hereDocumentText(redirect))
		}
		standardOutput := redirect.N == nil || redirect.N.Value == "1"
		appends := redirect.Op == syntax.AppOut || redirect.Op == syntax.AppAll
		switch {
		case appends || redirect.Op == syntax.RdrOut || redirect.Op == syntax.RdrClob || redirect.Op == syntax.RdrAll:
			if target := r.open(redirect.Word, appends); standardOutput {
				output, replaces = target, !appends && namesEnvironmentFile(redirect.Word)
			}
		case redirect.Op == syntax.DplOut && standardOutput && wordText(redirect.Word.Parts, false) != "1":
			output, replaces = discardOutput, false
		}
	}
	r.overwriting = overwriting || replaces
	r.command(statement.Cmd, input, output)
	r.overwriting = overwriting
	if statement.Background {
		r.flow = shellContinues
	}
}

func (r *shellRun) command(command syntax.Command, input *string, output shellOutput) {
	switch command := command.(type) {
	case *syntax.CallExpr:
		r.call(command, input, output)
	case *syntax.FuncDecl:
		if command.Name != nil {
			r.functions[command.Name.Value] = command.Body
		}
	case *syntax.Block:
		r.statements(command.Stmts, input, output)
	case *syntax.Subshell:
		r.statements(command.Stmts, input, output)
		r.flow = shellContinues
	case *syntax.TimeClause:
		if command.Stmt != nil {
			r.statement(command.Stmt, input, output)
		}
	case *syntax.BinaryCmd:
		r.binary(command, input, output)
	case *syntax.IfClause:
		r.conditional(command, input, output)
	case *syntax.WhileClause:
		r.statements(command.Cond, input, output)
		succeeds, known := constantStatus(command.Cond)
		r.when(succeeds != command.Until, known, func() { r.statements(command.Do, input, output) }, func() {})
		r.endLoop()
	case *syntax.ForClause:
		r.either(func() { r.statements(command.Do, input, output) }, func() {})
		r.endLoop()
	case *syntax.CaseClause:
		for _, item := range command.Items {
			r.either(func() { r.statements(item.Stmts, input, output) }, func() {})
		}
	}
}

func (r *shellRun) endLoop() {
	if r.flow == shellLeftLoop {
		r.flow = shellContinues
	}
}

func (r *shellRun) binary(command *syntax.BinaryCmd, input *string, output shellOutput) {
	if command.Op == syntax.Pipe || command.Op == syntax.PipeAll {
		var text strings.Builder
		r.statement(command.X, input, func(part string) { text.WriteString(part) })
		r.flow = shellContinues
		r.statement(command.Y, new(text.String()), output)
		r.flow = shellContinues
		return
	}
	r.statement(command.X, input, output)
	if r.flow != shellContinues {
		return
	}
	succeeds, known := constantStatus([]*syntax.Stmt{command.X})
	r.when(succeeds == (command.Op == syntax.AndStmt), known, func() { r.statement(command.Y, input, output) }, func() {})
}

func (r *shellRun) conditional(clause *syntax.IfClause, input *string, output shellOutput) {
	r.statements(clause.Cond, input, output)
	succeeds, known := constantStatus(clause.Cond)
	r.when(succeeds, known, func() { r.statements(clause.Then, input, output) }, func() {
		if clause.Else != nil {
			r.conditional(clause.Else, input, output)
		}
	})
}

func (r *shellRun) when(condition, known bool, yes, no func()) {
	switch {
	case !known:
		r.either(yes, no)
	case condition:
		yes()
	default:
		no()
	}
}

// either follows two paths of which the script takes one, and keeps the text of both.
func (r *shellRun) either(first, second func()) {
	if r.flow != shellContinues {
		return
	}
	before := r.file
	first()
	file, flow := r.file, r.flow
	r.file, r.flow = before, shellContinues
	second()
	if added, kept := strings.CutPrefix(r.file, before); kept && strings.HasPrefix(file, before) {
		r.file = file + added
	} else {
		r.file = file + r.file
	}
	r.flow = min(flow, r.flow)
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

func (r *shellRun) call(call *syntax.CallExpr, input *string, output shellOutput) {
	if len(call.Args) == 0 {
		return
	}
	name := wordText(call.Args[0].Parts, false)
	var args []string
	for _, arg := range call.Args[1:] {
		args = append(args, wordText(arg.Parts, false))
	}
	if body, declared := r.functions[name]; declared {
		r.function(name, body, input, output)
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
		output(echoText(args))
	case "printf":
		output(printfText(args))
	case "tee":
		text := readInput(input)
		for _, word := range call.Args[1:] {
			r.open(word, slices.Contains(args, "-a") || slices.Contains(args, "--append"))(text)
		}
		output(text)
	default:
		if name == "cat" && len(args) == 0 {
			output(readInput(input))
			return
		}
		output(unknownText + "\n")
	}
}

func (r *shellRun) function(name string, body *syntax.Stmt, input *string, output shellOutput) {
	if r.active[name] || r.calls == maximumFunctionCalls {
		output(unknownText + "\n")
		return
	}
	r.calls++
	r.active[name] = true
	r.statement(body, input, output)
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
