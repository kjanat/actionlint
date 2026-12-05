package suspicious

import (
	"path"
	"slices"
	"strings"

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
	if relative, known := execution.RunnerRelativePath(strings.TrimSpace(directory.Path), w.platform); known {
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
	directory := execution.Paths{Platform: w.platform}.EffectiveDirectory(workflows.Scalar(run.WorkingDirectory), w.jobDir, w.workflowDir)
	base, inWorkspace := execution.RunnerRelativePath(directory.Path, w.platform)
	inWorkspace = inWorkspace && directory.Kind == execution.DirectoryKnown && !inParent(path.Clean(base))
	functions := map[string]*syntax.FuncDecl{}
	syntax.Walk(file, func(node syntax.Node) bool {
		if function, ok := node.(*syntax.FuncDecl); ok && function.Name != nil {
			functions[function.Name.Value] = function
		}
		return true
	})
	called := map[string]bool{}
	writesRelative, writesWorkspace, moves, reassigns := false, false, false, false
	var inspect func(syntax.Node) bool
	inspect = func(node syntax.Node) bool {
		switch node := node.(type) {
		case *syntax.FuncDecl:
			return false
		case *syntax.DeclClause:
			for _, assign := range node.Args {
				reassigns = reassigns || assign.Name != nil && assign.Name.Value == "GITHUB_WORKSPACE"
			}
		case *syntax.WordIter:
			reassigns = reassigns || node.Name != nil && node.Name.Value == "GITHUB_WORKSPACE"
		case *syntax.CallExpr:
			if len(node.Args) == 0 {
				for _, assign := range node.Assigns {
					reassigns = reassigns || assign.Name != nil && assign.Name.Value == "GITHUB_WORKSPACE"
				}
				break
			}
			command, literal := scripts.LiteralShellWord(node.Args[0].Parts)
			switch command {
			case "read", "unset", "printf", "mapfile", "readarray", "getopts":
				for _, argument := range node.Args[1:] {
					name, literal := scripts.LiteralShellWord(argument.Parts)
					reassigns = reassigns || literal && name == "GITHUB_WORKSPACE"
				}
			}
			switch function := functions[command]; {
			case !literal && !namesExecutablePath(node.Args[0].Parts), command == "cd", command == "pushd", command == "popd":
				moves = true
			case function != nil && !called[command]:
				called[command] = true
				syntax.Walk(function.Body, inspect)
			}
		case *syntax.Redirect:
			if node.Word == nil || !writesFile(node, variant) {
				return true
			}
			if target, literal := scripts.LiteralShellWord(node.Word.Parts); literal {
				relative, representable := execution.RunnerRelativePath(target, w.platform)
				writesRelative = writesRelative || inWorkspace && representable && relative != "" && !inParent(path.Join(base, relative))
			} else if workspaceRootedWord(node.Word.Parts) {
				writesWorkspace = true
			}
		}
		return true
	}
	syntax.Walk(file, inspect)
	return writesWorkspace && !reassigns || writesRelative && !moves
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
		target, literal := scripts.LiteralShellWord(redirect.Word.Parts)
		if !literal {
			return workspaceRootedWord(redirect.Word.Parts)
		}
		return strings.TrimLeft(strings.TrimSuffix(target, "-"), "0123456789") != ""
	default:
		return false
	}
}

// GitHub ignores workflow env values for GITHUB_* variables: https://docs.github.com/en/actions/reference/workflows-and-actions/variables#default-environment-variables
func workspaceRootedWord(word []syntax.WordPart) bool {
	var parts []syntax.WordPart
	for _, part := range word {
		if quoted, ok := part.(*syntax.DblQuoted); ok && !quoted.Dollar {
			parts = append(parts, quoted.Parts...)
		} else {
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return false
	}
	param, ok := parts[0].(*syntax.ParamExp)
	if !ok || param.Param == nil || param.Param.Value != "GITHUB_WORKSPACE" || param.Flags != nil || param.Excl || param.Length || param.Width ||
		param.NestedParam != nil || param.Index != nil || len(param.Modifiers) != 0 || param.Slice != nil || param.Repl != nil || param.Names != 0 || param.Exp != nil {
		return false
	}
	rest, literal := scripts.LiteralShellWord(parts[1:])
	target := path.Clean("." + rest)
	return literal && strings.HasPrefix(rest, "/") && target != "." && !inParent(target)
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

func inParent(relative string) bool {
	return relative == ".." || strings.HasPrefix(relative, "../")
}
