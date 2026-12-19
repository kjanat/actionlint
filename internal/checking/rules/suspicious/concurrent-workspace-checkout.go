package suspicious

import (
	"maps"
	"path"
	"slices"
	"strings"
	"unicode"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/checking/rules/reporting"
	"actionlint.kjanat.dev/v2/internal/model/contexts/value"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/model/runners"
	"actionlint.kjanat.dev/v2/internal/model/scripts"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/conditions"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/model/workflows/execution"
	"mvdan.cc/sh/v3/syntax"
)

var ConcurrentWorkspaceCheckoutRule = &define.Rule{
	Name:         "concurrent-workspace-checkout",
	Description:  "Report workspace checkouts that run at the same time as another step writing into the workspace",
	Category:     "suspicious",
	Subcategory:  "steps",
	Maturity:     rule.NurseryMaturity,
	DefaultLevel: "warn",
	Explanation: "Report actions/checkout steps without a path that run at the same time as a step writing into the workspace. " +
		"Such a step is another actions/checkout step, or a Bash or sh run step that redirects output to a file below $GITHUB_WORKSPACE or to a literal relative path in the workspace. " +
		"A checkout without a path writes into $GITHUB_WORKSPACE. " +
		"When that directory holds no clone of the same repository, the checkout deletes everything in it, including the files of the other step. " +
		"The clean input does not prevent the deletion. " +
		"Two steps run at the same time when they share a parallel group, or when the first has background: true and no wait or wait-all step for it comes before the second.",
	Help: "Run the steps one after another, or give each checkout its own path.",
	Examples: []rule.Example{rule.WorkflowExample("",
		"    steps:\n      - parallel:\n          - uses: actions/checkout@v6\n          - uses: actions/checkout@v6\n            with: { repository: octo-org/wiki, path: wiki }\n",
		"    steps:\n      - uses: actions/checkout@v6\n      - uses: actions/checkout@v6\n        with: { repository: octo-org/wiki, path: wiki }\n")},
	Checks: func(c define.RuleInputs) define.Checks {
		return define.Checks{Job: func(job workflows.BoundJob) []reporting.StepFinding {
			return ConcurrentWorkspaceCheckout(job, c.Runners.Job(job))
		}}
	},
}

type workspaceWriter struct {
	step      workflows.BoundStep
	pos       *sourcetext.Position
	checkout  bool
	workspace bool
}

type backgroundWriter struct {
	workspaceWriter
	id string
}

type workspaceWriters struct {
	platform                runners.Platform
	jobDir, workflowDir     execution.Directory
	jobShell, workflowShell value.Value
	runnerShell             value.Value
}

func ConcurrentWorkspaceCheckout(job workflows.BoundJob, knowledge runners.JobKnowledge) []reporting.StepFinding {
	jobDefaults := workflows.DefaultsRun(job.Defaults)
	workflowDefaults := workflows.DefaultsRun(job.Workflow().Defaults)
	writers := workspaceWriters{
		platform: knowledge.Platform,
		jobDir:   execution.DefaultDirectory(jobDefaults), workflowDir: execution.DefaultDirectory(workflowDefaults),
		jobShell: execution.DefaultShell(jobDefaults), workflowShell: execution.DefaultShell(workflowDefaults),
		runnerShell: scripts.DefaultShell(workflows.Container(job.Container), knowledge.Shell),
	}
	var findings []reporting.StepFinding
	reported := map[sourcetext.Reference]struct{}{}
	report := func(owner, other workspaceWriter) {
		if _, done := reported[owner.step.Reference()]; done {
			return
		}
		reported[owner.step.Reference()] = struct{}{}
		noun := "checkout"
		if !other.checkout {
			noun = "run step"
		}
		finding := reporting.Warning("concurrent-workspace-checkout", "", owner.pos,
			"actions/checkout into the workspace root runs at the same time as the %s at line %d. "+
				"It deletes the contents of $GITHUB_WORKSPACE when the workspace holds no clone of the same repository, including that %s's files",
			noun, other.pos.Line, noun)
		finding.Step = owner.step
		findings = append(findings, finding)
	}
	var running []backgroundWriter
	forget := func(name *definition.String) {
		switch {
		case name == nil:
		case name.ContainsExpression():
			running = nil
		default:
			running = slices.DeleteFunc(running, func(b backgroundWriter) bool { return b.id == strings.ToLower(name.Value) })
		}
	}
	for step := range job.Steps() {
		if wait, ok := step.Wait(); ok {
			if wait.All {
				running = nil
			}
			for _, name := range wait.Names {
				forget(name)
			}
			continue
		}
		if cancel, ok := step.Cancel(); ok {
			forget(cancel.Name)
			continue
		}
		var started []workspaceWriter
		single, isWriter := writers.of(step)
		if children, ok := step.ParallelSteps(); ok {
			for child := range children {
				if writer, ok := writers.of(child); ok {
					started = append(started, writer)
				}
			}
		} else if isWriter {
			started = append(started, single)
		}
		for i, writer := range started {
			concurrent := slices.Concat(started[:i], started[i+1:])
			for _, background := range running {
				concurrent = append(concurrent, background.workspaceWriter)
			}
			for _, other := range concurrent {
				if writer.workspace {
					report(writer, other)
				}
				if other.workspace {
					report(other, writer)
				}
			}
		}
		if isWriter && step.Background != nil && step.Background.Expression == nil && step.Background.Value {
			switch {
			case step.ID == nil:
				running = append(running, backgroundWriter{workspaceWriter: single})
			case !step.ID.ContainsExpression():
				running = append(running, backgroundWriter{workspaceWriter: single, id: strings.ToLower(step.ID.Value)})
			}
		}
	}
	return findings
}

