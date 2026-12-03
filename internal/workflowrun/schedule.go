package workflowrun

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/evaluate"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/exprvalues"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/languages/runnerjson"
	"actionlint.kjanat.dev/v2/internal/model/contexts/value"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/model/workflows/matrix"
)

type JobResult struct {
	ID      string
	Index   int
	Matrix  map[string]any
	Status  string
	Code    int
	Outputs map[string]string
	Steps   []Result
}

func (v variables) expression(s string) (any, error) {
	n, issue, _ := syntax.ParseConditionExpression(s)
	if issue != nil {
		return nil, fmt.Errorf("expression %q: %w", s, issue)
	}
	return v.evaluate(n)
}

func plain(v value.Value) any {
	switch v.Kind() {
	case value.String:
		x, _ := v.Text()
		return x
	case value.Number:
		x, _ := v.Number()
		return x
	case value.Bool:
		x, _ := v.Bool()
		return x
	case value.Array:
		a := []any{}
		for item := range v.Items() {
			a = append(a, plain(item))
		}
		return a
	case value.Object:
		m := map[string]any{}
		for k, x := range v.Props() {
			m[k] = plain(x)
		}
		return m
	default:
		return nil
	}
}

func (v variables) flag(flag *definition.Bool, fallback bool) (bool, error) {
	if flag == nil {
		return fallback, nil
	}
	if flag.Expression == nil {
		return flag.Value, nil
	}
	x, err := v.expression(flag.Expression.Value)
	if err != nil {
		return false, err
	}
	b, ok := x.(bool)
	if !ok {
		return false, fmt.Errorf("expected a boolean, got %v", x)
	}
	return b, nil
}

func schedule(ctx context.Context, wf *definition.Workflow, target string, req Request, invoke Executor) (Report, error) {
	report := Report{Steps: []Result{}, Jobs: []JobResult{}}
	done := map[string]map[string]any{}
	visiting := map[string]bool{}
	ancestorFailure := map[string]bool{}
	var visit func(string) error
	visit = func(id string) error {
		if _, ok := done[id]; ok {
			return nil
		}
		if visiting[id] {
			return fmt.Errorf("cyclic job dependency at %s", id)
		}
		job := wf.Jobs[id]
		if job == nil {
			return fmt.Errorf("unknown job %q", id)
		}
		visiting[id] = true
		needs := map[string]any{}
		success := true
		failed := false
		for _, dep := range job.Needs {
			key := strings.ToLower(dep.Value)
			if err := visit(key); err != nil {
				return err
			}
			needs[key] = done[key]
			success = success && done[key]["result"] == "success"
			failed = failed || ancestorFailure[key]
		}
		delete(visiting, id)
		vars := variables{"needs": needs, "github.workspace": "/workspace", "github.job": id, "github.repository": "local/workspace", "github.run_id": "1", "github.ref": req.Ref, "runner.os": "Linux", "runner.arch": "ARM64"}
		allowed, err := statusCondition(job.If, success, failed, vars)
		if err != nil {
			return err
		}
		outputs := map[string]any{}
		status := "success"
		if !allowed {
			status = "skipped"
			report.Jobs = append(report.Jobs, JobResult{ID: id, Status: status})
		} else {
			rows, err := matrixJobs(ctx, wf, job, vars, req, invoke, outputs)
			if err != nil {
				return err
			}
			for _, row := range rows {
				report.Jobs = append(report.Jobs, row)
				report.Steps = append(report.Steps, row.Steps...)
				if row.Status == "failure" {
					status = "failure"
					if report.Code == 0 {
						report.Code = row.Code
					}
				}
			}
		}
		ancestorFailure[id] = failed || status == "failure"
		done[id] = map[string]any{"result": status, "outputs": outputs}
		return nil
	}
	err := visit(target)
	return report, err
}

