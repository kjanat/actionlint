package security

import (
	"fmt"
	"strings"

	shellsyntax "mvdan.cc/sh/v3/syntax"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/checking/rules/reporting"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/model/commands"
	"actionlint.kjanat.dev/v2/internal/model/contexts/value"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/model/runners"
	"actionlint.kjanat.dev/v2/internal/model/scripts"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/model/workflows/execution"
	"actionlint.kjanat.dev/v2/internal/results/finding"
)

var UnencodedWorkflowCommandValueRule = &define.Rule{
	Name:        "unencoded-workflow-command-value",
	Description: "Detect untrusted values written into workflow commands without encoding",
	Category:    "security",
	Subcategory: "scripts",
	Help:        "Encode % as %25, \\r as %0D and \\n as %0A in the value before the script writes it into a workflow command. See https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-commands.",
	Recommended: true,
	Examples: []rule.Example{
		rule.LabeledWorkflowExample("Bash parameter expansion encodes the commit message before the notice command prints it.",
			"wrong: raw value in the command", "correct: encoded value in the command",
			"    steps:\n      - shell: bash\n        env:\n          MESSAGE: ${{ github.event.head_commit.message }}\n        run: echo \"::notice::${MESSAGE}\"\n",
			"    steps:\n      - shell: bash\n        env:\n          MESSAGE: ${{ github.event.head_commit.message }}\n        run: |\n          MESSAGE=\"${MESSAGE//'%'/'%25'}\"\n          MESSAGE=\"${MESSAGE//$'\\r'/'%0D'}\"\n          MESSAGE=\"${MESSAGE//$'\\n'/'%0A'}\"\n          echo \"::notice::${MESSAGE}\"\n"),
	},
	SupportsActions: true,
	Checks: func(inputs define.RuleInputs) define.Checks {
		return define.Checks{Step: func(step workflows.BoundStep) []reporting.StepFinding {
			return UnencodedWorkflowCommandValues(step, inputs.Runners)
		}}
	},
}

type workflowCommandExpression struct {
	first, last int
	untrusted   bool
}

type workflowCommandValue struct {
	first, last               int
	command, variable, source string
}

func UnencodedWorkflowCommandValues(step workflows.BoundStep, runnerKnowledge *runners.Knowledge) []reporting.StepFinding {
	run, ok := step.Run()
	if !ok || run.Run == nil || !strings.Contains(run.Run.Value, "::") {
		return nil
	}
	variant, ok := workflowCommandShellVariant(step, run, runnerKnowledge)
	if !ok {
		return nil
	}
	declaration := scripts.FromRun(run)
	values := unencodedWorkflowCommandValues(declaration.Text, variant, func(name string) string {
		return untrustedEnvironmentSource(step, name)
	})
	findings := make([]reporting.StepFinding, 0, len(values))
	for _, unencodedValue := range values {
		var message string
		if unencodedValue.variable != "" {
			message = fmt.Sprintf("Workflow command %q writes environment variable %q without encoding. Its value comes from the untrusted input %s and can contain a line break that starts another workflow command. Encode %% as %%25, \\r as %%0D and \\n as %%0A first.", unencodedValue.command, unencodedValue.variable, unencodedValue.source)
		} else {
			message = fmt.Sprintf("Workflow command %q writes the untrusted input %s without encoding. The value can contain a line break that starts another workflow command. Pass it through an environment variable and encode %% as %%25, \\r as %%0D and \\n as %%0A first.", unencodedValue.command, unencodedValue.source)
		}
		item := finding.Finding{
			Message: message,
		}
		start, startOK := declaration.OffsetPosition(unencodedValue.first, false)
		end, endOK := declaration.OffsetPosition(unencodedValue.last, true)
		if startOK && endOK {
			item.Start, item.End = start, end
		} else {
			item.Start = sourcetext.ZeroIfNil(run.Run.Pos)
		}
		findings = append(findings, reporting.StepFinding{Finding: item, Step: step})
	}
	return findings
}

