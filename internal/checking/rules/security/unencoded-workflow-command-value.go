package security

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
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

type workflowCommandValue struct {
	first, last               int
	command, variable, source string
}

func UnencodedWorkflowCommandValues(step workflows.BoundStep, runnerKnowledge *runners.Knowledge) []reporting.StepFinding {
	run, ok := step.Run()
	if !ok || run.Run == nil || !strings.Contains(run.Run.Value, "::") {
		return nil
	}
	variant, shell, ok := workflowCommandShellVariant(step, run, runnerKnowledge)
	if !ok {
		return nil
	}
	xpgEcho := false
	if variant == shellsyntax.LangBash {
		xpgEcho = shellLineXPGEcho(shell) || bashoptsXPGEcho(step)
	}
	declaration := scripts.FromRun(run)
	values := unencodedWorkflowCommandValues(declaration.Text, variant, xpgEcho, func(name string) lineBreakTaint {
		return untrustedEnvironmentValue(step, name)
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

func workflowCommandShellVariant(step workflows.BoundStep, run *definition.ExecRun, runnerKnowledge *runners.Knowledge) (variant shellsyntax.LangVariant, shell string, known bool) {
	var jobShell, workflowShell, runnerShell value.Value
	if job := step.Job(); job.Present() {
		jobShell = execution.DefaultShell(workflows.DefaultsRun(job.Defaults))
		runnerShell = scripts.DefaultShell(workflows.Container(job.Container), runnerKnowledge.Job(job).Shell)
	}
	if workflow := step.Workflow(); workflow.Present() {
		workflowShell = execution.DefaultShell(workflows.DefaultsRun(workflow.Defaults))
	}
	resolved := execution.ResolveShell(workflows.Scalar(run.Shell), jobShell, workflowShell, runnerShell)
	switch scripts.ShellExecutableName(resolved.Name) {
	case "bash":
		return shellsyntax.LangBash, resolved.Name, true
	case "sh":
		return shellsyntax.LangPOSIX, resolved.Name, true
	}
	return shellsyntax.LangBash, resolved.Name, false
}

// Bash sets a shopt option with -O name, unsets it with +O name, takes the
// argument of each o or O in a short option cluster from the following
// words and passes the words after the script name to the script.
func shellLineXPGEcho(shell string) bool {
	enabled := false
	words := strings.Fields(shell)
	for i := 1; i < len(words); i++ {
		word := words[i]
		switch {
		case word == "--" || word == "-":
			return enabled
		case word == "--rcfile" || word == "--init-file":
			i++
		case strings.HasPrefix(word, "--"):
		case len(word) > 1 && (word[0] == '-' || word[0] == '+'):
			for _, flag := range word[1:] {
				if flag != 'o' && flag != 'O' {
					continue
				}
				i++
				if flag == 'O' && i < len(words) && words[i] == "xpg_echo" {
					enabled = word[0] == '-'
				}
			}
		default:
			return enabled
		}
	}
	return enabled
}

// Bash enables each shopt option listed in an inherited BASHOPTS after it
// applies the -O and +O options of its command line.
func bashoptsXPGEcho(step workflows.BoundStep) bool {
	value, ok := declaredEnvironmentValue(step, "BASHOPTS")
	return ok && !strings.Contains(value, "${{") && slices.Contains(strings.Split(value, ":"), "xpg_echo")
}

func untrustedEnvironmentValue(step workflows.BoundStep, name string) lineBreakTaint {
	var taint lineBreakTaint
	value, ok := declaredEnvironmentValue(step, name)
	if !ok {
		return taint
	}
	for _, expression := range lineBreakExpressions(value) {
		taint = taint.join(expression.taint)
	}
	return taint
}

func declaredEnvironmentValue(step workflows.BoundStep, name string) (string, bool) {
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
			return "", false
		}
		for _, variable := range env.Vars {
			if variable.Name == nil || !strings.EqualFold(variable.Name.Value, name) {
				continue
			}
			if variable.Name.Value != name || variable.Value == nil {
				return "", false
			}
			return variable.Value.Value, true
		}
	}
	return "", false
}

// Git rejects control characters in ref names, see git-check-ref-format(1).
var gitReferenceUntrustedInputs = map[string]bool{
	"github.head_ref":                                          true,
	"github.event.pull_request.head.ref":                       true,
	"github.event.pull_request.head.label":                     true,
	"github.event.pull_request.head.repo.default_branch":       true,
	"github.event.workflow_run.head_branch":                    true,
	"github.event.workflow_run.head_repository.default_branch": true,
	"github.event.workflow_run.pull_requests.*.head.ref":       true,
	"github.event.workflow_run.referenced_workflows.*.ref":     true,
}

var lineBreakUntrustedInputRoots = func() UntrustedInputSearchRoots {
	roots := UntrustedInputSearchRoots{}
	for _, root := range BuiltinUntrustedInputs {
		if copied := untrustedInputsWithoutGitReferences(root, ""); copied != nil {
			roots.AddRoot(copied)
		}
	}
	return roots
}()

func untrustedInputsWithoutGitReferences(input *UntrustedInputMap, parent string) *UntrustedInputMap {
	path := input.Name
	if parent != "" {
		path = parent + "." + input.Name
	}
	if gitReferenceUntrustedInputs[path] {
		return nil
	}
	if len(input.Children) == 0 {
		return NewUntrustedInputMap(input.Name)
	}
	var children []*UntrustedInputMap
	for _, child := range input.Children {
		if copied := untrustedInputsWithoutGitReferences(child, path); copied != nil {
			children = append(children, copied)
		}
	}
	if len(children) == 0 {
		return nil
	}
	return NewUntrustedInputMap(input.Name, children...)
}

// toJSON escapes control characters in JSON strings as backslash sequences.
func expressionLineBreakTaint(expression syntax.Node, source string) lineBreakTaint {
	checker := NewUntrustedInputChecker(lineBreakUntrustedInputRoots)
	var serialized []syntax.Span
	syntax.Visit(expression, func(node, _ syntax.Node, entering bool) {
		if entering {
			if call, ok := node.(*syntax.FuncCallNode); ok && strings.EqualFold(call.Callee, "toJSON") {
				serialized = append(serialized, syntax.ExpressionSpan(call))
			}
			checker.OnVisitNodeEnter(node)
		} else {
			checker.OnVisitNodeLeave(node)
		}
	})
	checker.OnVisitEnd()
	var taint lineBreakTaint
	for _, found := range checker.Errs() {
		inside := false
		for _, span := range serialized {
			inside = inside || span.Start <= found.Offset && found.EndOffset <= span.End
		}
		if !inside {
			return untrustedTaint(source)
		}
		taint = lineBreakTaint{source: source, backslash: true}
	}
	return taint
}

type lineBreakExpression struct {
	first, last int
	taint       lineBreakTaint
}

func lineBreakExpressions(text string) []lineBreakExpression {
	var expressions []lineBreakExpression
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
		expressions = append(expressions, lineBreakExpression{first: first, last: last, taint: expressionLineBreakTaint(node, text[first:last])})
		offset = last
	}
	return expressions
}

