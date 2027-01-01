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
	if result, known := concurrency.Group.ConstantValue(); known {
		text, scalar := value.FromJSON(result, value.Origin{}).ScalarString()
		if !scalar || text == "" {
			return false
		}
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
		// The github context of a reusable workflow belongs to its caller,
		// whose triggering event and condition outcomes are not known here.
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
	expressions, parsed := evaluate.TemplateExpressions(concurrency.Group.Value)
	if !parsed {
		return false
	}
	// The template literals and run-invariant expressions are identical in all
	// legs. Equal scalar values at every matrix substitution prove equal keys;
	// different substitutions might still concatenate to one key, but are left
	// undiagnosed. Concurrency keys are case insensitive.
	var axes []string
	for _, expression := range expressions {
		if path, known := syntax.ReferencePath(expression); known && len(path) == 2 && path[0] == "matrix" {
			axes = append(axes, path[1])
			continue
		}
		for _, event := range events {
			if known, nonempty := concurrencyRunInvariant(expression, event); !known || !nonempty {
				return false
			}
		}
	}
	keys, known := matrixConcurrencyKeys(rows, axes)
	if !known {
		return false
	}
	if selectedRows != nil {
		keys, known = matrixConcurrencyKeys(selectedRows, axes)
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

// Validate every row before returning a collision. Missing or empty values
// cannot prove a valid nonempty key, regardless of the declaration order.
func matrixConcurrencyKeys(rows []matrix.Combination, axes []string) ([][]string, bool) {
	keys := make([][]string, 0, len(rows))
	for _, row := range rows {
		key := make([]string, 0, len(axes))
		for _, axis := range axes {
			item, present := row.Get(axis)
			text, known := item.ScalarString()
			if !present || !known || text == "" {
				return nil, false
			}
			key = append(key, text)
		}
		keys = append(keys, key)
	}
	return keys, true
}

// Recognize only run-level, truthy scalar references and disjunctions with a
// proven truthy alternative on each reachable event. Optional PR references
// require a fallback when a non-PR event can run the job. See
// https://docs.github.com/en/actions/reference/workflows-and-actions/contexts
// and the documented concurrency fallback example at
// https://docs.github.com/en/actions/how-tos/write-workflows/choose-when-workflows-run/control-workflow-concurrency
func concurrencyRunInvariant(expression syntax.Node, event string) (known, nonempty bool) {
	if constant, known := evaluate.ConditionConstantValue(expression); known {
		text, scalar := value.FromJSON(constant, value.Origin{}).ScalarString()
		return scalar, scalar && text != "" && exprvalues.ExpressionTruthy(constant)
	}
	if path, known := syntax.ReferencePath(expression); known && len(path) >= 2 && path[0] == "github" {
		isPullRequest := event == "pull_request" || event == "pull_request_target"
		if slices.Equal(path, []string{"github", "event", "pull_request", "number"}) {
			// The pull_request webhook payload can be empty, including for
			// merged pull requests and forks, per GitHub's event reference:
			// https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#pull_request
			return true, false
		}
		if len(path) == 2 {
			switch path[1] {
			case "workflow", "run_id", "run_number", "run_attempt", "event_name":
				return true, true
			case "head_ref", "base_ref":
				return true, isPullRequest
			case "ref", "ref_name":
				// GitHub documents a ref for these events. Other events
				// may not provide a branch or tag (e.g. workflow_call).
				return true, isPullRequest || event == "push" || event == "release"
			}
		}
	}
	if logical, ok := expression.(*syntax.LogicalOpNode); ok && logical.Kind == syntax.LogicalOpNodeKindOr {
		leftKnown, leftNonempty := concurrencyRunInvariant(logical.Left, event)
		rightKnown, rightNonempty := concurrencyRunInvariant(logical.Right, event)
		return leftKnown && rightKnown, leftNonempty || rightNonempty
	}
	return false, false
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
