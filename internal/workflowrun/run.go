// Package workflowrun resolves local job steps and delegates Linux processes to a guest.
package workflowrun

import (
	"context"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/evaluate"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/exprvalues"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/model/parsing"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
)

type Request struct {
	Job     string
	Actions map[string]string
}
type Command struct {
	ID, Script, Directory, Shell string
	TimeoutMillis                int64
	Env                          map[string]string
}
type Result struct {
	ID, Status, Stdout, Stderr string
	Code                       int
	Outputs, Environment       map[string]string
}
type Report struct {
	Code  int
	Steps []Result
}
type Executor func(context.Context, Command) (Result, error)

type run struct {
	ctx      context.Context
	defaults definition.DefaultsRun
	deadline time.Time
	active   map[string]bool
	invoke   Executor
	actions  map[string]string
	env      map[string]string
	report   Report
}
type variables map[string]string

func (v variables) evaluate(n syntax.Node) (any, error) {
	if n == nil {
		return nil, fmt.Errorf("unsupported expression")
	}
	return v.value(n, nil)
}

func (v variables) value(n syntax.Node, values map[syntax.Node]any) (any, error) {
	result := evaluate.EvaluateWithNodeValues(n, func(key string) (any, bool) {
		value, found := v[strings.ToLower(key)]
		return value, found
	}, values)
	if result.State != exprvalues.EvaluationKnown {
		return nil, fmt.Errorf("expression could not be resolved")
	}
	return result.Value, nil
}

func (v variables) text(s string) (string, error) {
	var out strings.Builder
	for {
		literal, rest, ok := strings.Cut(s, "${{")
		out.WriteString(literal)
		if !ok {
			return out.String(), nil
		}
		lexer := syntax.NewLexer(rest)
		expr, parseErr := syntax.NewParser().ParseExpression(lexer)
		if parseErr != nil {
			return "", fmt.Errorf("expression syntax: %v", parseErr)
		}
		value, err := v.evaluate(expr)
		if err != nil {
			return "", fmt.Errorf("expression in %q: %w", s, err)
		}
		text, ok := exprvalues.PredicateString(value)
		if !ok {
			return "", fmt.Errorf("cannot use expression as text: %s", s)
		}
		out.WriteString(text)
		s = rest[lexer.Offset():]
	}
}

func condition(check *definition.String, failed bool, vars variables) (bool, error) {
	if check == nil {
		return !failed, nil
	}
	expr, issue, _ := syntax.ParseConditionExpression(check.Value)
	if issue != nil {
		return false, fmt.Errorf("invalid condition: %v", issue)
	}
	values := map[syntax.Node]any{}
	syntax.Visit(expr, func(n, _ syntax.Node, entering bool) {
		call, ok := n.(*syntax.FuncCallNode)
		if !entering || !ok || len(call.Args) != 0 {
			return
		}
		switch strings.ToLower(call.Callee) {
		case "always":
			values[n] = true
		case "success":
			values[n] = !failed
		case "failure":
			values[n] = failed
		case "cancelled":
			values[n] = false
		}
	})
	if failed && len(values) == 0 {
		return false, nil
	}
	value, err := vars.value(expr, values)
	return exprvalues.ExpressionTruthy(value), err
}

func Run(ctx context.Context, source string, req Request, invoke Executor) (Report, error) {
	doc := parsing.Workflow([]byte(source))
	if doc.ParseStatus() != "complete" {
		return Report{}, fmt.Errorf("invalid workflow: %v", doc.SyntaxErrors)
	}
	if req.Job == "" && len(doc.Workflow.Jobs) == 1 {
		for id := range doc.Workflow.Jobs {
			req.Job = id
		}
	}
	if req.Job == "" {
		return Report{}, fmt.Errorf("select a job with --job (%s)", strings.Join(slices.Sorted(maps.Keys(doc.Workflow.Jobs)), ", "))
	}
	job := doc.Workflow.Jobs[strings.ToLower(req.Job)]
	if job == nil {
		return Report{}, fmt.Errorf("unknown job %q", req.Job)
	}
	if job.WorkflowCall != nil || job.Strategy != nil || job.Container != nil || job.Services != nil || len(job.Needs) > 0 || job.Snapshot != nil {
		return Report{}, fmt.Errorf("job %s requires unsupported orchestration (workflow call, matrix, containers, dependencies or snapshot)", req.Job)
	}
	vars := variables{"runner.os": "Linux", "runner.arch": "ARM64", "github.workspace": "/workspace", "github.job": req.Job}
	r := run{ctx: ctx, invoke: invoke, actions: req.Actions, env: map[string]string{}, active: map[string]bool{}}
	for _, defaults := range []*definition.Defaults{doc.Workflow.Defaults, job.Defaults} {
		if defaults == nil || defaults.Run == nil {
			continue
		}
		if defaults.Run.Expression != nil {
			return Report{}, fmt.Errorf("computed run defaults are unsupported")
		}
		if defaults.Run.Shell != nil {
			r.defaults.Shell = defaults.Run.Shell
		}
		if defaults.Run.WorkingDirectory != nil {
			r.defaults.WorkingDirectory = defaults.Run.WorkingDirectory
		}
	}
	for _, env := range []*definition.Env{doc.Workflow.Env, job.Env} {
		if err := applyEnv(r.env, env, vars); err != nil {
			return Report{}, err
		}
		for k, v := range r.env {
			vars["env."+strings.ToLower(k)] = v
		}
	}
	if job.TimeoutMinutes != nil {
		if job.TimeoutMinutes.Expression != nil || job.TimeoutMinutes.Value <= 0 || job.TimeoutMinutes.Value > 35791 {
			return Report{}, fmt.Errorf("invalid or computed job timeout")
		}
		r.deadline = time.Now().Add(time.Duration(job.TimeoutMinutes.Value * float64(time.Minute)))
	}
	runJob, err := condition(job.If, false, vars)
	if err != nil {
		return Report{}, err
	}
	r.report.Steps = []Result{}
	if !runJob {
		return r.report, nil
	}
	err = r.steps(job.Steps, "", vars)
	return r.report, err
}

