package scripts

import (
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// stopText stands for the \c escape, which ends the output of echo.
const stopText = "\uE001"

var (
	printfDirective     = regexp.MustCompile(`%[^%A-Za-z]*[A-Za-z%]`)
	decimalInteger      = regexp.MustCompile(`^(?:0|-?[1-9][0-9]*)$`)
	echoOption          = regexp.MustCompile(`^-[neE]+$`)
	leadingTabs         = regexp.MustCompile(`(?m)^\t+`)
	unquotedEscape      = regexp.MustCompile(`\\(.)`)
	escapeSequences     = strings.NewReplacer(`\\`, `\`, `\n`, "\n", `\r`, "\r", `\t`, "\t", `\c`, stopText)
	doubleQuotedEscapes = strings.NewReplacer(`\\`, `\`, `\"`, `"`, `\$`, `$`, "\\`", "`")
)

func shellEnvironmentFile(text string) string {
	if !strings.Contains(text, "GITHUB_ENV") {
		return ""
	}
	script, err := syntax.NewParser().Parse(strings.NewReader(text), "")
	if err != nil {
		return ""
	}
	var file strings.Builder
	syntax.Walk(script, func(node syntax.Node) bool {
		statement, ok := node.(*syntax.Stmt)
		if !ok {
			return true
		}
		written, writes := environmentFileWrite(statement)
		file.WriteString(written)
		return !writes
	})
	return file.String()
}

// environmentFileWrite returns the output of a statement that goes to the file or through tee into the file.
func environmentFileWrite(statement *syntax.Stmt) (text string, writes bool) {
	if output := outputRedirect(statement); output != nil && namesEnvironmentFile(output.Word) {
		return commandText(statement), true
	}
	if pipe, ok := statement.Cmd.(*syntax.BinaryCmd); ok && connectsOutput(pipe) && copiesIntoEnvironmentFile(pipe.Y) {
		return printedText(pipe.X), true
	}
	if copiesIntoEnvironmentFile(statement) {
		return inputText(statement), true
	}
	return "", false
}

func connectsOutput(command *syntax.BinaryCmd) bool {
	return command.Op == syntax.Pipe || command.Op == syntax.PipeAll
}

func copiesIntoEnvironmentFile(statement *syntax.Stmt) bool {
	call, ok := statement.Cmd.(*syntax.CallExpr)
	return ok && len(call.Args) != 0 && call.Args[0].Lit() == "tee" && slices.ContainsFunc(call.Args[1:], namesEnvironmentFile)
}

func outputRedirect(statement *syntax.Stmt) *syntax.Redirect {
	var output *syntax.Redirect
	for _, redirect := range statement.Redirs {
		if redirect.N != nil && redirect.N.Value != "1" || redirect.Op == syntax.DplOut && redirect.Word.Lit() == "1" {
			continue
		}
		if slices.Contains([]syntax.RedirOperator{syntax.RdrOut, syntax.AppOut, syntax.DplOut, syntax.RdrClob, syntax.RdrAll, syntax.AppAll}, redirect.Op) {
			output = redirect
		}
	}
	return output
}

// printedText returns the text that a statement adds to the output of the statement around it.
func printedText(statement *syntax.Stmt) string {
	if output := outputRedirect(statement); output != nil && !namesEnvironmentFile(output.Word) {
		return ""
	}
	return commandText(statement)
}

func commandText(statement *syntax.Stmt) string {
	switch command := statement.Cmd.(type) {
	case nil, *syntax.FuncDecl:
		return ""
	case *syntax.CallExpr:
		text := callText(command, inputText(statement))
		if text != "" && !strings.HasSuffix(text, "\n") {
			// Another command can finish this line.
			text += unknownText
		}
		return text
	case *syntax.BinaryCmd:
		if connectsOutput(command) {
			return printedText(command.Y)
		}
	}
	var out strings.Builder
	syntax.Walk(statement.Cmd, func(node syntax.Node) bool {
		switch node := node.(type) {
		case *syntax.Stmt:
			out.WriteString(printedText(node))
			return false
		case *syntax.CmdSubst, *syntax.ProcSubst:
			return false
		}
		return true
	})
	return out.String()
}

func callText(call *syntax.CallExpr, input string) string {
	if len(call.Args) == 0 {
		return ""
	}
	var args []string
	for _, arg := range call.Args[1:] {
		args = append(args, wordText(arg.Parts, false))
	}
	switch call.Args[0].Lit() {
	case "echo":
		return echoText(args)
	case "printf":
		return printfText(args)
	case "cat":
		if len(args) == 0 {
			return input
		}
	}
	return unknownText + "\n"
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
	text := strings.Join(args, " ") + end
	if escapes {
		text, _, _ = strings.Cut(escapeSequences.Replace(text), stopText)
	}
	return text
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
			text, _, _ := strings.Cut(out.String(), stopText)
			return text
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

func inputText(statement *syntax.Stmt) string {
	input := unknownText + "\n"
	for _, redirect := range statement.Redirs {
		switch {
		case redirect.Op == syntax.WordHdoc:
			input = wordText(redirect.Word.Parts, false) + "\n"
		case redirect.Hdoc != nil:
			input = wordText(redirect.Hdoc.Parts, true)
			if redirect.Op == syntax.DashHdoc {
				input = leadingTabs.ReplaceAllString(input, "")
			}
		}
	}
	return input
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