func workflowCommandShellVariant(step workflows.BoundStep, run *definition.ExecRun, runnerKnowledge *runners.Knowledge) (shellsyntax.LangVariant, bool) {
	var jobShell, workflowShell, runnerShell value.Value
	if job := step.Job(); job.Present() {
		jobShell = execution.DefaultShell(workflows.DefaultsRun(job.Defaults))
		runnerShell = scripts.DefaultShell(workflows.Container(job.Container), runnerKnowledge.Job(job).Shell)
	}
	if workflow := step.Workflow(); workflow.Present() {
		workflowShell = execution.DefaultShell(workflows.DefaultsRun(workflow.Defaults))
	}
	shell := execution.ResolveShell(workflows.Scalar(run.Shell), jobShell, workflowShell, runnerShell)
	switch scripts.ShellExecutableName(shell.Name) {
	case "bash":
		return shellsyntax.LangBash, true
	case "sh":
		return shellsyntax.LangPOSIX, true
	}
	return shellsyntax.LangBash, false
}

func untrustedEnvironmentSource(step workflows.BoundStep, name string) string {
	layers := []*definition.Env{step.Env}
	if job := step.Job(); job.Present() {
		layers = append(layers, job.Env)
	}
	if workflow := step.Workflow(); workflow.Present() {
		layers = append(layers, workflow.Env)
	}
	for _, env := range layers {
		if env == nil {
			continue
		}
		if env.Expression != nil || len(env.Insertions) != 0 {
			return ""
		}
		for _, variable := range env.Vars {
			if variable.Name == nil || !strings.EqualFold(variable.Name.Value, name) {
				continue
			}
			if variable.Name.Value != name || variable.Value == nil {
				return ""
			}
			for _, expression := range workflowCommandExpressions(variable.Value.Value) {
				if expression.untrusted {
					return variable.Value.Value[expression.first:expression.last]
				}
			}
			return ""
		}
	}
	return ""
}

func workflowCommandExpressions(text string) []workflowCommandExpression {
	var expressions []workflowCommandExpression
	for offset := 0; offset < len(text); {
		index := strings.Index(text[offset:], "${{")
		if index < 0 {
			break
		}
		first := offset + index
		lexer := syntax.NewLexer(text[first+3:])
		node, err := syntax.NewParser().ParseExpression(lexer)
		if err != nil {
			return nil
		}
		last := first + 3 + lexer.Offset()
		expressions = append(expressions, workflowCommandExpression{first: first, last: last, untrusted: len(checkUntrustedInputs(node)) != 0})
		offset = last
	}
	return expressions
}

func unencodedWorkflowCommandValues(text string, variant shellsyntax.LangVariant, untrustedVariable func(string) string) []workflowCommandValue {
	expressions := workflowCommandExpressions(text)
	if strings.Contains(text, "${{") && expressions == nil {
		return nil
	}
	masked := []byte(text)
	for _, expression := range expressions {
		for i := expression.first; i < expression.last; i++ {
			if masked[i] != '\n' && masked[i] != '\r' {
				masked[i] = '0'
			}
		}
	}
	file, err := shellsyntax.NewParser(shellsyntax.Variant(variant)).Parse(strings.NewReader(string(masked)), "")
	if err != nil {
		return nil
	}
	scan := workflowCommandScan{text: text, expressions: expressions, untrustedVariable: untrustedVariable, assigned: assignedShellNames(file)}
	captured := map[*shellsyntax.Stmt]bool{}
	shellsyntax.Walk(file, func(node shellsyntax.Node) bool {
		switch node := node.(type) {
		case *shellsyntax.CmdSubst, *shellsyntax.ProcSubst:
			return false
		case *shellsyntax.BinaryCmd:
			if node.Op == shellsyntax.Pipe || node.Op == shellsyntax.PipeAll {
				captured[node.X] = true
			}
		case *shellsyntax.Stmt:
			if captured[node] || !stdoutKept(node.Redirs) {
				return false
			}
			if call, ok := node.Cmd.(*shellsyntax.CallExpr); ok {
				scan.echo(call)
			}
		}
		return true
	})
	return scan.values
}

