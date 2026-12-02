// Package workflowrun resolves local job steps and delegates Linux processes to a guest.
package workflowrun

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/evaluate"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/exprvalues"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/parsing"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/workflowrun/assets"
	"actionlint.kjanat.dev/v2/internal/workflowrun/results"
)

type Request struct {
	Get          func(context.Context, string, string, int) ([]byte, error)       `json:"-"`
	Results      *results.Service                                                 `json:"-"`
	Ref          string                                                           `json:"-"`
	ExtractLayer func(context.Context, string, string, assets.LayerArchive) error `json:"-"`
	PutRuntime   func(context.Context, string, string, string) error              `json:"-"`
	Assets       *assets.Store                                                    `json:"-"`
	Put          func(context.Context, string, string, []byte) error              `json:"-"`

	Job     string
	Actions map[string]string
	End     func(string) `json:"-"`
}
type Command struct {
	Argv []string `json:"-"`
	Rich bool

	Session                      string
	ID, Script, Directory, Shell string
	TimeoutMillis                int64
	Env                          map[string]string
}
type Result struct {
	State map[string]string `json:"-"`
	Path  string            `json:"-"`

	ID, Status, Stdout, Stderr string
	Code                       int
	Outputs, Environment       map[string]string
}
type Report struct {
	Artifacts []results.Artifact `json:",omitempty"`
	Code      int
	Steps     []Result
	Jobs      []JobResult
}
type Executor func(context.Context, Command) (Result, error)

type run struct {
	actionRoots    map[string]string
	results        *results.Job
	contexts       map[string]string
	network        map[string]networkEndpoint
	jobContainer   string
	containerCount int
	req            Request
	rich           bool
	installed      map[string]bool
	pulled         map[string]rootImage
	posts          []func() error
	searchPath     []string

	session  string
	ctx      context.Context
	defaults definition.DefaultsRun
	deadline time.Time
	active   map[string]bool
	invoke   Executor
	actions  map[string]string
	env      map[string]string
	report   Report
}
type variables map[string]any

func (v variables) evaluate(n syntax.Node) (any, error) {
	if n == nil {
		return nil, errors.New("unsupported expression")
	}
	return v.value(n, nil)
}

