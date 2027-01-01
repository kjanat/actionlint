package workflows

import (
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/evaluate"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/exprvalues"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/model/contexts/value"
	"actionlint.kjanat.dev/v2/internal/model/workflows/conditions"
	"actionlint.kjanat.dev/v2/internal/model/workflows/matrix"
)

// MatrixConcurrencyCollision proves that two known legs can share a job-level
// cancellation group. Unknown values and explicit queue policies are left alone.
func MatrixConcurrencyCollision(job BoundJob) bool {
	return matrixConcurrencyCollision(job, nil)
}

// MatrixConcurrencyCollisionAmong checks only the designated legs after the
// full matrix and all keys are proved known. The supplied rows must come from
// the same job's resolved matrix (for example its hosted macOS runners).
func MatrixConcurrencyCollisionAmong(job BoundJob, rows []matrix.Combination) bool {
	if len(rows) < 2 {
		return false
	}
	return matrixConcurrencyCollision(job, rows)
}

func matrixConcurrencyCollision(job BoundJob, selectedRows []matrix.Combination) bool {
	if !job.Present() || job.Strategy == nil || job.Concurrency == nil {
		return false
	}
	// Whole-strategy expressions and insertions can set max-parallel without
	// the direct declaration used by this check. Do not infer it from nil.
	if job.Strategy.Expression != nil || len(job.Strategy.InsertedExpressions) != 0 {
		return false
	}
	concurrency := job.Concurrency
	if concurrency.Expression != nil || concurrency.Group == nil || concurrency.Group.Value == "" ||
		concurrency.Queue != nil || concurrency.CancelInProgress == nil {
		return false
	}
	cancel := concurrency.CancelInProgress
	if cancel.Expression != nil {
		if result, known := cancel.Expression.ConstantValue(); !known || result != true {
			return false
		}
	} else if !cancel.Value {
		return false
	}
	if maxParallel := job.Strategy.MaxParallel; maxParallel != nil &&
		(maxParallel.Expression != nil || maxParallel.Value <= 1) {
		return false
	}
	if job.If != nil {
		if enabled, known := conditions.JobCondition(Condition(job.If), len(job.Needs) != 0); known && !enabled {
			return false
		}
	}
	workflow := job.Workflow()
	if !workflow.Present() {
		return false
	}
	var events []string
	for _, event := range workflow.On {
		name := event.EventName()
		// Reusable workflows inherit the caller's github context and may have unknown conditions.
		// https://docs.github.com/en/actions/reference/workflows-and-actions/reusing-workflow-configurations#github-context
		if name == "workflow_call" && job.If.Text() != "" {
			return false
		}
		events = append(events, name)
	}
	events = conditions.ReachableEvents(events, job.If.Text())
	if len(events) == 0 {
		return false
	}
	rows, complete := MatrixResolution(job.Strategy).Combinations(256)
	if !complete || len(rows) < 2 {
		return false
	}
	expressions, hasLiteral, parsed := evaluate.TemplateExpressionsWithLiteral(concurrency.Group.Value)
	if !parsed {
		return false
	}
	// Run-invariant fragments match across legs. Compare each matrix substitution case-insensitively;
	// collisions from different substitutions joining to equal strings are left undiagnosed.
	nonemptyByEvent := make([]bool, len(events))
	for i := range nonemptyByEvent {
		nonemptyByEvent[i] = hasLiteral
	}
	var axes []string
	for _, expression := range expressions {
		if path, known := syntax.ReferencePath(expression); known && len(path) == 2 && path[0] == "matrix" {
			axes = append(axes, path[1])
			continue
		}
		for i, event := range events {
			proof := concurrencyRunInvariant(expression, event)
			if !proof.known {
				return false
			}
			nonemptyByEvent[i] = nonemptyByEvent[i] || proof.nonempty
		}
	}
	nonemptyInvariant := !slices.Contains(nonemptyByEvent, false)
	keys, known := matrixConcurrencyKeys(rows, axes, nonemptyInvariant)
	if !known {
		return false
	}
	if selectedRows != nil {
		keys, known = matrixConcurrencyKeys(selectedRows, axes, nonemptyInvariant)
		if !known {
			return false
		}
	}
	for index, key := range keys {
		if slices.ContainsFunc(keys[:index], func(previous []string) bool {
			return slices.EqualFunc(previous, key, equalConcurrencyScalar)
		}) {
			return true
		}
	}
	return false
}

