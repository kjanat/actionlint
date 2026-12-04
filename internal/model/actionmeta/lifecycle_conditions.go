package actionmeta

const (
	PreIfField  = "runs.pre-if"
	PostIfField = "runs.post-if"
)

// StepsRunner.cs at actions/runner aea9aaa3a0b49933412c6f59d7f05be037207a28 evaluates pre-if and post-if as bare conditions with these contexts and functions.
var lifecycleConditionAvailability = actionExpressionAvailability{
	contexts: []string{"env", "github", "inputs", "job", "matrix", "needs", "runner", "secrets", "steps", "strategy", "vars"},
	functions: map[string]actionFunctionLimits{
		"always":    {0, 0},
		"cancelled": {0, 0},
		"failure":   {0, 0},
		"hashfiles": {1, 255},
		"success":   {0, 0},
	},
}

func expressionAvailability(field string) (actionExpressionAvailability, bool) {
	if field == PreIfField || field == PostIfField {
		return lifecycleConditionAvailability, true
	}
	availability, ok := actionMetadataAvailability[field]
	return availability, ok
}
