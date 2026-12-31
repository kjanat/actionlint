package scripts

import (
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

var (
	expressionInsertion   = regexp.MustCompile(`(?s)\$\{\{.*?\}\}`)
	environmentAssignment = regexp.MustCompile(`(?m)(?:^|[\s"'])([A-Za-z_][A-Za-z0-9_]*)(?:=|<<)`)
)

// EnvironmentFileNames returns the variables that the statements with GITHUB_ENV name.
func EnvironmentFileNames(text, shell string) []string {
	if !strings.Contains(text, "GITHUB_ENV") {
		return nil
	}
	text = expressionInsertion.ReplaceAllStringFunc(text, func(insertion string) string { return strings.Repeat("_", len(insertion)) })
	var names []string
	for _, statement := range environmentFileStatements(text, shell) {
		for _, match := range environmentAssignment.FindAllStringSubmatch(statement, -1) {
			names = append(names, match[1])
		}
	}
	return names
}

func environmentFileStatements(text, shell string) []string {
	if name := ShellExecutableName(shell); name == "bash" || name == "sh" {
		if file, err := syntax.NewParser().Parse(strings.NewReader(text), ""); err == nil {
			return shellEnvironmentFileStatements(file)
		}
	}
	var lines []string
	for line := range strings.Lines(text) {
		if strings.Contains(line, "GITHUB_ENV") {
			lines = append(lines, line)
		}
	}
	return lines
}

func shellEnvironmentFileStatements(file *syntax.File) []string {
	var statements []string
	printer := syntax.NewPrinter()
	syntax.Walk(file, func(node syntax.Node) bool {
		statement, ok := node.(*syntax.Stmt)
		if !ok || !writesEnvironmentFile(statement) {
			return true
		}
		var out strings.Builder
		if err := printer.Print(&out, statement); err == nil {
			statements = append(statements, out.String())
		}
		return false
	})
	return statements
}

func writesEnvironmentFile(statement *syntax.Stmt) bool {
	for _, redirect := range statement.Redirs {
		if (redirect.Op == syntax.AppOut || redirect.Op == syntax.RdrOut) && namesEnvironmentFile(redirect.Word) {
			return true
		}
	}
	pipeline, ok := statement.Cmd.(*syntax.BinaryCmd)
	if !ok || pipeline.Op != syntax.Pipe {
		return false
	}
	call, ok := pipeline.Y.Cmd.(*syntax.CallExpr)
	if !ok {
		return false
	}
	return slices.ContainsFunc(call.Args, namesEnvironmentFile)
}

func namesEnvironmentFile(word *syntax.Word) bool {
	found := false
	syntax.Walk(word, func(node syntax.Node) bool {
		parameter, ok := node.(*syntax.ParamExp)
		found = found || ok && parameter.Param != nil && parameter.Param.Value == "GITHUB_ENV"
		return true
	})
	return found
}