// An echo that interprets escapes turns a backslash sequence into a line break.
type lineBreakTaint struct {
	source                              string
	origin                              *valueOrigin
	lineFeed, carriageReturn, backslash bool
}

type valueOrigin struct {
	first, last int
	variable    string
}

func untrustedTaint(source string) lineBreakTaint {
	return lineBreakTaint{source: source, lineFeed: true, carriageReturn: true, backslash: true}
}

func (t lineBreakTaint) reportable(interpretsEscapes bool) bool {
	return t.lineFeed || t.carriageReturn || interpretsEscapes && t.backslash
}

func (t lineBreakTaint) join(other lineBreakTaint) lineBreakTaint {
	if t.source == "" || !t.reportable(true) {
		t.source, t.origin = other.source, other.origin
	}
	t.lineFeed = t.lineFeed || other.lineFeed
	t.carriageReturn = t.carriageReturn || other.carriageReturn
	t.backslash = t.backslash || other.backslash
	if !t.reportable(true) {
		t.source, t.origin = "", nil
	}
	return t
}

func (t lineBreakTaint) without(characters map[byte]bool) lineBreakTaint {
	t.lineFeed = t.lineFeed && !characters['\n']
	t.carriageReturn = t.carriageReturn && !characters['\r']
	t.backslash = t.backslash && !characters['\\']
	if !t.reportable(true) {
		t.source, t.origin = "", nil
	}
	return t
}

type workflowCommandLine uint8

const (
	commandPrefixPending workflowCommandLine = iota
	commandLineKnown
	commandLineOther
)

type outputLine struct {
	state                             workflowCommandLine
	prefix, command, shape, stopToken string
}

const (
	variableMarker     = "\x00"
	unknownValueMarker = "\x01"
)

// The runner reads output with StreamReader.ReadLine, which ends a line at \r or \n.
func (l outputLine) write(text string) outputLine {
	for {
		line := text
		index := strings.IndexAny(text, "\r\n")
		if index >= 0 {
			line = text[:index]
		}
		l.shape += line
		if l.state == commandPrefixPending {
			l.prefix += line
			l.state, l.command = workflowCommandPrefix(l.prefix)
		}
		if index < 0 {
			return l
		}
		text = text[index+1:]
		l = l.end()
	}
}

func (l outputLine) value(marker string) outputLine {
	if l.state == commandPrefixPending {
		l.state = commandLineOther
	}
	l.shape += marker
	return l
}

// The runner stops processing at ::stop-commands::TOKEN and resumes at a line
// that starts with ::TOKEN::, see actions/runner ActionCommandManager.TryProcessCommand.
func (l outputLine) end() outputLine {
	shape := strings.TrimLeft(l.shape, " \t\v\f")
	const stop = "::stop-commands::"
	switch {
	case l.stopToken == "" && len(shape) > len(stop) && strings.EqualFold(shape[:len(stop)], stop):
		if token := shape[len(stop):]; strings.Count(token, variableMarker) == 2 && strings.HasPrefix(token, variableMarker) && strings.HasSuffix(token, variableMarker) {
			l.stopToken = strings.Trim(token, variableMarker)
		}
	case l.stopToken != "" && strings.HasPrefix(shape, "::"+variableMarker+l.stopToken+variableMarker+"::"):
		l.stopToken = ""
	}
	return outputLine{stopToken: l.stopToken}
}

func (l outputLine) reset() outputLine {
	return outputLine{stopToken: l.stopToken}
}