func (v variables) value(n syntax.Node, values map[syntax.Node]any) (any, error) {
	result := evaluate.EvaluateWithNodeValues(n, func(key string) (any, bool) {
		value, found := v[strings.ToLower(key)]
		return value, found
	}, values)
	if result.State != exprvalues.EvaluationKnown {
		return nil, errors.New("expression could not be resolved")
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
			return "", fmt.Errorf("expression syntax: %w", parseErr)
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
		return false, fmt.Errorf("invalid condition: %w", issue)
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
	return schedule(ctx, doc.Workflow, strings.ToLower(req.Job), req, invoke)
}

func runRow(ctx context.Context, wf *definition.Workflow, job *definition.Job, session string, vars variables, req Request, invoke Executor) (Report, map[string]string, error) {
	r := run{req: req, installed: map[string]bool{}, pulled: map[string]rootImage{}, rich: jobNeedsTools(job), session: session, ctx: ctx, invoke: invoke, actions: req.Actions, env: map[string]string{}, active: map[string]bool{}}
	if job.WorkflowCall != nil || job.Snapshot != nil {
		return Report{}, nil, fmt.Errorf("job %s requires reusable workflows or snapshots", job.ID.Value)
	}
	for _, defaults := range []*definition.Defaults{wf.Defaults, job.Defaults} {
		if defaults == nil || defaults.Run == nil {
			continue
		}
		if defaults.Run.Expression != nil {
			return Report{}, nil, errors.New("computed run defaults are unsupported")
		}
		if defaults.Run.Shell != nil {
			r.defaults.Shell = defaults.Run.Shell
		}
		if defaults.Run.WorkingDirectory != nil {
			r.defaults.WorkingDirectory = defaults.Run.WorkingDirectory
		}
	}
	for _, env := range []*definition.Env{wf.Env, job.Env} {
		if err := applyEnv(r.env, env, vars); err != nil {
			return Report{}, nil, err
		}
		for k, v := range r.env {
			vars["env."+strings.ToLower(k)] = v
		}
	}
	if job.TimeoutMinutes != nil {
		if job.TimeoutMinutes.Expression != nil || job.TimeoutMinutes.Value <= 0 || job.TimeoutMinutes.Value > 35791 {
			return Report{}, nil, errors.New("invalid or computed job timeout")
		}
		r.deadline = time.Now().Add(time.Duration(job.TimeoutMinutes.Value * float64(time.Minute)))
	}
	r.report.Steps = []Result{}
	if err := r.containers(job, vars); err != nil {
		return r.report, nil, err
	}
	if err := r.openResults(); err != nil {
		return r.report, nil, err
	}
	if r.results != nil {
		defer r.results.Close()
	}
	err := r.steps(ctx, job.Steps, "", vars)
	for _, post := range slices.Backward(r.posts) {
		if hookErr := post(); hookErr != nil && err == nil {
			err = hookErr
		}
	}
	outputs := map[string]string{}
	if err == nil {
		for name, decl := range job.Outputs {
			if decl.Value == nil {
				continue
			}
			outputs[name], err = vars.text(decl.Value.Value)
			if err != nil {
				break
			}
		}
	}
	return r.report, outputs, err
}

func (r *run) steps(ctx context.Context, steps []*definition.Step, prefix string, vars variables) error {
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
			enabled, e := vars.flag(step.ContinueOnError, false)
			if e != nil {
				return e
			}
			local := *step
			local.ContinueOnError = &definition.Bool{Value: enabled}
			step = &local
		}
		vars[statusKey+".outcome"], vars[statusKey+".conclusion"] = "success", "success"
		outputs := map[string]string{}
		switch e := step.Exec.(type) {
		case *definition.ExecAction:

			if e.Uses == nil {
				return fmt.Errorf("unsupported action at %s", label)
			}
			name := e.Uses.Value
			if r.active[name] || len(r.active) >= 10 {
				return fmt.Errorf("recursive action %s", name)
			}
			if strings.HasPrefix(name, "docker://") {
				res, err := r.dockerAction(ctx, actionmeta.Runs{Image: name}, step, label, "/workspace", variables{}, vars, e)
				if err != nil {
					return err
				}
				r.record(step, label, statusKey, res, vars)
				outputs = res.Outputs
				break
			}
			source, dir, err := r.action(name)
			if err != nil {
				return err
			}
			doc := parsing.Action(name+"/action.yml", []byte(source))
			if doc.ParseStatus() != "complete" || doc.Metadata == nil {
				return fmt.Errorf("invalid action %s", name)
			}
			if len(e.InputInsertions) > 0 || e.InputsExpression != nil {
				return errors.New("computed action inputs are unsupported")
			}
			inner := variables{"github.workspace": "/workspace", "github.action_path": dir, "runner.os": "Linux", "runner.arch": "ARM64"}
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
			if doc.Metadata.Runs.Using == "docker" {
				res, err := r.dockerAction(ctx, doc.Metadata.Runs, step, label, dir, inner, vars, e)
				if err != nil {
					return err
				}
				r.record(step, label, statusKey, res, vars)
				outputs = res.Outputs
				break
			}
			if strings.HasPrefix(doc.Metadata.Runs.Using, "node") {
				res, err := r.javascript(ctx, doc.Metadata.Runs, step, label, dir, inner, vars)
				if err != nil {
					return err
				}
				r.record(step, label, statusKey, res, vars)
				outputs = res.Outputs
				break
			}
			if doc.Metadata.Runs.Using != "composite" || doc.Facts == nil {
				return fmt.Errorf("unsupported action runtime %q", doc.Metadata.Runs.Using)
			}

			outerEnv := r.env
			r.env = maps.Clone(outerEnv)
			if err = applyEnv(r.env, step.Env, vars); err != nil {
				return err
			}
			before := len(r.report.Steps)
			priorCode := r.report.Code
			for key, val := range r.env {
				inner["env."+strings.ToLower(key)] = val
			}
			r.active[name] = true
			body := doc.Facts.Jobs[""]
			if err = r.steps(ctx, body.Steps, label+"/", inner); err != nil {
				return err
			}
			delete(r.active, name)
			r.env = outerEnv
			for _, child := range r.report.Steps[before:] {
				for k, x := range child.Environment {
					if writableEnv(k) {
						r.env[k] = x
					}
				}
			}
			for key, val := range r.env {
				vars["env."+strings.ToLower(key)] = val
			}
			if r.report.Code != 0 {
				vars[statusKey+".outcome"] = "failure"
				if step.ContinueOnError != nil && step.ContinueOnError.Value {
					r.report.Code = priorCode
				} else {
					vars[statusKey+".conclusion"] = "failure"
				}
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
				cmd.Env["GITHUB_ACTION_PATH"], _ = vars["github.action_path"].(string)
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
					return errors.New("invalid or computed step timeout")
				}
				d := time.Now().Add(time.Duration(step.TimeoutMinutes.Value * float64(time.Minute)))
				if deadline.IsZero() || d.Before(deadline) {
					deadline = d
				}
			}
			if !deadline.IsZero() {
				cmd.TimeoutMillis = time.Until(deadline).Milliseconds()
				if cmd.TimeoutMillis < 1 {
					return errors.New("job timed out")
				}
			}
			if step.Background != nil {
				return errors.New("background steps are unsupported")
			}
			res, err := r.execute(ctx, cmd)
			if err != nil {
				return err
			}
			r.record(step, label, statusKey, res, vars)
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
		return errors.New("computed environment mappings are unsupported")
	}
	for _, pair := range env.Vars {
		if pair.Name == nil || pair.Value == nil {
			return errors.New("invalid environment entry")
		}
		v, err := vars.text(pair.Value.Value)
		if err != nil {
			return err
		}
		target[pair.Name.Value] = v
	}
	return nil
}