func neverRuns(step workflows.BoundStep) bool {
	enabled, known := conditions.Condition(step.Condition())
	return known && !enabled
}

func (w workspaceWriters) of(step workflows.BoundStep) (workspaceWriter, bool) {
	if neverRuns(step) {
		return workspaceWriter{}, false
	}
	if run, ok := step.Run(); ok {
		if w.runWritesWorkspace(run) {
			pos := run.RunPos
			if pos == nil {
				pos = step.Pos
			}
			return workspaceWriter{step: step, pos: pos}, pos != nil
		}
		return workspaceWriter{}, false
	}
	action, ok := step.Action()
	if !ok || action.Uses == nil || action.Uses.Pos == nil || action.Uses.ContainsExpression() {
		return workspaceWriter{}, false
	}
	name, ref, versioned := strings.Cut(action.Uses.Value, "@")
	if !versioned || ref == "" || !strings.EqualFold(name, "actions/checkout") {
		return workspaceWriter{}, false
	}
	checkout := workspaceWriter{step: step, pos: action.Uses.Pos, checkout: true}
	target := workflows.ResolvedInputs(action).Lookup("path")
	if target.State() == value.Missing {
		checkout.workspace = true
		return checkout, true
	}
	directory := execution.Paths{Platform: w.platform}.WorkingDirectory(target)
	if directory.Kind != execution.DirectoryKnown {
		return checkout, true
	}
	if relative, known := runnerRelative(strings.TrimSpace(directory.Path), w.platform); known {
		checkout.workspace = path.Clean(relative) == "."
	}
	return checkout, true
}

func (w workspaceWriters) runWritesWorkspace(run *definition.ExecRun) bool {
	shell := execution.ResolveShell(workflows.Scalar(run.Shell), w.jobShell, w.workflowShell, w.runnerShell)
	var variant syntax.LangVariant
	switch scripts.ShellExecutableName(shell.Name) {
	case "bash":
		variant = syntax.LangBash
	case "sh":
		variant = syntax.LangPOSIX
	default:
		return false
	}
	script := workflows.Scalar(run.Run)
	text, known := script.Text()
	if !known || script.State() == value.Dynamic || script.State() == value.Invalid {
		return false
	}
	file, err := syntax.NewParser(syntax.Variant(variant)).Parse(strings.NewReader(text), "")
	if err != nil {
		return false
	}
	directory := execution.Paths{Platform: w.platform}.WorkingDirectory(workflows.Scalar(run.WorkingDirectory))
	for _, fallback := range []execution.Directory{w.jobDir, w.workflowDir, {Kind: execution.DirectoryKnown}} {
		if directory.Kind == execution.DirectoryUnspecified {
			directory = fallback
		}
	}
	base, inWorkspace := runnerRelative(directory.Path, w.platform)
	inWorkspace = inWorkspace && directory.Kind == execution.DirectoryKnown && !inParent(path.Clean(base))
	scan := scriptScan{platform: w.platform, variant: variant, active: map[string]bool{}}
	scan.statements(file.Stmts, &shellState{
		directory: workingDirectory{path: path.Clean(base), known: inWorkspace},
		functions: map[string]*syntax.FuncDecl{},
	})
	return scan.writes
}