// Validate each row before comparing keys. Every row must have a nonempty whole key on all reachable events.
func matrixConcurrencyKeys(rows []matrix.Combination, axes []string, nonemptyInvariant bool) ([][]string, bool) {
	keys := make([][]string, 0, len(rows))
	for _, row := range rows {
		key := make([]string, 0, len(axes))
		nonempty := nonemptyInvariant
		for _, axis := range axes {
			item, present := row.Get(axis)
			if !present {
				return nil, false
			}
			text, known := concurrencyScalarString(item)
			if !known {
				return nil, false
			}
			nonempty = nonempty || text != ""
			key = append(key, text)
		}
		if !nonempty {
			return nil, false
		}
		keys = append(keys, key)
	}
	return keys, true
}

func concurrencyScalarString(item value.Value) (string, bool) {
	if number, known := item.Number(); known {
		return exprvalues.PredicateString(number)
	}
	return item.ScalarString()
}

type concurrencyInvariant struct {
	known, nonempty, mayBeFalsy bool
}

// A known string conversion can be nonempty even when its expression value is falsy.
func concurrencyRunInvariant(expression syntax.Node, event string) concurrencyInvariant {
	if constant, known := evaluate.ConditionConstantValue(expression); known {
		text, scalar := exprvalues.PredicateString(constant)
		return concurrencyInvariant{scalar, scalar && text != "", !exprvalues.ExpressionTruthy(constant)}
	}
	if path, known := syntax.ReferencePath(expression); known && len(path) >= 2 && path[0] == "github" {
		isPullRequest := event == "pull_request" || event == "pull_request_target"
		if slices.Equal(path, []string{"github", "event", "pull_request", "number"}) {
			// Pull request payloads can be empty for merged pull requests and forks.
			// https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#pull_request
			return concurrencyInvariant{true, false, true}
		}
		if len(path) == 2 {
			switch path[1] {
			case "workflow", "run_id", "run_number", "run_attempt", "event_name":
				return concurrencyInvariant{true, true, false}
			case "head_ref", "base_ref":
				return concurrencyInvariant{true, isPullRequest, !isPullRequest}
			case "ref", "ref_name":
				// Other events may not provide a branch or tag (e.g. workflow_call).
				nonempty := isPullRequest || event == "push" || event == "release"
				return concurrencyInvariant{true, nonempty, !nonempty}
			}
		}
	}
	if logical, ok := expression.(*syntax.LogicalOpNode); ok && logical.Kind == syntax.LogicalOpNodeKindOr {
		left := concurrencyRunInvariant(logical.Left, event)
		right := concurrencyRunInvariant(logical.Right, event)
		// A truthy left operand contributes a nonempty scalar; a falsy one selects the right operand.
		return concurrencyInvariant{left.known && right.known, !left.mayBeFalsy || right.nonempty, left.mayBeFalsy && right.mayBeFalsy}
	}
	return concurrencyInvariant{}
}

// GitHub documents case-insensitive concurrency keys but not Unicode folding.
// Compare ASCII case variants and exact non-ASCII values conservatively.
func equalConcurrencyScalar(left, right string) bool {
	if left == right {
		return true
	}
	ascii := func(s string) bool {
		for _, c := range s {
			if c > 127 {
				return false
			}
		}
		return true
	}
	return ascii(left) && ascii(right) && strings.EqualFold(left, right)
}