// The runner processes workflow commands on stdout and stderr.
func stdoutKept(redirects []*shellsyntax.Redirect) bool {
	for _, redirect := range redirects {
		redirectsStdout := redirect.N == nil || redirect.N.Value == "1"
		switch redirect.Op {
		case shellsyntax.RdrIn, shellsyntax.DplIn, shellsyntax.Hdoc, shellsyntax.DashHdoc, shellsyntax.WordHdoc:
		case shellsyntax.RdrAll, shellsyntax.AppAll, shellsyntax.RdrAllClob, shellsyntax.AppAllClob:
			return false
		case shellsyntax.RdrOut, shellsyntax.AppOut, shellsyntax.RdrInOut, shellsyntax.RdrClob, shellsyntax.AppClob:
			if redirectsStdout {
				return false
			}
		case shellsyntax.DplOut:
			if redirectsStdout && (redirect.Word == nil || redirect.Word.Lit() != "2") {
				return false
			}
		}
	}
	return true
}

func assignedShellNames(file *shellsyntax.File) map[string]bool {
	assigned := map[string]bool{}
	shellsyntax.Walk(file, func(node shellsyntax.Node) bool {
		switch node := node.(type) {
		case *shellsyntax.Assign:
			if node.Name != nil {
				assigned[node.Name.Value] = true
			}
		case *shellsyntax.WordIter:
			if node.Name != nil {
				assigned[node.Name.Value] = true
			}
		case *shellsyntax.CallExpr:
			for _, argument := range node.Args[min(1, len(node.Args)):] {
				if name := argument.Lit(); name != "" {
					assigned[name] = true
				}
			}
		case *shellsyntax.ParamExp:
			if node.Param != nil && node.Exp != nil && (node.Exp.Op == shellsyntax.AssignUnset || node.Exp.Op == shellsyntax.AssignUnsetOrNull) {
				assigned[node.Param.Value] = true
			}
		}
		return true
	})
	return assigned
}

type workflowCommandSegment struct {
	literal             string
	isLiteral           bool
	first, last         int
	untrusted, variable string
}

type workflowCommandScan struct {
	text              string
	expressions       []workflowCommandExpression
	untrustedVariable func(string) string
	assigned          map[string]bool
	values            []workflowCommandValue
}

func (s *workflowCommandScan) echo(call *shellsyntax.CallExpr) {
	if len(call.Args) < 2 || call.Args[0].Lit() != "echo" {
		return
	}
	arguments := call.Args[1:]
	for len(arguments) > 0 && echoOption(arguments[0].Lit()) {
		arguments = arguments[1:]
	}
	var segments []workflowCommandSegment
	for i, argument := range arguments {
		if i > 0 {
			segments = append(segments, workflowCommandSegment{literal: " ", isLiteral: true})
		}
		var ok bool
		if segments, ok = s.wordSegments(argument.Parts, segments); !ok {
			return
		}
	}
	s.report(segments)
}

func echoOption(argument string) bool {
	if len(argument) < 2 || argument[0] != '-' {
		return false
	}
	return strings.Trim(argument[1:], "neE") == ""
}