func (r *run) steps(steps []*definition.Step, prefix string, vars variables) error {
	for i, step := range steps {
		id := fmt.Sprintf("step-%d", i+1)
		if step.ID != nil {
			id = step.ID.Value
		}
		label := prefix + id
		allowed, err := condition(step.If, r.report.Code != 0, vars)
		if err != nil {
			return fmt.Errorf("if in %s: %w", label, err)
		}
		statusKey := "steps." + strings.ToLower(id)
		if !allowed {
			r.report.Steps = append(r.report.Steps, Result{ID: label, Status: "skipped", Outputs: map[string]string{}, Environment: map[string]string{}})
			vars[statusKey+".outcome"], vars[statusKey+".conclusion"] = "skipped", "skipped"
			continue
		}
		if step.ContinueOnError != nil && step.ContinueOnError.Expression != nil {
			return fmt.Errorf("computed continue-on-error on %s is unsupported", label)
		}
		vars[statusKey+".outcome"], vars[statusKey+".conclusion"] = "success", "success"
		outputs := map[string]string{}
		switch e := step.Exec.(type) {
		case *definition.ExecAction:
			if step.ContinueOnError != nil && step.ContinueOnError.Value {
				return fmt.Errorf("continue-on-error on composite %s is unsupported", label)
			}
			if e.Uses == nil {
				return fmt.Errorf("unsupported action at %s", label)
			}
			name := e.Uses.Value
			source, ok := r.actions[name]
			if r.active[name] || len(r.active) >= 10 {
				return fmt.Errorf("recursive or too deeply nested composite %s", name)
			}
			if !ok || !strings.HasPrefix(name, "./") {
				return fmt.Errorf("unknown local action %q", name)
			}
			doc := parsing.Action(name+"/action.yml", []byte(source))
			if doc.ParseStatus() != "complete" || doc.Facts == nil || doc.Metadata.Runs.Using != "composite" {
				return fmt.Errorf("invalid composite %s", name)
			}
			if len(e.InputInsertions) > 0 || e.InputsExpression != nil {
				return fmt.Errorf("computed action inputs are unsupported")
			}
			inner := variables{"github.workspace": "/workspace", "github.action_path": path.Join("/workspace", name), "runner.os": "Linux", "runner.arch": "ARM64"}
			for _, input := range doc.Metadata.InputDefaults {
				v, err := vars.text(input.Value.Value)
				if err != nil {
					return err
				}
				inner["inputs."+strings.ToLower(input.Name)] = v
			}
			for key, input := range e.Inputs {
				v, err := vars.text(input.Value.Value)
				if err != nil {
					return err
				}
				inner["inputs."+strings.ToLower(key)] = v
			}
			for key, input := range doc.Metadata.Inputs {
				if _, ok := inner["inputs."+strings.ToLower(key)]; !ok {
					if input.Required {
						return fmt.Errorf("missing required input %s", key)
					}
					inner["inputs."+strings.ToLower(key)] = ""
				}
			}
			if step.Env != nil {
				return fmt.Errorf("env on composite calls is unsupported")
			}
			for key, val := range r.env {
				inner["env."+strings.ToLower(key)] = val
			}
			r.active[name] = true
			body := doc.Facts.Jobs[""]
			if err = r.steps(body.Steps, label+"/", inner); err != nil {
				return err
			}
			delete(r.active, name)
			for key, val := range r.env {
				vars["env."+strings.ToLower(key)] = val
			}
			if r.report.Code != 0 {
				vars[statusKey+".outcome"], vars[statusKey+".conclusion"] = "failure", "failure"
			}
			if r.report.Code == 0 {
				for name := range doc.Metadata.Outputs {
					decl := body.Outputs["outputs."+name+".value"]
					if decl == nil {
						return fmt.Errorf("missing composite output %s", name)
					}
					value, err := inner.text(decl.Value.Value)
					if err != nil {
						return err
					}
					outputs[name] = value
				}
			}
		case *definition.ExecRun:
			if e.Run == nil {
				return fmt.Errorf("missing script at %s", label)
			}
			script, err := vars.text(e.Run.Value)
			if err != nil {
				return err
			}
			cmd := Command{ID: label, Script: script, Directory: "/workspace", Shell: "sh", Env: maps.Clone(r.env)}
			defaults := r.defaults
			if prefix != "" {
				defaults = definition.DefaultsRun{}
				cmd.Env["GITHUB_ACTION_PATH"] = vars["github.action_path"]
			}
			shell, dir := defaults.Shell, defaults.WorkingDirectory
			if e.Shell != nil {
				shell = e.Shell
			}
			if e.WorkingDirectory != nil {
				dir = e.WorkingDirectory
			}
			if shell != nil {
				cmd.Shell, err = vars.text(shell.Value)
				if err != nil {
					return err
				}
			}
			if cmd.Shell != "sh" && cmd.Shell != "bash" {
				return fmt.Errorf("unsupported Linux shell %q", cmd.Shell)
			}
			if dir != nil {
				value, err := vars.text(dir.Value)
				if err != nil {
					return err
				}
				if path.IsAbs(value) {
					cmd.Directory = value
				} else {
					cmd.Directory = path.Join("/workspace", value)
				}
			}
			if err := applyEnv(cmd.Env, step.Env, vars); err != nil {
				return err
			}
			deadline := r.deadline
			if step.TimeoutMinutes != nil {
				if step.TimeoutMinutes.Expression != nil || step.TimeoutMinutes.Value <= 0 || step.TimeoutMinutes.Value > 35791 {
					return fmt.Errorf("invalid or computed step timeout")
				}
				d := time.Now().Add(time.Duration(step.TimeoutMinutes.Value * float64(time.Minute)))
				if deadline.IsZero() || d.Before(deadline) {
					deadline = d
				}
			}
			if !deadline.IsZero() {
				cmd.TimeoutMillis = time.Until(deadline).Milliseconds()
				if cmd.TimeoutMillis < 1 {
					return fmt.Errorf("job timed out")
				}
			}
			if step.Background != nil {
				return fmt.Errorf("background steps are unsupported")
			}
			res, err := r.execute(cmd)
			if err != nil {
				return err
			}
			res.ID, res.Status = label, "success"
			if res.Code != 0 {
				res.Status = "failure"
				vars[statusKey+".outcome"] = "failure"
				if step.ContinueOnError == nil || !step.ContinueOnError.Value {
					vars[statusKey+".conclusion"] = "failure"
					if r.report.Code == 0 {
						r.report.Code = res.Code
					}
				}
			}
			r.report.Steps = append(r.report.Steps, res)
			for key, val := range res.Environment {
				upper := strings.ToUpper(key)
				if !strings.HasPrefix(upper, "GITHUB_") && !strings.HasPrefix(upper, "RUNNER_") && upper != "NODE_OPTIONS" {
					r.env[key] = val
					vars["env."+strings.ToLower(key)] = val
				}
			}
			outputs = res.Outputs
		default:
			return fmt.Errorf("unsupported step %s", label)
		}
		for key, val := range outputs {
			vars[strings.ToLower("steps."+id+".outputs."+key)] = val
		}
	}
	return nil
}

func applyEnv(target map[string]string, env *definition.Env, vars variables) error {
	if env == nil {
		return nil
	}
	if env.Expression != nil || len(env.Insertions) != 0 {
		return fmt.Errorf("computed environment mappings are unsupported")
	}
	for _, pair := range env.Vars {
		if pair.Name == nil || pair.Value == nil {
			return fmt.Errorf("invalid environment entry")
		}
		v, err := vars.text(pair.Value.Value)
		if err != nil {
			return err
		}
		target[pair.Name.Value] = v
	}
	return nil
}

func (r *run) execute(cmd Command) (Result, error) {
	ctx := r.ctx
	if cmd.TimeoutMillis > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(cmd.TimeoutMillis)*time.Millisecond)
		defer cancel()
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	return r.invoke(ctx, cmd)
}