type workingDirectory struct {
	path  string
	known bool
}

type shellStop uint8

const (
	shellRunning shellStop = iota
	shellExited
	shellReturned
)

type shellState struct {
	directory, previous  workingDirectory
	stack                []workingDirectory
	functions            map[string]*syntax.FuncDecl
	reassigned, lastpipe bool
	stopped              shellStop
}

func (state *shellState) copy() *shellState {
	copied := *state
	copied.stack = slices.Clone(state.stack)
	copied.functions = maps.Clone(state.functions)
	return &copied
}

func (state *shellState) join(other *shellState) {
	switch {
	case other.stopped != shellRunning:
		return
	case state.stopped != shellRunning:
		*state = *other.copy()
		return
	}
	if state.directory != other.directory {
		state.directory = workingDirectory{}
	}
	if state.previous != other.previous {
		state.previous = workingDirectory{}
	}
	if !slices.Equal(state.stack, other.stack) {
		state.stack = nil
	}
	maps.DeleteFunc(state.functions, func(name string, function *syntax.FuncDecl) bool {
		return other.functions[name] != function
	})
	state.reassigned = state.reassigned || other.reassigned
	state.lastpipe = state.lastpipe || other.lastpipe
}

func (state *shellState) forget() {
	state.directory, state.previous, state.stack, state.reassigned = workingDirectory{}, workingDirectory{}, nil, true
}

type callFrame struct {
	temporary, local bool
}

type scriptScan struct {
	platform runners.Platform
	variant  syntax.LangVariant
	active   map[string]bool
	frames   []*callFrame
	writes   bool
}

func (s *scriptScan) statements(statements []*syntax.Stmt, state *shellState) {
	for _, statement := range statements {
		s.statement(statement, state)
	}
}

// Bash runs asynchronous commands and pipeline builtins in a subshell: https://www.gnu.org/software/bash/manual/bash.html#Command-Execution-Environment
func (s *scriptScan) statement(statement *syntax.Stmt, state *shellState) {
	if state.stopped != shellRunning {
		return
	}
	if statement.Background || statement.Coprocess {
		state = state.copy()
	}
	for _, redirect := range statement.Redirs {
		s.redirect(redirect, state)
	}
	if statement.Cmd != nil {
		s.command(statement.Cmd, state)
	}
}

func (s *scriptScan) command(command syntax.Command, state *shellState) {
	switch command := command.(type) {
	case *syntax.FuncDecl:
		if command.Name != nil {
			state.functions[command.Name.Value] = command
		}
	case *syntax.Subshell:
		s.statements(command.Stmts, state.copy())
	case *syntax.BinaryCmd:
		s.binary(command, state)
	case *syntax.IfClause:
		s.ifClause(command, state)
	case *syntax.WhileClause:
		s.statements(command.Cond, state)
		if len(command.Cond) == 1 {
			if status, known := exitStatus(command.Cond[0]); known && (status == 0) == command.Until {
				return
			}
		}
		body := state.copy()
		s.statements(command.Do, body)
		state.join(body)
	case *syntax.ForClause:
		s.expansions(command.Loop, state)
		if loop, ok := command.Loop.(*syntax.WordIter); ok && loop.Name != nil && loop.Name.Value == "GITHUB_WORKSPACE" {
			state.reassigned = true
		}
		body := state.copy()
		s.statements(command.Do, body)
		state.join(body)
	case *syntax.CaseClause:
		s.expansions(command.Word, state)
		branches := state.copy()
		for _, item := range command.Items {
			branch := state.copy()
			for _, pattern := range item.Patterns {
				s.expansions(pattern, branch)
			}
			s.statements(item.Stmts, branch)
			branches.join(branch)
		}
		*state = *branches
	case *syntax.DeclClause:
		s.expansions(command, state)
		s.declare(command, state)
	case *syntax.CallExpr:
		s.expansions(command, state)
		s.call(command, state)
	default:
		s.expansions(command, state)
	}
}