func (r *run) execute(ctx context.Context, cmd Command) (Result, error) {
	cmd.Session = r.session
	cmd.Rich = r.rich
	if r.results != nil {
		if cmd.Env == nil {
			cmd.Env = map[string]string{}
		}
		maps.Copy(cmd.Env, r.results.Environment(r.resultsOrigin()))
	}
	if len(r.searchPath) > 0 {
		if cmd.Env == nil {
			cmd.Env = map[string]string{}
		}
		base := cmd.Env["PATH"]
		if base == "" {
			base = "/usr/local/bin:/usr/bin:/bin:/sbin:/usr/sbin"
		}
		cmd.Env["PATH"] = strings.Join(r.searchPath, ":") + ":" + base
	}
	if r.jobContainer != "" {
		cmd = r.inContainer(cmd)
	}
	if cmd.TimeoutMillis > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(cmd.TimeoutMillis)*time.Millisecond)
		defer cancel()
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if r.results != nil {
		return r.resultsCommand(ctx, cmd)
	}
	return r.invoke(ctx, cmd)
}

func (r *run) record(step *definition.Step, label, statusKey string, res Result, vars variables) {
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
		if writableEnv(key) {
			r.env[key] = val
			vars["env."+strings.ToLower(key)] = val
		}
	}
	for line := range strings.SplitSeq(res.Path, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line != "" {
			r.searchPath = append([]string{line}, r.searchPath...)
		}
	}
}

func writableEnv(name string) bool {
	upper := strings.ToUpper(name)
	return !strings.HasPrefix(upper, "GITHUB_") && !strings.HasPrefix(upper, "RUNNER_") && upper != "NODE_OPTIONS"
}