func (l outputLine) join(other outputLine) outputLine {
	stopToken := l.stopToken
	if stopToken != other.stopToken {
		stopToken = ""
	}
	l.stopToken, other.stopToken = stopToken, stopToken
	switch {
	case l == other, l.state == commandLineKnown:
		return l
	case other.state == commandLineKnown:
		return other
	}
	return outputLine{state: commandLineOther, stopToken: stopToken}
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

type shellState struct {
	variables     map[string]lineBreakTaint
	unpredictable map[string]bool
	functions     map[string][]*shellsyntax.Stmt
	positional    []lineBreakTaint
	descriptors   map[string]bool
	line          outputLine
	xpgEcho       bool
}

func newShellState() shellState {
	return shellState{variables: map[string]lineBreakTaint{}, unpredictable: map[string]bool{}, functions: map[string][]*shellsyntax.Stmt{}, descriptors: map[string]bool{"1": true, "2": true}}
}

func (s shellState) clone() shellState {
	return shellState{variables: maps.Clone(s.variables), unpredictable: maps.Clone(s.unpredictable), functions: maps.Clone(s.functions), positional: slices.Clone(s.positional), descriptors: maps.Clone(s.descriptors), line: s.line, xpgEcho: s.xpgEcho}
}

func (s shellState) allPositional() lineBreakTaint {
	var all lineBreakTaint
	for _, taint := range s.positional {
		all = all.join(taint)
	}
	return all
}

// The echo of dash, Ubuntu's sh, accepts only -n and always interprets escapes, and the echo of bash, BusyBox and GNU coreutils interprets them only with -e.
type echoBehavior struct {
	options                                         string
	interpretsByDefault, hexadecimal, honorsXPGEcho bool
}

var (
	bashEcho      = echoBehavior{options: "neE", hexadecimal: true, honorsXPGEcho: true}
	dashEcho      = echoBehavior{options: "n", interpretsByDefault: true}
	coreutilsEcho = echoBehavior{options: "neE", hexadecimal: true}
)

type workflowCommandAnalysis struct {
	text              string
	expressions       map[int]lineBreakExpression
	echoes            []echoBehavior
	untrustedVariable func(string) lineBreakTaint
	environment       map[string]lineBreakTaint
	values            []workflowCommandValue
	reported          map[[2]int]bool
	calling           map[string]bool
}

func unencodedWorkflowCommandValues(text string, variant shellsyntax.LangVariant, xpgEcho bool, untrustedVariable func(string) lineBreakTaint) []workflowCommandValue {
	expressions := lineBreakExpressions(text)
	if strings.Contains(text, "${{") && expressions == nil {
		return nil
	}
	masked := []byte(text)
	analysis := workflowCommandAnalysis{
		text:              text,
		expressions:       map[int]lineBreakExpression{},
		echoes:            []echoBehavior{bashEcho},
		untrustedVariable: untrustedVariable,
		environment:       map[string]lineBreakTaint{},
		reported:          map[[2]int]bool{},
		calling:           map[string]bool{},
	}
	if variant == shellsyntax.LangPOSIX {
		analysis.echoes = []echoBehavior{dashEcho, bashEcho}
	}
	for _, expression := range expressions {
		analysis.expressions[expression.first] = expression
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
	state := newShellState()
	state.xpgEcho = xpgEcho
	analysis.statements(file.Stmts, state, true)
	return analysis.values
}

func (a *workflowCommandAnalysis) lookup(state shellState, name string) lineBreakTaint {
	if name == "@" || name == "*" {
		return state.allPositional()
	}
	if index, err := strconv.Atoi(name); err == nil && index > 0 {
		if index <= len(state.positional) {
			return state.positional[index-1]
		}
		return lineBreakTaint{}
	}
	if taint, ok := state.variables[name]; ok {
		return taint
	}
	taint, ok := a.environment[name]
	if !ok {
		taint = a.untrustedVariable(name)
		a.environment[name] = taint
	}
	return taint
}

func (a *workflowCommandAnalysis) join(left, right shellState) shellState {
	joined := newShellState()
	joined.line = left.line.join(right.line)
	joined.xpgEcho = left.xpgEcho || right.xpgEcho
	joined.descriptors = map[string]bool{}
	for _, descriptors := range []map[string]bool{left.descriptors, right.descriptors} {
		for descriptor := range descriptors {
			joined.descriptors[descriptor] = left.descriptors[descriptor] || right.descriptors[descriptor]
		}
	}
	for i := range max(len(left.positional), len(right.positional)) {
		var taint lineBreakTaint
		for _, side := range [][]lineBreakTaint{left.positional, right.positional} {
			if i < len(side) {
				taint = taint.join(side[i])
			}
		}
		joined.positional = append(joined.positional, taint)
	}
	for _, variables := range []map[string]lineBreakTaint{left.variables, right.variables} {
		for name := range variables {
			joined.variables[name] = a.lookup(left, name).join(a.lookup(right, name))
		}
	}
	for name := range left.unpredictable {
		if left.unpredictable[name] && right.unpredictable[name] {
			joined.unpredictable[name] = true
		}
	}
	for _, functions := range []map[string][]*shellsyntax.Stmt{left.functions, right.functions} {
		for name := range functions {
			if _, joinedAlready := joined.functions[name]; joinedAlready {
				continue
			}
			var bodies []*shellsyntax.Stmt
			for _, side := range []map[string][]*shellsyntax.Stmt{left.functions, right.functions} {
				definitions, defined := side[name]
				if !defined {
					definitions = []*shellsyntax.Stmt{nil}
				}
				for _, body := range definitions {
					if !slices.Contains(bodies, body) {
						bodies = append(bodies, body)
					}
				}
			}
			joined.functions[name] = bodies
		}
	}
	return joined
}

func (a *workflowCommandAnalysis) statements(statements []*shellsyntax.Stmt, state shellState, output bool) shellState {
	for _, statement := range statements {
		state = a.statement(statement, state, output)
	}
	return state
}

// The runner processes workflow commands on stdout and stderr, and the shell applies redirections from left to right.
func redirectedDescriptors(descriptors map[string]bool, functions map[string][]*shellsyntax.Stmt, redirects []*shellsyntax.Redirect) map[string]bool {
	reachesRunner := maps.Clone(descriptors)
	for _, redirect := range redirects {
		descriptor := "1"
		if redirect.N != nil {
			descriptor = redirect.N.Value
		}
		switch redirect.Op {
		case shellsyntax.RdrIn, shellsyntax.DplIn, shellsyntax.Hdoc, shellsyntax.DashHdoc, shellsyntax.WordHdoc:
		case shellsyntax.RdrAll, shellsyntax.AppAll, shellsyntax.RdrAllClob, shellsyntax.AppAllClob:
			copies := outputTargetReachesRunner(redirect.Word, reachesRunner, functions)
			reachesRunner["1"], reachesRunner["2"] = copies, copies
		case shellsyntax.RdrOut, shellsyntax.AppOut, shellsyntax.RdrClob, shellsyntax.AppClob, shellsyntax.RdrInOut:
			reachesRunner[descriptor] = outputTargetReachesRunner(redirect.Word, reachesRunner, functions)
		case shellsyntax.DplOut:
			reachesRunner[descriptor] = redirect.Word != nil && reachesRunner[redirect.Word.Lit()]
		}
	}
	return reachesRunner
}

// Bash and Linux open /dev/stdout, /dev/stderr, /dev/fd/N and /proc/self/fd/N as a copy of the descriptor in effect.
func outputTargetReachesRunner(word *shellsyntax.Word, descriptors map[string]bool, functions map[string][]*shellsyntax.Stmt) bool {
	if word == nil || len(word.Parts) == 0 {
		return false
	}
	if substitution, ok := word.Parts[0].(*shellsyntax.ProcSubst); ok {
		return len(word.Parts) == 1 && substitution.Op == shellsyntax.CmdOut && len(substitution.Stmts) == 1 && copiesInputToOutput(substitution.Stmts[0], descriptors, functions)
	}
	target, literal := scripts.LiteralShellWord(word.Parts)
	if !literal {
		return false
	}
	switch target {
	case "/dev/stdout":
		return descriptors["1"]
	case "/dev/stderr":
		return descriptors["2"]
	}
	for _, prefix := range []string{"/dev/fd/", "/proc/self/fd/"} {
		if descriptor, found := strings.CutPrefix(target, prefix); found {
			return descriptors[descriptor]
		}
	}
	return false
}

func execOperands(arguments []*shellsyntax.Word) []*shellsyntax.Word {
	for len(arguments) > 0 && strings.HasPrefix(arguments[0].Lit(), "-") {
		option := arguments[0].Lit()
		arguments = arguments[1:]
		if option == "--" {
			break
		}
		if strings.HasSuffix(option, "a") && len(arguments) > 0 {
			arguments = arguments[1:]
		}
	}
	return arguments
}

// GNU env takes an argument after -a, -u, -C and -S, and -S splits its argument into further words.
func envOperands(arguments []*shellsyntax.Word) ([]*shellsyntax.Word, bool) {
	for len(arguments) > 0 {
		option, _ := scripts.LiteralShellWord(arguments[0].Parts)
		if option != "-" && (len(option) < 2 || option[0] != '-') {
			break
		}
		arguments = arguments[1:]
		if option == "--" {
			break
		}
		if long, found := strings.CutPrefix(option, "--"); found {
			name, _, attached := strings.Cut(long, "=")
			switch name {
			case "split-string":
				return nil, false
			case "argv0", "unset", "chdir", "env0-from":
				if !attached && len(arguments) > 0 {
					arguments = arguments[1:]
				}
			}
			continue
		}
		for i := 1; i < len(option); i++ {
			if option[i] == 'S' {
				return nil, false
			}
			if strings.IndexByte("auC", option[i]) >= 0 {
				if i == len(option)-1 && len(arguments) > 0 {
					arguments = arguments[1:]
				}
				break
			}
		}
	}
	for len(arguments) > 0 {
		literal, ok := arguments[0].Parts[0].(*shellsyntax.Lit)
		if !ok || !strings.Contains(literal.Value, "=") {
			break
		}
		arguments = arguments[1:]
	}
	return arguments, true
}

func (a *workflowCommandAnalysis) statement(statement *shellsyntax.Stmt, state shellState, output bool) shellState {
	descriptors := redirectedDescriptors(state.descriptors, state.functions, statement.Redirs)
	output = output && descriptors["1"]
	if statement.Background || statement.Coprocess || statement.Disown {
		a.command(statement.Cmd, state.clone(), output)
		state.line = state.line.reset()
		return state
	}
	if call, ok := statement.Cmd.(*shellsyntax.CallExpr); ok && len(call.Args) > 0 && call.Args[0].Lit() == "exec" && len(execOperands(call.Args[1:])) == 0 {
		state.descriptors = descriptors
		return state
	}
	after := a.command(statement.Cmd, state, output)
	if !output {
		after.line = state.line
	}
	return after
}

func (a *workflowCommandAnalysis) command(command shellsyntax.Command, state shellState, output bool) shellState {
	switch command := command.(type) {
	case *shellsyntax.CallExpr:
		return a.call(command, state, output)
	case *shellsyntax.DeclClause:
		return a.assign(command.Args, state)
	case *shellsyntax.Block:
		return a.statements(command.Stmts, state, output)
	case *shellsyntax.Subshell:
		inner := a.statements(command.Stmts, state.clone(), output)
		state.line = inner.line
		return state
	case *shellsyntax.IfClause:
		return a.ifClause(command, state, output)
	case *shellsyntax.WhileClause:
		return a.loop(command.Cond, command.Do, nil, state, output)
	case *shellsyntax.ForClause:
		iteration, ok := command.Loop.(*shellsyntax.WordIter)
		if !ok || iteration.Name == nil {
			return a.loop(nil, command.Do, nil, state, output)
		}
		return a.loop(nil, command.Do, iteration, state, output)
	case *shellsyntax.CaseClause:
		joined := state
		for _, item := range command.Items {
			joined = a.join(joined, a.statements(item.Stmts, state.clone(), output))
		}
		return joined
	case *shellsyntax.BinaryCmd:
		return a.binary(command, state, output)
	case *shellsyntax.FuncDecl:
		if command.Body != nil {
			a.statement(command.Body, state.clone(), output)
			if command.Name != nil {
				state.functions[command.Name.Value] = []*shellsyntax.Stmt{command.Body}
			}
		}
		return state
	case *shellsyntax.TimeClause:
		if command.Stmt != nil {
			return a.statement(command.Stmt, state, output)
		}
	}
	state.line = state.line.reset()
	return state
}

func (a *workflowCommandAnalysis) ifClause(clause *shellsyntax.IfClause, state shellState, output bool) shellState {
	if len(clause.Cond) == 0 {
		return a.statements(clause.Then, state, output)
	}
	condition := a.statements(clause.Cond, state, output)
	then := a.statements(clause.Then, condition.clone(), output)
	otherwise := condition
	if clause.Else != nil {
		otherwise = a.ifClause(clause.Else, condition.clone(), output)
	}
	return a.join(then, otherwise)
}

func (a *workflowCommandAnalysis) loop(condition, body []*shellsyntax.Stmt, words *shellsyntax.WordIter, state shellState, output bool) shellState {
	entry := state
	for range 2 {
		entry = a.statements(condition, entry, output)
		iteration := entry.clone()
		if words != nil {
			taint := entry.allPositional()
			if words.InPos.IsValid() {
				taint = lineBreakTaint{}
				for _, word := range words.Items {
					taint = taint.join(a.wordTaint(word.Parts, entry))
				}
			}
			iteration.variables[words.Name.Value] = taint
			delete(iteration.unpredictable, words.Name.Value)
		}
		entry = a.join(entry, a.statements(body, iteration, output))
	}
	return entry
}

func (a *workflowCommandAnalysis) binary(command *shellsyntax.BinaryCmd, state shellState, output bool) shellState {
	if command.Op == shellsyntax.AndStmt || command.Op == shellsyntax.OrStmt {
		left := a.statement(command.X, state, output)
		return a.join(left, a.statement(command.Y, left.clone(), output))
	}
	passes := output && copiesInputToOutput(command.Y, state.descriptors, state.functions)
	left := a.statement(command.X, state.clone(), passes)
	right := a.statement(command.Y, state.clone(), output)
	state.line = right.line
	if passes {
		state.line = left.line
	}
	return state
}

type inputFlow struct {
	copies, unread, exits, stops bool
}

var (
	inputConsumed = inputFlow{}
	inputUnread   = inputFlow{unread: true}
)

func (f inputFlow) continues() bool {
	return !f.copies && f.unread && !f.exits && !f.stops
}

func joinInputFlows(flows ...inputFlow) inputFlow {
	joined := inputFlow{unread: true, exits: true, stops: true}
	for _, flow := range flows {
		joined.copies = joined.copies || flow.copies
		joined.unread = joined.unread && flow.unread
		joined.exits = joined.exits && flow.exits
		joined.stops = joined.stops && (flow.stops || flow.exits)
	}
	joined.stops = joined.stops && !joined.exits
	return joined
}

// Bash gives a background command in a script /dev/null as its standard input.
func listInputFlow(statements []*shellsyntax.Stmt, descriptors map[string]bool, functions map[string][]*shellsyntax.Stmt) inputFlow {
	for _, statement := range statements {
		if statement.Background {
			continue
		}
		if flow := statementInputFlow(statement, descriptors, functions); !flow.continues() {
			return flow
		}
	}
	return inputUnread
}

func ifInputFlow(clause *shellsyntax.IfClause, descriptors map[string]bool, functions map[string][]*shellsyntax.Stmt) inputFlow {
	if len(clause.Cond) == 0 {
		return listInputFlow(clause.Then, descriptors, functions)
	}
	if condition := listInputFlow(clause.Cond, descriptors, functions); !condition.continues() {
		return condition
	}
	otherwise := inputUnread
	if clause.Else != nil {
		otherwise = ifInputFlow(clause.Else, descriptors, functions)
	}
	return joinInputFlows(listInputFlow(clause.Then, descriptors, functions), otherwise)
}

func substitutionReadsInput(node shellsyntax.Node) bool {
	reads := false
	shellsyntax.Walk(node, func(node shellsyntax.Node) bool {
		switch node := node.(type) {
		case *shellsyntax.CmdSubst:
			reads = true
		case *shellsyntax.ProcSubst:
			reads = reads || node.Op == shellsyntax.CmdIn
			return false
		}
		return !reads
	})
	return reads
}

func caseInputFlow(clause *shellsyntax.CaseClause, descriptors map[string]bool, functions map[string][]*shellsyntax.Stmt) inputFlow {
	if substitutionReadsInput(clause.Word) {
		return inputConsumed
	}
	var flows []inputFlow
	exhaustive := false
	for _, item := range clause.Items {
		for _, pattern := range item.Patterns {
			if substitutionReadsInput(pattern) {
				return inputConsumed
			}
			exhaustive = exhaustive || pattern.Lit() == "*"
		}
		flows = append(flows, listInputFlow(item.Stmts, descriptors, functions))
	}
	if !exhaustive {
		flows = append(flows, inputUnread)
	}
	return joinInputFlows(flows...)
}

var commandsWithoutInput = map[string]bool{
	":": true, "true": true, "false": true, "echo": true, "printf": true, "test": true, "[": true,
	"cd": true, "mkdir": true, "touch": true, "set": true, "shopt": true, "unset": true, "shift": true, "export": true,
}

// Bash read stops at the first newline unless -d or -N changes the delimiter or the count.
func readLeavesInput(arguments []*shellsyntax.Word) bool {
	for i := 0; i < len(arguments); i++ {
		option, _ := scripts.LiteralShellWord(arguments[i].Parts)
		if len(option) < 2 || option[0] != '-' {
			return true
		}
		for j := 1; j < len(option); j++ {
			if option[j] == 'd' || option[j] == 'N' {
				return false
			}
			if strings.IndexByte("aintpu", option[j]) >= 0 {
				if j == len(option)-1 {
					i++
				}
				break
			}
		}
	}
	return true
}

func statementInputFlow(statement *shellsyntax.Stmt, inherited map[string]bool, functions map[string][]*shellsyntax.Stmt) inputFlow {
	redirected := false
	for _, redirect := range statement.Redirs {
		if redirect.Word != nil && substitutionReadsInput(redirect.Word) || redirect.Hdoc != nil && substitutionReadsInput(redirect.Hdoc) {
			return inputConsumed
		}
		switch redirect.Op {
		case shellsyntax.RdrIn, shellsyntax.RdrInOut, shellsyntax.DplIn, shellsyntax.Hdoc, shellsyntax.DashHdoc, shellsyntax.WordHdoc:
			redirected = redirected || redirect.N == nil || redirect.N.Value == "0"
		case shellsyntax.RdrOut, shellsyntax.AppOut, shellsyntax.DplOut, shellsyntax.RdrClob, shellsyntax.AppClob,
			shellsyntax.RdrAll, shellsyntax.RdrAllClob, shellsyntax.AppAll, shellsyntax.AppAllClob:
		}
	}
	flow := commandInputFlow(statement.Cmd, inherited, redirectedDescriptors(inherited, functions, statement.Redirs), functions)
	if redirected {
		return inputFlow{unread: true, exits: flow.exits, stops: flow.stops}
	}
	return flow
}

func commandInputFlow(command shellsyntax.Command, inherited, descriptors map[string]bool, functions map[string][]*shellsyntax.Stmt) inputFlow {
	switch command := command.(type) {
	case *shellsyntax.CallExpr:
		return callInputFlow(command, inherited, descriptors, functions)
	case *shellsyntax.DeclClause, *shellsyntax.ArithmCmd, *shellsyntax.TestClause:
		if substitutionReadsInput(command) {
			return inputConsumed
		}
		return inputUnread
	case *shellsyntax.FuncDecl:
		return inputUnread
	case *shellsyntax.Block:
		return listInputFlow(command.Stmts, descriptors, functions)
	case *shellsyntax.Subshell:
		flow := listInputFlow(command.Stmts, descriptors, functions)
		return inputFlow{copies: flow.copies, unread: flow.unread}
	case *shellsyntax.IfClause:
		return ifInputFlow(command, descriptors, functions)
	case *shellsyntax.CaseClause:
		return caseInputFlow(command, descriptors, functions)
	case *shellsyntax.BinaryCmd:
		switch command.Op {
		case shellsyntax.Pipe, shellsyntax.PipeAll:
			piped := maps.Clone(descriptors)
			piped["1"] = true
			if command.Op == shellsyntax.PipeAll {
				piped["2"] = true
			}
			first := statementInputFlow(command.X, piped, functions)
			if first.copies {
				return inputFlow{copies: statementInputFlow(command.Y, descriptors, functions).copies}
			}
			return inputFlow{unread: first.unread}
		case shellsyntax.AndStmt, shellsyntax.OrStmt:
			first := statementInputFlow(command.X, descriptors, functions)
			if !first.continues() {
				return first
			}
			return joinInputFlows(inputUnread, statementInputFlow(command.Y, descriptors, functions))
		}
	case *shellsyntax.WhileClause:
		finite := command.Until && readsLines(command.Cond) || breaksUnconditionally(command.Do)
		return loopInputFlow(slices.Concat(command.Cond, command.Do), finite, descriptors, functions)
	case *shellsyntax.ForClause:
		if substitutionReadsInput(command.Loop) {
			return inputConsumed
		}
		_, words := command.Loop.(*shellsyntax.WordIter)
		return loopInputFlow(command.Do, words || breaksUnconditionally(command.Do), descriptors, functions)
	case *shellsyntax.TimeClause:
		if command.Stmt != nil {
			return statementInputFlow(command.Stmt, descriptors, functions)
		}
	}
	return inputConsumed
}

// A loop that runs read without a bound repeats it until the input ends, and an until loop ends at the first successful read.
func loopInputFlow(statements []*shellsyntax.Stmt, finite bool, descriptors map[string]bool, functions map[string][]*shellsyntax.Stmt) inputFlow {
	flow := listInputFlow(statements, descriptors, functions)
	if flow.exits {
		return inputConsumed
	}
	return inputFlow{copies: flow.copies, unread: flow.unread && (finite || !readsLines(statements))}
}

func readsLines(statements []*shellsyntax.Stmt) bool {
	reads := false
	for _, statement := range statements {
		shellsyntax.Walk(statement, func(node shellsyntax.Node) bool {
			call, ok := node.(*shellsyntax.CallExpr)
			reads = reads || ok && len(call.Args) > 0 && call.Args[0].Lit() == "read"
			return !reads
		})
	}
	return reads
}

func breaksUnconditionally(statements []*shellsyntax.Stmt) bool {
	return slices.ContainsFunc(statements, func(statement *shellsyntax.Stmt) bool {
		call, ok := statement.Cmd.(*shellsyntax.CallExpr)
		return ok && !statement.Background && len(call.Args) > 0 && call.Args[0].Lit() == "break"
	})
}

func copiesInputToOutput(statement *shellsyntax.Stmt, descriptors map[string]bool, functions map[string][]*shellsyntax.Stmt) bool {
	return statementInputFlow(statement, descriptors, functions).copies
}

// Bash expands process substitutions in the arguments of a command before it applies the command's redirections.
func callInputFlow(call *shellsyntax.CallExpr, inherited, descriptors map[string]bool, functions map[string][]*shellsyntax.Stmt) inputFlow {
	if substitutionReadsInput(call) {
		return inputConsumed
	}
	if len(call.Args) == 0 {
		return inputUnread
	}
	name := call.Args[0].Lit()
	if bodies, defined := functions[name]; defined {
		inner := maps.Clone(functions)
		delete(inner, name)
		flows := make([]inputFlow, 0, len(bodies))
		for _, body := range bodies {
			flow := inputUnread
			if body != nil {
				flow = statementInputFlow(body, descriptors, inner)
				flow.stops = false
			}
			flows = append(flows, flow)
		}
		return joinInputFlows(flows...)
	}
	var operands []*shellsyntax.Word
	for _, argument := range call.Args[1:] {
		if word, _ := scripts.LiteralShellWord(argument.Parts); len(word) < 2 || word[0] != '-' {
			operands = append(operands, argument)
		}
	}
	switch name {
	case "break", "continue", "return":
		return inputFlow{unread: true, stops: true}
	case "exit":
		return inputFlow{unread: true, exits: true}
	case "read":
		if readLeavesInput(call.Args[1:]) {
			return inputUnread
		}
	case "tee":
		copies := descriptors["1"]
		for _, operand := range operands {
			if _, substituted := operand.Parts[0].(*shellsyntax.ProcSubst); substituted && outputTargetReachesRunner(operand, inherited, functions) || !substituted && outputTargetReachesRunner(operand, descriptors, functions) {
				copies = true
			}
		}
		return inputFlow{copies: copies}
	case "cat":
		reads := len(operands) == 0
		for _, operand := range operands {
			if word, _ := scripts.LiteralShellWord(operand.Parts); word == "-" {
				reads = true
			}
		}
		if !reads {
			return inputUnread
		}
		return inputFlow{copies: descriptors["1"]}
	default:
		if commandsWithoutInput[name] {
			return inputUnread
		}
	}
	return inputConsumed
}

func (a *workflowCommandAnalysis) assign(assignments []*shellsyntax.Assign, state shellState) shellState {
	for _, assignment := range assignments {
		if assignment.Name == nil || assignment.Naked {
			continue
		}
		name := assignment.Name.Value
		var taint lineBreakTaint
		substituted := false
		if assignment.Value != nil {
			taint = a.wordTaint(assignment.Value.Parts, state)
			shellsyntax.Walk(assignment.Value, func(node shellsyntax.Node) bool {
				_, command := node.(*shellsyntax.CmdSubst)
				substituted = substituted || command
				return !command
			})
		}
		if assignment.Append {
			taint = a.lookup(state, name).join(taint)
			substituted = substituted || state.unpredictable[name]
		}
		state.variables[name] = taint
		state.unpredictable[name] = substituted && !taint.reportable(true)
	}
	return state
}

func (a *workflowCommandAnalysis) call(call *shellsyntax.CallExpr, state shellState, output bool) shellState {
	if len(call.Args) == 0 {
		return a.assign(call.Assigns, state)
	}
	name, arguments := call.Args[0].Lit(), call.Args[1:]
	skipsFunctions, external := false, false
	for len(arguments) > 0 && (name == "env" || !external && (name == "builtin" || name == "command" || name == "exec")) {
		builtinOnly := name == "builtin"
		switch name {
		case "env":
			operands, parsed := envOperands(arguments)
			if !parsed {
				state.line = state.line.reset()
				return state
			}
			arguments, external = operands, true
		case "exec":
			arguments, external = execOperands(arguments), true
		case "command":
			for len(arguments) > 0 && strings.HasPrefix(arguments[0].Lit(), "-") {
				if strings.ContainsAny(arguments[0].Lit(), "vV") {
					state.line = state.line.reset()
					return state
				}
				arguments = arguments[1:]
			}
		}
		if len(arguments) == 0 {
			break
		}
		name, arguments, skipsFunctions = arguments[0].Lit(), arguments[1:], true
		if builtinOnly && (name == "env" || strings.Contains(name, "/")) {
			state.line = state.line.reset()
			return state
		}
	}
	if bodies, defined := state.functions[name]; defined && !skipsFunctions && !a.calling[name] {
		return a.callFunction(name, bodies, arguments, state, output)
	}
	if strings.Contains(name, "/") {
		name, external = path.Base(name), true
	}
	if external {
		if name == "echo" && output {
			state.line = a.echo([]echoBehavior{coreutilsEcho}, arguments, state)
			return state
		}
		state.line = state.line.reset()
		return state
	}
	switch name {
	case "echo":
		if output {
			state.line = a.echo(a.echoes, arguments, state)
		}
		return state
	case "shift":
		state.positional = shiftedPositional(state.positional, arguments)
	case "set":
		for i := 0; i < len(arguments); i++ {
			word, _ := scripts.LiteralShellWord(arguments[i].Parts)
			if word == "--" || word == "-" {
				state.positional = a.argumentTaints(arguments[i+1:], state)
				break
			}
			if len(word) > 1 && (word[0] == '-' || word[0] == '+') {
				if strings.ContainsRune(word[1:], 'o') {
					i++
				}
				continue
			}
			state.positional = a.argumentTaints(arguments[i:], state)
			break
		}
	case "unset":
		functions, variables := false, false
		for _, argument := range arguments {
			word := argument.Lit()
			if strings.HasPrefix(word, "-") {
				functions = functions || strings.ContainsRune(word, 'f')
				variables = variables || strings.ContainsRune(word, 'v')
				continue
			}
			_, assigned := state.variables[word]
			if functions || !variables && !assigned {
				delete(state.functions, word)
			}
			if !functions {
				state.variables[word] = lineBreakTaint{}
				delete(state.unpredictable, word)
			}
		}
	case "read", "mapfile", "readarray", "getopts":
		for _, argument := range arguments {
			if name := argument.Lit(); name != "" && !strings.HasPrefix(name, "-") {
				state.variables[name] = lineBreakTaint{}
				delete(state.unpredictable, name)
			}
		}
	case "shopt":
		set, unset, setOption := false, false, false
		for _, argument := range arguments {
			word, _ := scripts.LiteralShellWord(argument.Parts)
			if len(word) > 1 && word[0] == '-' {
				set = set || strings.ContainsRune(word, 's')
				unset = unset || strings.ContainsRune(word, 'u')
				setOption = setOption || strings.ContainsRune(word, 'o')
				continue
			}
			if word == "xpg_echo" && set != unset && !setOption {
				state.xpgEcho = set
			}
		}
	case "printf":
		for i := 0; i+1 < len(arguments); i++ {
			if arguments[i].Lit() == "-v" {
				state.variables[arguments[i+1].Lit()] = lineBreakTaint{}
				delete(state.unpredictable, arguments[i+1].Lit())
			}
		}
	}
	state.line = state.line.reset()
	return state
}

// Bash leaves the positional parameters unchanged when the shift count exceeds their number.
func shiftedPositional(positional []lineBreakTaint, arguments []*shellsyntax.Word) []lineBreakTaint {
	count := 1
	if len(arguments) > 0 {
		word, literal := scripts.LiteralShellWord(arguments[0].Parts)
		parsed, err := strconv.Atoi(word)
		if !literal || err != nil || parsed < 0 {
			shifted := make([]lineBreakTaint, len(positional))
			for i := range positional {
				for _, taint := range positional[i:] {
					shifted[i] = shifted[i].join(taint)
				}
			}
			return shifted
		}
		count = parsed
	}
	if count > len(positional) {
		return positional
	}
	return slices.Clone(positional[count:])
}

func (a *workflowCommandAnalysis) argumentTaints(arguments []*shellsyntax.Word, state shellState) []lineBreakTaint {
	taints := make([]lineBreakTaint, 0, len(arguments))
	for _, argument := range arguments {
		taints = append(taints, a.argumentTaint(argument.Parts, state))
	}
	return taints
}

func (a *workflowCommandAnalysis) callFunction(name string, bodies []*shellsyntax.Stmt, arguments []*shellsyntax.Word, state shellState, output bool) shellState {
	saved := state.positional
	bound := state.clone()
	bound.positional = a.argumentTaints(arguments, state)
	a.calling[name] = true
	var joined shellState
	for i, body := range bodies {
		result := bound.clone()
		if body == nil {
			result.line = result.line.reset()
		} else {
			result = a.statement(body, result, output)
		}
		if i == 0 {
			joined = result
		} else {
			joined = a.join(joined, result)
		}
	}
	delete(a.calling, name)
	joined.positional = saved
	return joined
}

func (a *workflowCommandAnalysis) argumentTaint(parts []shellsyntax.WordPart, state shellState) lineBreakTaint {
	var taint lineBreakTaint
	for _, segment := range a.wordSegments(parts, false, state, nil) {
		if segment.taint.reportable(true) && segment.taint.origin == nil {
			segment.taint.origin = &valueOrigin{first: segment.first, last: segment.last, variable: segment.variable}
		}
		taint = taint.join(segment.taint)
	}
	return taint
}

type echoSegment struct {
	literal             string
	isLiteral           bool
	first, last         int
	variable, parameter string
	taint               lineBreakTaint
}

func (a *workflowCommandAnalysis) echo(behaviors []echoBehavior, arguments []*shellsyntax.Word, state shellState) outputLine {
	var joined outputLine
	for i, behavior := range behaviors {
		line := a.echoWith(behavior, arguments, state)
		if i == 0 {
			joined = line
		} else {
			joined = joined.join(line)
		}
	}
	return joined
}

func (a *workflowCommandAnalysis) echoWith(behavior echoBehavior, arguments []*shellsyntax.Word, state shellState) outputLine {
	interprets, newline := behavior.interpretsByDefault || behavior.honorsXPGEcho && state.xpgEcho, true
	for len(arguments) > 0 {
		option, _ := scripts.LiteralShellWord(arguments[0].Parts)
		if len(option) < 2 || option[0] != '-' || strings.Trim(option[1:], behavior.options) != "" {
			break
		}
		for _, flag := range option[1:] {
			switch flag {
			case 'n':
				newline = false
			case 'e':
				interprets = true
			case 'E':
				interprets = false
			}
		}
		arguments = arguments[1:]
	}
	var segments []echoSegment
	for i, argument := range arguments {
		if i > 0 {
			segments = append(segments, echoSegment{literal: " ", isLiteral: true})
		}
		segments = a.wordSegments(argument.Parts, false, state, segments)
	}
	line := state.line
	for _, segment := range segments {
		if !segment.isLiteral {
			origin := valueOrigin{first: segment.first, last: segment.last, variable: segment.variable}
			if segment.taint.origin != nil {
				origin = *segment.taint.origin
			}
			span := [2]int{origin.first, origin.last}
			if line.state == commandLineKnown && line.stopToken == "" && segment.taint.reportable(interprets) && !a.reported[span] {
				a.reported[span] = true
				a.values = append(a.values, workflowCommandValue{first: origin.first, last: origin.last, command: line.command, variable: origin.variable, source: segment.taint.source})
			}
			marker := unknownValueMarker
			if segment.parameter != "" && state.unpredictable[segment.parameter] {
				marker = variableMarker + segment.parameter + variableMarker
			}
			line = line.value(marker)
			continue
		}
		text, stopped := segment.literal, false
		if interprets {
			text, stopped = echoEscapes(text, behavior.hexadecimal)
		}
		line = line.write(text)
		if stopped {
			return line
		}
	}
	if newline {
		return line.end()
	}
	return line
}

func (a *workflowCommandAnalysis) wordSegments(parts []shellsyntax.WordPart, quoted bool, state shellState, segments []echoSegment) []echoSegment {
	for _, part := range parts {
		switch part := part.(type) {
		case *shellsyntax.Lit:
			unquote := unquotedShellText
			if quoted {
				unquote = doubleQuotedShellText
			}
			segments = a.literalSegments(int(part.Pos().Offset()), int(part.End().Offset()), unquote, segments)
		case *shellsyntax.SglQuoted:
			last := int(part.Right.Offset())
			first := last - len(part.Value)
			unquote := func(text string) string { return text }
			if part.Dollar {
				unquote = ansiCQuotedText
			}
			segments = a.literalSegments(first, last, unquote, segments)
		case *shellsyntax.DblQuoted:
			segments = a.wordSegments(part.Parts, true, state, segments)
		case *shellsyntax.ParamExp:
			segment := echoSegment{first: int(part.Pos().Offset()), last: int(part.End().Offset()), taint: a.parameterTaint(part, state)}
			if part.Param != nil && segment.taint.source != "" {
				segment.variable = part.Param.Value
			}
			if part.Param != nil && part.Exp == nil && part.Repl == nil && part.Slice == nil && part.Index == nil && !part.Excl && !part.Length && part.Names == 0 {
				segment.parameter = part.Param.Value
			}
			segments = append(segments, segment)
		default:
			segments = append(segments, echoSegment{first: int(part.Pos().Offset()), last: int(part.End().Offset())})
		}
	}
	return segments
}

func (a *workflowCommandAnalysis) literalSegments(first, last int, unquote func(string) string, segments []echoSegment) []echoSegment {
	for offset := first; offset < last; {
		expression, ok := a.expressionWithin(offset, last)
		if !ok {
			return append(segments, echoSegment{literal: unquote(a.text[offset:last]), isLiteral: true})
		}
		if offset < expression.first {
			segments = append(segments, echoSegment{literal: unquote(a.text[offset:expression.first]), isLiteral: true})
		}
		segments = append(segments, echoSegment{first: expression.first, last: expression.last, taint: expression.taint})
		offset = expression.last
	}
	return segments
}

func (a *workflowCommandAnalysis) expressionWithin(first, last int) (lineBreakExpression, bool) {
	for offset := first; offset < last; offset++ {
		if expression, ok := a.expressions[offset]; ok && expression.last <= last {
			return expression, true
		}
	}
	return lineBreakExpression{}, false
}

func (a *workflowCommandAnalysis) wordTaint(parts []shellsyntax.WordPart, state shellState) lineBreakTaint {
	var taint lineBreakTaint
	for _, segment := range a.wordSegments(parts, false, state, nil) {
		taint = taint.join(segment.taint)
	}
	return taint
}

func (a *workflowCommandAnalysis) parameterTaint(expansion *shellsyntax.ParamExp, state shellState) lineBreakTaint {
	if expansion.Param == nil || expansion.Excl || expansion.Length || expansion.Width || expansion.IsSet || expansion.Names != 0 || expansion.NestedParam != nil {
		return lineBreakTaint{}
	}
	taint := a.lookup(state, expansion.Param.Value)
	if expansion.Repl != nil {
		var replacement lineBreakTaint
		if expansion.Repl.With != nil {
			replacement = a.wordTaint(expansion.Repl.With.Parts, state)
		}
		if expansion.Repl.All && expansion.Repl.Orig != nil {
			taint = taint.without(patternCharacters(expansion.Repl.Orig))
		}
		return taint.join(replacement)
	}
	if expansion.Exp == nil {
		return taint
	}
	var word lineBreakTaint
	if expansion.Exp.Word != nil {
		word = a.wordTaint(expansion.Exp.Word.Parts, state)
	}
	switch expansion.Exp.Op {
	case shellsyntax.AlternateUnset, shellsyntax.AlternateUnsetOrNull:
		return word
	case shellsyntax.DefaultUnset, shellsyntax.DefaultUnsetOrNull, shellsyntax.AssignUnset, shellsyntax.AssignUnsetOrNull, shellsyntax.ErrorUnset, shellsyntax.ErrorUnsetOrNull:
		return taint.join(word)
	case shellsyntax.OtherParamOps:
		switch expansion.Exp.Word.Lit() {
		case "Q", "A", "K", "k", "a":
			return lineBreakTaint{}
		case "E", "P":
			if taint.backslash {
				taint.lineFeed, taint.carriageReturn = true, true
			}
		}
	case shellsyntax.RemSmallSuffix, shellsyntax.RemLargeSuffix, shellsyntax.RemSmallPrefix, shellsyntax.RemLargePrefix,
		shellsyntax.MatchEmpty, shellsyntax.ArrayExclude, shellsyntax.ArrayIntersect,
		shellsyntax.UpperFirst, shellsyntax.UpperAll, shellsyntax.LowerFirst, shellsyntax.LowerAll:
	}
	return taint
}

type patternCharacter struct {
	character byte
	quoted    bool
}

func patternCharacters(word *shellsyntax.Word) map[byte]bool {
	var pattern []patternCharacter
	add := func(text string, quoted bool) {
		for i := range len(text) {
			pattern = append(pattern, patternCharacter{text[i], quoted})
		}
	}
	for _, part := range word.Parts {
		switch part := part.(type) {
		case *shellsyntax.Lit:
			raw := part.Value
			for i := 0; i < len(raw); i++ {
				if raw[i] == '\\' && i+1 < len(raw) {
					i++
					pattern = append(pattern, patternCharacter{raw[i], true})
					continue
				}
				pattern = append(pattern, patternCharacter{raw[i], false})
			}
		case *shellsyntax.SglQuoted:
			if part.Dollar {
				add(ansiCQuotedText(part.Value), true)
			} else {
				add(part.Value, true)
			}
		case *shellsyntax.DblQuoted:
			for _, inner := range part.Parts {
				literal, ok := inner.(*shellsyntax.Lit)
				if !ok {
					return nil
				}
				add(doubleQuotedShellText(literal.Value), true)
			}
		default:
			return nil
		}
	}
	matched := map[byte]bool{}
	if len(pattern) == 1 && (pattern[0].quoted || !strings.ContainsRune("*?[", rune(pattern[0].character))) {
		matched[pattern[0].character] = true
		return matched
	}
	if len(pattern) < 3 || pattern[0] != (patternCharacter{'[', false}) || pattern[len(pattern)-1] != (patternCharacter{']', false}) {
		return nil
	}
	members := pattern[1 : len(pattern)-1]
	if !members[0].quoted && (members[0].character == '!' || members[0].character == '^') {
		return nil
	}
	for i := 0; i < len(members); i++ {
		member := members[i]
		if !member.quoted && member.character == '[' {
			end := i + 1
			for end < len(members) && members[end] != (patternCharacter{']', false}) {
				end++
			}
			class := make([]byte, 0, end-i)
			for _, c := range members[i:min(end+1, len(members))] {
				class = append(class, c.character)
			}
			switch string(class) {
			case "[:space:]", "[:cntrl:]":
				matched['\n'], matched['\r'] = true, true
			case "[:punct:]":
				matched['\\'] = true
			}
			i = end
			continue
		}
		if i+2 < len(members) && members[i+1] == (patternCharacter{'-', false}) {
			for c := int(member.character); c <= int(members[i+2].character); c++ {
				matched[byte(c)] = true
			}
			i += 2
			continue
		}
		matched[member.character] = true
	}
	return matched
}

func unquotedShellText(text string) string {
	var unquoted strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] == '\\' && i+1 < len(text) {
			i++
			if text[i] == '\n' {
				continue
			}
		}
		unquoted.WriteByte(text[i])
	}
	return unquoted.String()
}