// Bash runs every pipeline element in a subshell unless lastpipe is set: https://www.gnu.org/software/bash/manual/bash.html#Pipelines
func (s *scriptScan) binary(command *syntax.BinaryCmd, state *shellState) {
	switch command.Op {
	case syntax.Pipe, syntax.PipeAll:
		s.statement(command.X, state.copy())
		if s.variant == syntax.LangBash && state.lastpipe {
			s.statement(command.Y, state)
		} else {
			s.statement(command.Y, state.copy())
		}
	case syntax.AndStmt, syntax.OrStmt:
		s.statement(command.X, state)
		status, known := exitStatus(command.X)
		runs := command.Op == syntax.AndStmt && status == 0 || command.Op == syntax.OrStmt && status != 0
		switch {
		case known && runs:
			s.statement(command.Y, state)
		case !known:
			branch := state.copy()
			s.statement(command.Y, branch)
			state.join(branch)
		}
	}
}

func (s *scriptScan) ifClause(clause *syntax.IfClause, state *shellState) {
	if len(clause.Cond) == 0 {
		s.statements(clause.Then, state)
		return
	}
	s.statements(clause.Cond, state)
	status, known := 1, false
	if len(clause.Cond) == 1 {
		status, known = exitStatus(clause.Cond[0])
	}
	then, otherwise := state.copy(), state.copy()
	if !known || status == 0 {
		s.statements(clause.Then, then)
	}
	if clause.Else != nil && (!known || status != 0) {
		s.ifClause(clause.Else, otherwise)
	}
	switch {
	case known && status == 0:
		*state = *then
	case known:
		*state = *otherwise
	default:
		then.join(otherwise)
		*state = *then
	}
}

func exitStatus(statement *syntax.Stmt) (int, bool) {
	call, ok := statement.Cmd.(*syntax.CallExpr)
	if !ok || statement.Background || len(statement.Redirs) != 0 || len(call.Assigns) != 0 || len(call.Args) != 1 {
		return 0, false
	}
	name, literal := scripts.LiteralShellWord(call.Args[0].Parts)
	status := 0
	switch {
	case !literal:
		return 0, false
	case name == "false":
		status = 1
	case name != "true" && name != ":":
		return 0, false
	}
	if statement.Negated {
		status = 1 - status
	}
	return status, true
}

// Bash makes local, and declare or typeset without -g, function-scoped: https://www.gnu.org/software/bash/manual/bash.html#index-declare
func (s *scriptScan) declare(clause *syntax.DeclClause, state *shellState) {
	scoped := clause.Variant != nil && (clause.Variant.Value == "local" || clause.Variant.Value == "declare" || clause.Variant.Value == "typeset")
	for _, assign := range clause.Args {
		if assign.Naked && assign.Name == nil && assign.Value != nil {
			if option, literal := scripts.LiteralShellWord(assign.Value.Parts); literal && strings.HasPrefix(option, "-") && strings.Contains(option, "g") {
				scoped = false
			}
		}
	}
	for _, assign := range clause.Args {
		if assign.Name == nil || assign.Name.Value != "GITHUB_WORKSPACE" {
			continue
		}
		state.reassigned = true
		if scoped && len(s.frames) != 0 {
			s.frames[len(s.frames)-1].local = true
		}
	}
}

func (s *scriptScan) call(call *syntax.CallExpr, state *shellState) {
	if len(call.Args) == 0 {
		for _, assign := range call.Assigns {
			state.reassigned = state.reassigned || assign.Name != nil && assign.Name.Value == "GITHUB_WORKSPACE"
		}
		return
	}
	name, literal := scripts.LiteralShellWord(call.Args[0].Parts)
	if function := state.functions[name]; literal && function != nil {
		s.callFunction(name, function, call.Assigns, state)
		return
	}
	s.builtin(call.Args, state)
}

func (s *scriptScan) callFunction(name string, function *syntax.FuncDecl, assigns []*syntax.Assign, state *shellState) {
	if s.active[name] {
		state.forget()
		return
	}
	frame, saved := &callFrame{}, state.reassigned
	for _, assign := range assigns {
		if assign.Name != nil && assign.Name.Value == "GITHUB_WORKSPACE" {
			frame.temporary, state.reassigned = true, true
		}
	}
	s.active[name], s.frames = true, append(s.frames, frame)
	s.statement(function.Body, state)
	s.frames = s.frames[:len(s.frames)-1]
	delete(s.active, name)
	if frame.temporary || frame.local {
		state.reassigned = saved
	}
	if state.stopped == shellReturned {
		state.stopped = shellRunning
	}
}