// Dash's echo translates backslash escapes into line breaks.
func (s *workflowCommandScan) wordSegments(parts []shellsyntax.WordPart, segments []workflowCommandSegment) ([]workflowCommandSegment, bool) {
	for _, part := range parts {
		switch part := part.(type) {
		case *shellsyntax.Lit:
			first, last := int(part.Pos().Offset()), int(part.End().Offset())
			if strings.Contains(s.text[first:last], `\`) {
				return nil, false
			}
			segments = s.literalSegments(first, last, segments)
		case *shellsyntax.SglQuoted:
			if part.Dollar {
				return nil, false
			}
			first, last := int(part.Left.Offset())+1, int(part.Right.Offset())
			if strings.Contains(s.text[first:last], `\`) {
				return nil, false
			}
			segments = s.literalSegments(first, last, segments)
		case *shellsyntax.DblQuoted:
			if part.Dollar {
				return nil, false
			}
			var ok bool
			if segments, ok = s.wordSegments(part.Parts, segments); !ok {
				return nil, false
			}
		case *shellsyntax.ParamExp:
			segment := workflowCommandSegment{first: int(part.Pos().Offset()), last: int(part.End().Offset())}
			if name := plainParameter(part); name != "" && !s.assigned[name] {
				segment.variable = name
				segment.untrusted = s.untrustedVariable(name)
			}
			segments = append(segments, segment)
		default:
			segments = append(segments, workflowCommandSegment{first: int(part.Pos().Offset()), last: int(part.End().Offset())})
		}
	}
	return segments, true
}

func plainParameter(expansion *shellsyntax.ParamExp) string {
	if expansion.Param == nil || expansion.Flags != nil || expansion.Excl || expansion.Length || expansion.Width || expansion.IsSet ||
		expansion.NestedParam != nil || expansion.Index != nil || len(expansion.Modifiers) != 0 ||
		expansion.Slice != nil || expansion.Repl != nil || expansion.Names != 0 || expansion.Exp != nil {
		return ""
	}
	return expansion.Param.Value
}

func (s *workflowCommandScan) literalSegments(first, last int, segments []workflowCommandSegment) []workflowCommandSegment {
	for _, expression := range s.expressions {
		if expression.first < first || expression.last > last {
			continue
		}
		if first < expression.first {
			segments = append(segments, workflowCommandSegment{literal: s.text[first:expression.first], isLiteral: true})
		}
		segment := workflowCommandSegment{first: expression.first, last: expression.last}
		if expression.untrusted {
			segment.untrusted = s.text[expression.first:expression.last]
		}
		segments = append(segments, segment)
		first = expression.last
	}
	if first < last {
		segments = append(segments, workflowCommandSegment{literal: s.text[first:last], isLiteral: true})
	}
	return segments
}

type workflowCommandLine uint8

const (
	commandPrefixPending workflowCommandLine = iota
	commandLineKnown
	commandLineOther
)

// The runner reads output with StreamReader.ReadLine, which ends a line at \r or \n.
func (s *workflowCommandScan) report(segments []workflowCommandSegment) {
	state, prefix, command := commandPrefixPending, "", ""
	for _, segment := range segments {
		if !segment.isLiteral {
			switch state {
			case commandPrefixPending:
				state = commandLineOther
			case commandLineKnown:
				if segment.untrusted != "" {
					s.values = append(s.values, workflowCommandValue{first: segment.first, last: segment.last, command: command, variable: segment.variable, source: segment.untrusted})
				}
			case commandLineOther:
			}
			continue
		}
		text := segment.literal
		for {
			line := text
			index := strings.IndexAny(text, "\r\n")
			if index >= 0 {
				line = text[:index]
			}
			if state == commandPrefixPending {
				prefix += line
				state, command = workflowCommandPrefix(prefix)
			}
			if index < 0 {
				break
			}
			text = text[index+1:]
			state, prefix, command = commandPrefixPending, "", ""
		}
	}
}

func workflowCommandPrefix(prefix string) (workflowCommandLine, string) {
	prefix = strings.TrimLeft(prefix, " \t\v\f")
	if prefix == "" || prefix == ":" {
		return commandPrefixPending, ""
	}
	if !strings.HasPrefix(prefix, "::") {
		return commandLineOther, ""
	}
	rest := prefix[2:]
	end := strings.IndexFunc(rest, func(c rune) bool { return (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && c != '-' })
	if end < 0 {
		return commandPrefixPending, ""
	}
	name := strings.ToLower(rest[:end])
	switch {
	case rest[end] == ' ' || strings.HasPrefix(rest[end:], "::"):
	case rest[end:] == ":":
		return commandPrefixPending, ""
	default:
		return commandLineOther, ""
	}
	if !commands.KnownWorkflowCommand(name) {
		return commandLineOther, ""
	}
	return commandLineKnown, name
}