func doubleQuotedShellText(text string) string {
	var unquoted strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] == '\\' && i+1 < len(text) && strings.IndexByte("$`\"\\\n", text[i+1]) >= 0 {
			i++
			if text[i] == '\n' {
				continue
			}
		}
		unquoted.WriteByte(text[i])
	}
	return unquoted.String()
}

func ansiCQuotedText(text string) string {
	var decoded strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] != '\\' || i+1 == len(text) {
			decoded.WriteByte(text[i])
			continue
		}
		i++
		switch text[i] {
		case 'n':
			decoded.WriteByte('\n')
		case 'r':
			decoded.WriteByte('\r')
		case 't':
			decoded.WriteByte('\t')
		case 'v':
			decoded.WriteByte('\v')
		case 'f':
			decoded.WriteByte('\f')
		case 'a':
			decoded.WriteByte('\a')
		case 'b':
			decoded.WriteByte('\b')
		case 'e', 'E':
			decoded.WriteByte(0x1b)
		case 'x':
			digits := leadingDigits(text[i+1:], 2, 16)
			number, _ := strconv.ParseUint(digits, 16, 8)
			decoded.WriteByte(byte(number))
			i += len(digits)
		case '0', '1', '2', '3', '4', '5', '6', '7':
			digits := leadingDigits(text[i:], 3, 8)
			number, _ := strconv.ParseUint(digits, 8, 8)
			decoded.WriteByte(byte(number))
			i += len(digits) - 1
		default:
			decoded.WriteByte(text[i])
		}
	}
	return decoded.String()
}

