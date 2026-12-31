package scripts

import (
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// unknownText stands for output that only the run knows.
const unknownText = "\uE000"

var (
	expressionInsertion = regexp.MustCompile(`(?s)\$\{\{.*?\}\}`)
	printfDirective     = regexp.MustCompile(`%[^%A-Za-z]*[A-Za-z%]`)
	echoOption          = regexp.MustCompile(`^-[neE]+$`)
	leadingTabs         = regexp.MustCompile(`(?m)^\t+`)
	unquotedEscape      = regexp.MustCompile(`\\(.)`)
	escapeSequences     = strings.NewReplacer(`\\`, `\`, `\n`, "\n", `\r`, "\r", `\t`, "\t")
	doubleQuotedEscapes = strings.NewReplacer(`\\`, `\`, `\"`, `"`, `\$`, `$`, "\\`", "`")

	powerShellWrite    = regexp.MustCompile(`(?i)^[ \t]*(?:(?:echo|Write-Output)[ \t]+)?(?:"([^"]*)"|'([^']*)')[ \t]*((?:>>?|\|[ \t]*(?:Out-File|Add-Content|Tee-Object)\b[^|;]*?)[ \t]*"?\$env:GITHUB_ENV"?(?:[ \t;].*)?)$`)
	powerShellAppend   = regexp.MustCompile(`(?i)>>|[ \t]-Append\b|\bAdd-Content\b`)
	powerShellVariable = regexp.MustCompile(`\$(?:\([^)]*\)|\{[^}]*\}|[\w:]+)`)
)

// EnvironmentFileNames returns the variables that a script writes to GITHUB_ENV. It omits names that only the run knows.
func EnvironmentFileNames(text, shell string) []string {
	if !strings.Contains(text, "GITHUB_ENV") {
		return nil
	}
	text = expressionInsertion.ReplaceAllString(text, unknownText)
	file := environmentFile{functions: make(map[string]*syntax.Stmt)}
	switch ShellExecutableName(shell) {
	case "bash", "sh":
		script, err := syntax.NewParser().Parse(strings.NewReader(text), "")
		if err != nil {
			return nil
		}
		file.statements(script.Stmts, new(string))
	case "pwsh", "powershell":
		for line := range strings.Lines(text) {
			file.powerShellLine(strings.TrimRight(line, "\r\n"))
		}
	}
	names, _ := namedFileCommandRecords(file.text, false)
	return slices.DeleteFunc(names, func(name string) bool { return strings.Contains(name, unknownText) })
}

// environmentFile follows a script and collects the text that it writes to GITHUB_ENV.
type environmentFile struct {
	text string
	// functions holds the declared functions without an earlier call.
	functions map[string]*syntax.Stmt
}

func (f *environmentFile) write(text string, appends bool) {
	if !appends {
		f.text = ""
	}
	f.text += text
}

// powerShellLine treats a line with an unfamiliar use of the file as a write of unknown text.
func (f *environmentFile) powerShellLine(line string) {
	uses := strings.Count(strings.ToUpper(line), "GITHUB_ENV")
	if uses == 0 {
		return
	}
	content, target := unknownText, line
	if write := powerShellWrite.FindStringSubmatch(line); write != nil && uses == 1 {
		content, target = powerShellVariable.ReplaceAllString(write[1], unknownText)+write[2], write[3]
	}
	f.write(content+"\n", uses == 1 && powerShellAppend.MatchString(target))
}

func (f *environmentFile) statements(statements []*syntax.Stmt, input *string) string {
	var out strings.Builder
	for _, statement := range statements {
		out.WriteString(f.statement(statement, input))
	}
	return out.String()
}

func (f *environmentFile) statement(statement *syntax.Stmt, input *string) string {
	var destination *syntax.Redirect
	for _, redirect := range statement.Redirs {
		if redirect.Hdoc != nil {
			input = new(hereDocumentText(redirect))
		}
		if writesStandardOutput(redirect) {
			destination = redirect
		}
	}
	output := f.command(statement.Cmd, input)
	if destination == nil {
		return output
	}
	if namesEnvironmentFile(destination.Word) {
		f.write(output, destination.Op == syntax.AppOut || destination.Op == syntax.AppAll)
	}
	return ""
}

func writesStandardOutput(redirect *syntax.Redirect) bool {
	return slices.Contains([]syntax.RedirOperator{syntax.RdrOut, syntax.AppOut, syntax.DplOut, syntax.RdrClob, syntax.RdrAll, syntax.AppAll}, redirect.Op) &&
		(redirect.N == nil || redirect.N.Value == "1")
}

func (f *environmentFile) command(command syntax.Command, input *string) string {
	switch command := command.(type) {
	case nil:
		return ""
	case *syntax.CallExpr:
		return f.call(command, input)
	case *syntax.FuncDecl:
		f.functions[command.Name.Value] = command.Body
		return ""
	case *syntax.BinaryCmd:
		if command.Op == syntax.Pipe || command.Op == syntax.PipeAll {
			return f.statement(command.Y, new(f.statement(command.X, input)))
		}
	}
	return f.statements(childStatements(command), input)
}

func childStatements(command syntax.Command) []*syntax.Stmt {
	var children []*syntax.Stmt
	syntax.Walk(command, func(node syntax.Node) bool {
		switch node := node.(type) {
		case *syntax.Stmt:
			children = append(children, node)
			return false
		case *syntax.CmdSubst, *syntax.ProcSubst:
			return false
		}
		return true
	})
	return children
}

func (f *environmentFile) call(call *syntax.CallExpr, input *string) string {
	if len(call.Args) == 0 {
		return ""
	}
	var args []string
	for _, arg := range call.Args[1:] {
		args = append(args, wordText(arg.Parts, false))
	}
	name := wordText(call.Args[0].Parts, false)
	if body, declared := f.functions[name]; declared {
		delete(f.functions, name)
		return f.statement(body, input)
	}
	switch name {
	case "echo":
		return echoText(args)
	case "printf":
		return printfText(args)
	case "cat":
		if len(args) == 0 {
			return readInput(input)
		}
	case "tee":
		text := readInput(input)
		if slices.ContainsFunc(call.Args[1:], namesEnvironmentFile) {
			f.write(text, slices.Contains(args, "-a") || slices.Contains(args, "--append"))
		}
		return text
	}
	return unknownText + "\n"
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
		if strings.Contains(args[0], "n") {
			end = ""
		}
		escapes = escapes || strings.Contains(args[0], "e")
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
			if strings.HasSuffix(directive, "%") {
				return "%"
			}
			if len(values) == 0 {
				return ""
			}
			value := values[0]
			values = values[1:]
			if strings.HasSuffix(directive, "b") {
				value = escapeSequences.Replace(value)
			}
			return value
		}))
		if len(values) == 0 || len(values) == before {
			return out.String()
		}
	}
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