func commandName(word *syntax.Word) (string, bool) {
	if literal, ok := word.Lit(), len(word.Parts) == 1; ok && literal == "[" {
		return literal, true
	}
	return scripts.LiteralShellWord(word.Parts)
}

func (s *scriptScan) builtin(arguments []*syntax.Word, state *shellState) {
	name, literal := commandName(arguments[0])
	switch {
	case !literal && !namesExecutablePath(arguments[0].Parts):
		state.forget()
	case name == "exit":
		state.stopped = shellExited
	case name == "return":
		state.stopped = shellReturned
		if len(s.frames) == 0 {
			state.stopped = shellExited
		}
	case name == "exec" && len(arguments) > 1:
		state.stopped = shellExited
	case name == "command" || name == "builtin":
		if len(arguments) == 1 {
			return
		}
		if option, literal := scripts.LiteralShellWord(arguments[1].Parts); !literal || strings.HasPrefix(option, "-") {
			state.forget()
			return
		}
		s.builtin(arguments[1:], state)
	case name == "eval" || name == "source" || name == ".":
		state.forget()
	case name == "cd":
		s.changeDirectory(arguments[1:], state)
	case name == "pushd":
		s.pushDirectory(arguments[1:], state)
	case name == "popd":
		popDirectory(arguments[1:], state)
	case name == "shopt":
		s.shopt(arguments[1:], state)
	case name == "read" || name == "unset" || name == "printf" || name == "mapfile" || name == "readarray" || name == "getopts":
		for _, argument := range arguments[1:] {
			variable, literal := scripts.LiteralShellWord(argument.Parts)
			state.reassigned = state.reassigned || literal && variable == "GITHUB_WORKSPACE"
		}
	}
}

func (s *scriptScan) shopt(arguments []*syntax.Word, state *shellState) {
	set := false
	for _, argument := range arguments {
		word, literal := scripts.LiteralShellWord(argument.Parts)
		switch {
		case !literal:
			state.lastpipe = true
		case word == "-s":
			set = true
		case word == "lastpipe":
			state.lastpipe = state.lastpipe || set
		}
	}
}

// POSIX cd skips CDPATH for operands starting with "/", "." or "..": https://pubs.opengroup.org/onlinepubs/9799919799/utilities/cd.html
func destination(arguments []*syntax.Word, state *shellState, platform runners.Platform) workingDirectory {
	if len(arguments) != 1 {
		return workingDirectory{}
	}
	word, literal := shellWordText(arguments[0].Parts)
	if literal {
		relative, representable := runnerRelative(word, platform)
		if !state.directory.known || !representable || relative != "." && relative != ".." && !strings.HasPrefix(relative, "./") && !strings.HasPrefix(relative, "../") {
			return workingDirectory{}
		}
		target := path.Join(state.directory.path, relative)
		return workingDirectory{path: target, known: !inParent(target)}
	}
	if state.reassigned {
		return workingDirectory{}
	}
	target, rooted := workspaceRooted(arguments[0].Parts)
	return workingDirectory{path: target, known: rooted}
}

func (s *scriptScan) changeDirectory(arguments []*syntax.Word, state *shellState) {
	current := state.directory
	if len(arguments) == 1 {
		if word, literal := shellWordText(arguments[0].Parts); literal && word == "-" {
			state.directory, state.previous = state.previous, current
			return
		}
	}
	state.directory, state.previous = destination(arguments, state, s.platform), current
}

func (s *scriptScan) pushDirectory(arguments []*syntax.Word, state *shellState) {
	current := state.directory
	state.previous = current
	word, literal := "", false
	if len(arguments) == 1 {
		word, literal = shellWordText(arguments[0].Parts)
	}
	if len(arguments) != 1 || literal && (strings.HasPrefix(word, "-") || strings.HasPrefix(word, "+")) {
		state.directory, state.stack = workingDirectory{}, nil
		return
	}
	state.stack = append(state.stack, current)
	state.directory = destination(arguments, state, s.platform)
}