func echoEscapes(text string, hexadecimal bool) (string, bool) {
	var decoded strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] != '\\' || i+1 == len(text) {
			decoded.WriteByte(text[i])
			continue
		}
		i++
		switch text[i] {
		case 'c':
			return decoded.String(), true
		case 'n':
			decoded.WriteByte('\n')
		case 'r':
			decoded.WriteByte('\r')
		case 't':
			decoded.WriteByte('\t')
		case 'v':
			decoded.WriteByte('\v')
		case 'f':
			decoded.WriteByte('\f')
		case '\\':
			decoded.WriteByte('\\')
		case '0':
			digits := leadingDigits(text[i+1:], 3, 8)
			number, _ := strconv.ParseUint("0"+digits, 8, 8)
			decoded.WriteByte(byte(number))
			i += len(digits)
		case 'x':
			if !hexadecimal {
				decoded.WriteString(`\x`)
				continue
			}
			digits := leadingDigits(text[i+1:], 2, 16)
			if digits == "" {
				decoded.WriteString(`\x`)
				continue
			}
			number, _ := strconv.ParseUint(digits, 16, 8)
			decoded.WriteByte(byte(number))
			i += len(digits)
		default:
			decoded.WriteByte('\\')
			decoded.WriteByte(text[i])
		}
	}
	return decoded.String(), false
}

func leadingDigits(text string, limit, base int) string {
	end := 0
	for end < len(text) && end < limit {
		if _, err := strconv.ParseUint(text[end:end+1], base, 8); err != nil {
			break
		}
		end++
	}
	return text[:end]
}