func matrixJobs(ctx context.Context, wf *definition.Workflow, job *definition.Job, vars variables, req Request, invoke Executor, jobOutputs map[string]any) ([]JobResult, error) {
	resolution := workflows.MatrixResolution(job.Strategy)
	parallel, failFast := 2, true
	if st := job.Strategy; st != nil {
		if st.Expression != nil {
			return nil, fmt.Errorf("computed strategy mapping on %s", job.ID.Value)
		}
		if st.Matrix != nil && st.Matrix.Expression != nil {
			expr, issue, _ := syntax.ParseConditionExpression(strings.TrimSpace(st.Matrix.Expression.Value))
			if issue != nil {
				return nil, issue
			}
			order := make(runnerjson.ObjectOrder)
			x := evaluate.EvaluateWithObjectOrder(expr, vars.lookup, order)
			if x.State != exprvalues.EvaluationKnown {
				return nil, errors.New("matrix expression could not be resolved")
			}
			resolution = matrix.ResolveRuntime(value.FromOrderedJSON(x.Value, value.Origin{}, order))
		}
		var err error
		failFast, err = vars.flag(st.FailFast, true)
		if err != nil {
			return nil, err
		}
		if st.MaxParallel != nil {
			n := st.MaxParallel.Value
			if st.MaxParallel.Expression != nil {
				x, err := vars.expression(st.MaxParallel.Expression.Value)
				if err != nil {
					return nil, err
				}
				f, ok := x.(float64)
				if !ok || f != float64(int(f)) {
					return nil, errors.New("invalid max-parallel")
				}
				n = int(f)
			}
			if n < 1 {
				return nil, errors.New("max-parallel must be positive")
			}
			parallel = min(parallel, n)
		}
	}
	rows, ok := resolution.RuntimeCombinations(256)
	if !ok && job.Strategy != nil && job.Strategy.Matrix != nil && job.Strategy.Matrix.Expression == nil {
		computed, err := vars.computedMatrix(job.Strategy.Matrix)
		if err != nil {
			return nil, err
		}
		rows, ok = computed.RuntimeCombinations(256)
	}
	if !ok {
		return nil, fmt.Errorf("cannot expand matrix for %s within 256 jobs", job.ID.Value)
	}
	results := make([]JobResult, len(rows))
	errs := make([]error, len(rows))
	parent := ctx
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	queue := make(chan int, len(rows))
	for i := range rows {
		queue <- i
	}
	close(queue)
	var outputMu sync.Mutex
	var workers sync.WaitGroup
	for range min(parallel, len(rows)) {
		workers.Go(func() {
			for i := range queue {
				m := map[string]any{}
				for name, v := range rows[i].Values() {
					m[name] = plain(v)
				}
				base := JobResult{ID: job.ID.Value, Index: i, Matrix: m, Status: "cancelled"}
				results[i] = base
				if ctx.Err() != nil {
					continue
				}
				v := maps.Clone(vars)
				v["matrix"] = m
				v["strategy"] = map[string]any{"job-index": float64(i), "job-total": float64(len(rows)), "fail-fast": failFast, "max-parallel": float64(parallel)}
				tolerated, err := v.flag(job.ContinueOnError, false)
				if err != nil {
					errs[i] = err
					cancel()
					continue
				}
				key := fmt.Sprintf("%s/%d", job.ID.Value, i)
				got, outputs, err := runRow(ctx, wf, job, key, v, req, invoke)
				if err == nil {
					outputMu.Lock()
					for k, val := range outputs {
						if val != "" {
							jobOutputs[k] = val
						}
					}
					outputMu.Unlock()
				}
				if req.End != nil {
					req.End(key)
				}
				if err != nil {
					if ctx.Err() == nil || !errors.Is(err, ctx.Err()) {
						errs[i] = err
						cancel()
					}
					continue
				}
				base.Code, base.Steps, base.Outputs, base.Status = got.Code, got.Steps, outputs, "success"
				if got.Code != 0 && !tolerated {
					base.Status = "failure"
					if failFast {
						cancel()
					}
				}
				results[i] = base
			}
		})
	}
	workers.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return results, parent.Err()
}