func popDirectory(arguments []*syntax.Word, state *shellState) {
	state.previous = state.directory
	if len(arguments) != 0 || len(state.stack) == 0 {
		state.directory, state.stack = workingDirectory{}, nil
		return
	}
	last := len(state.stack) - 1
	state.directory, state.stack = state.stack[last], state.stack[:last]
}

func (s *scriptScan) expansions(node syntax.Node, state *shellState) {
	syntax.Walk(node, func(child syntax.Node) bool {
		switch child := child.(type) {
		case *syntax.CmdSubst:
			s.statements(child.Stmts, state.copy())
			return false
		case *syntax.ProcSubst:
			s.statements(child.Stmts, state.copy())
			return false
		case *syntax.Stmt:
			if child != node {
				s.statement(child, state)
				return false
			}
		case *syntax.FuncDecl:
			return false
		}
		return true
	})
}

func (s *scriptScan) redirect(redirect *syntax.Redirect, state *shellState) {
	if redirect.Word == nil {
		return
	}
	s.expansions(redirect.Word, state)
	if redirect.Hdoc != nil {
		s.expansions(redirect.Hdoc, state)
	}
	if !writesFile(redirect, s.variant) {
		return
	}
	if target, literal := shellWordText(redirect.Word.Parts); literal {
		relative, representable := runnerRelative(target, s.platform)
		s.writes = s.writes || state.directory.known && representable && relative != "" && !inParent(path.Join(state.directory.path, relative))
	} else if target, rooted := workspaceRooted(redirect.Word.Parts); rooted && target != "." {
		s.writes = s.writes || !state.reassigned
	}
}

// Bash reads >&word as &>word unless word is a number or '-': https://www.gnu.org/software/bash/manual/bash.html#Redirecting-Standard-Output-and-Standard-Error
func writesFile(redirect *syntax.Redirect, variant syntax.LangVariant) bool {
	switch redirect.Op {
	case syntax.RdrOut, syntax.AppOut, syntax.RdrAll, syntax.AppAll, syntax.RdrClob, syntax.RdrInOut:
		return true
	case syntax.DplOut:
		if variant != syntax.LangBash || redirect.N != nil {
			return false
		}
		target, literal := shellWordText(redirect.Word.Parts)
		if !literal {
			target, rooted := workspaceRooted(redirect.Word.Parts)
			return rooted && target != "."
		}
		return strings.TrimLeft(strings.TrimSuffix(target, "-"), "0123456789") != ""
	default:
		return false
	}
}

// GitHub ignores workflow env values for GITHUB_* variables: https://docs.github.com/en/actions/reference/workflows-and-actions/variables#default-environment-variables
func workspaceRooted(word []syntax.WordPart) (string, bool) {
	if len(word) == 0 {
		return "", false
	}
	first, rest := word[0], word[1:]
	if quoted, ok := first.(*syntax.DblQuoted); ok && !quoted.Dollar && len(quoted.Parts) != 0 {
		first = quoted.Parts[0]
		rest = append([]syntax.WordPart{&syntax.DblQuoted{Parts: quoted.Parts[1:]}}, rest...)
	}
	param, ok := first.(*syntax.ParamExp)
	if !ok || param.Param == nil || param.Param.Value != "GITHUB_WORKSPACE" || param.Flags != nil || param.Excl || param.Length || param.Width ||
		param.NestedParam != nil || param.Index != nil || len(param.Modifiers) != 0 || param.Slice != nil || param.Repl != nil || param.Names != 0 || param.Exp != nil {
		return "", false
	}
	suffix, literal := shellWordText(rest)
	target := path.Clean("." + suffix)
	return target, literal && (suffix == "" || strings.HasPrefix(suffix, "/")) && !inParent(target)
}

