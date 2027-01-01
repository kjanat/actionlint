package suspicious

import (
	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/checking/rules/reporting"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
)

const matrixConcurrencyCollisionRule = "matrix-concurrency-collision"

// GitHub documents case-insensitive keys, same-group cancellation, and queue
// policies: https://docs.github.com/en/actions/how-tos/write-workflows/choose-when-workflows-run/control-workflow-concurrency
var MatrixConcurrencyCollisionRule = &define.Rule{
	Name:         "matrix-concurrency-collision",
	Description:  "Report matrix siblings that can cancel each other through a shared concurrency group",
	Category:     "suspicious",
	Subcategory:  "workflows",
	Maturity:     rule.NurseryMaturity,
	DefaultLevel: "warn",
	Explanation:  "A job-level group shared by matrix siblings can cause a leg to cancel another leg of the same run when cancel-in-progress is true. A max-parallel limit does not distinguish concurrency keys. The check covers known matrix combinations and nonempty shared keys that can be proved identical on the job's reachable events.",
	Help:         "Use workflow-level concurrency for inter-run cancellation, distinguish the matrix values in the group, or choose an explicit compatible queue policy for intended serialization.",
	Checks: func(define.RuleInputs) define.Checks {
		return define.Checks{Job: matrixConcurrencyCollision}
	},
}

func matrixConcurrencyCollision(job workflows.BoundJob) []reporting.StepFinding {
	if !workflows.MatrixConcurrencyCollision(job) {
		return nil
	}
	return []reporting.StepFinding{reporting.Warning(matrixConcurrencyCollisionRule, "", job.Concurrency.Group.Pos,
		"job %q has matrix legs sharing this concurrency group and cancel-in-progress is true; siblings can cancel each other. max-parallel is not part of the key. use workflow-level concurrency to cancel superseded runs, distinguish matrix values in the group, or choose an explicit compatible queue policy", job.Key())}
}