// Bash quote removal: https://www.gnu.org/software/bash/manual/bash.html#Quoting
func shellWordText(parts []syntax.WordPart) (string, bool) {
	var text strings.Builder
	for _, part := range parts {
		switch part := part.(type) {
		case *syntax.Lit:
			escaped := false
			for _, character := range part.Value {
				switch {
				case escaped:
					escaped = false
					if character != '\n' {
						text.WriteRune(character)
					}
				case character == '\\':
					escaped = true
				case strings.ContainsRune("*?[{}~", character):
					return "", false
				default:
					text.WriteRune(character)
				}
			}
			if escaped {
				return "", false
			}
		case *syntax.SglQuoted:
			value := part.Value
			if part.Dollar {
				decoded, ok := ansiCQuoted(value)
				if !ok {
					return "", false
				}
				value = decoded
			}
			text.WriteString(value)
		case *syntax.DblQuoted:
			if part.Dollar {
				return "", false
			}
			for _, inner := range part.Parts {
				literal, ok := inner.(*syntax.Lit)
				if !ok {
					return "", false
				}
				escaped := false
				for _, character := range literal.Value {
					switch {
					case escaped:
						escaped = false
						if !strings.ContainsRune("\\\"$`\n", character) {
							text.WriteRune('\\')
						}
						if character != '\n' {
							text.WriteRune(character)
						}
					case character == '\\':
						escaped = true
					default:
						text.WriteRune(character)
					}
				}
				if escaped {
					text.WriteRune('\\')
				}
			}
		default:
			return "", false
		}
	}
	return text.String(), true
}

// Bash runs a command name with a slash as a file and skips function and builtin lookup: https://www.gnu.org/software/bash/manual/bash.html#Command-Search-and-Execution
func namesExecutablePath(parts []syntax.WordPart) bool {
	for _, part := range parts {
		switch part := part.(type) {
		case *syntax.Lit:
			if strings.Contains(part.Value, "/") {
				return true
			}
		case *syntax.SglQuoted:
			if strings.Contains(part.Value, "/") {
				return true
			}
		case *syntax.DblQuoted:
			if namesExecutablePath(part.Parts) {
				return true
			}
		}
	}
	return false
}

// Bash ANSI-C quoting: https://www.gnu.org/software/bash/manual/bash.html#ANSI_002dC-Quoting
func ansiCQuoted(raw string) (string, bool) {
	simple := map[byte]rune{
		'a': '\a', 'b': '\b', 'e': '\x1b', 'E': '\x1b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t', 'v': '\v',
		'\\': '\\', '\'': '\'', '"': '"', '?': '?',
	}
	var text strings.Builder
	for index := 0; index < len(raw); index++ {
		if raw[index] != '\\' || index+1 == len(raw) {
			text.WriteByte(raw[index])
			continue
		}
		index++
		escape := raw[index]
		if character, ok := simple[escape]; ok {
			text.WriteRune(character)
			continue
		}
		var digits string
		var base uint32
		var width int
		switch escape {
		case '0', '1', '2', '3', '4', '5', '6', '7':
			digits, base, width = "01234567", 8, 3
			index--
		case 'x':
			digits, base, width = "0123456789abcdefABCDEF", 16, 2
		case 'u':
			digits, base, width = "0123456789abcdefABCDEF", 16, 4
		case 'U':
			digits, base, width = "0123456789abcdefABCDEF", 16, 8
		case 'c':
			if index+1 == len(raw) {
				return "", false
			}
			index++
			text.WriteRune(rune(raw[index] & 0x1f))
			continue
		default:
			text.WriteByte('\\')
			text.WriteByte(escape)
			continue
		}
		end := index + 1
		for end < len(raw) && end-index-1 < width && strings.IndexByte(digits, raw[end]) >= 0 {
			end++
		}
		if end == index+1 {
			text.WriteByte('\\')
			text.WriteByte(escape)
			continue
		}
		var code uint32
		for _, digit := range []byte(strings.ToLower(raw[index+1 : end])) {
			if digit >= 'a' {
				digit -= 'a' - '9' - 1
			}
			code = code*base + uint32(digit-'0')
		}
		if escape == 'u' || escape == 'U' {
			if code > unicode.MaxRune {
				return "", false
			}
			text.WriteRune(rune(code))
		} else {
			text.WriteByte(byte(code & 0xff))
		}
		index = end - 1
	}
	decoded, _, _ := strings.Cut(text.String(), "\x00")
	return decoded, true
}

func runnerRelative(value string, platform runners.Platform) (string, bool) {
	switch platform {
	case runners.MacOrLinux:
	case runners.Windows:
		value = strings.ReplaceAll(value, `\`, "/")
		if strings.ContainsRune(value, ':') {
			return "", false
		}
	case runners.Any:
		if strings.ContainsAny(value, `:\`) {
			return "", false
		}
	}
	return value, !strings.HasPrefix(value, "/")
}

func inParent(relative string) bool {
	return relative == ".." || strings.HasPrefix(relative, "../")
}
