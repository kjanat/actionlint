package correctness

import (
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/checking/rules/reporting"
	"actionlint.kjanat.dev/v2/internal/input/references/reusableworkflows"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/evaluate"
	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"
	"actionlint.kjanat.dev/v2/internal/languages/yaml/codec"
	"actionlint.kjanat.dev/v2/internal/model/applicability"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/results"
)

var NumericValuesRule = &define.Rule{
	Name:            "numeric-values",
	Description:     "Report numeric values GitHub truncates or that cannot take effect",
	Category:        "correctness",
	Subcategory:     "values",
	Recommended:     true,
	SupportsActions: true,
	Scope:           rule.SourceConfiguration,
	Help:            "Set max-parallel to a positive whole number. Quote a version number in with:, env: or a matrix to keep its trailing zeros.",
	Examples: []rule.Example{
		rule.WorkflowExample("",
			"    strategy:\n      max-parallel: 1.5\n      matrix:\n        n: [1, 2]\n", "    strategy:\n      max-parallel: 1\n      matrix:\n        n: [1, 2]\n"),
		rule.WorkflowExample("Quote a version number.",
			"    steps:\n      - uses: actions/setup-python@v6\n        with:\n          python-version: 3.10\n", "    steps:\n      - uses: actions/setup-python@v6\n        with:\n          python-version: \"3.10\"\n"),
	},
	Prepare: define.PrepareWorkflowMetadata,
	Checks: func(c define.RuleInputs) define.Checks {
		return define.Checks{
			Workflow: TrailingZeroFloatsInWorkflow,
			Job: func(job workflows.BoundJob) []reporting.StepFinding {
				return append(NumericValues(job), TrailingZeroFloatsInJob(job, c.Workflows)...)
			},
			Step: TrailingZeroFloatsInStep,
		}
	},
}

// NumericValues reports a max-parallel GitHub truncates or that cannot take effect.
func NumericValues(job workflows.BoundJob) []reporting.StepFinding {
	if !job.Present() || job.Strategy == nil {
		return nil
	}
	value := job.Strategy.MaxParallel
	if value == nil {
		return nil
	}
	pos, whole, truncatedFrom := value.Pos, value.Value, value.TruncatedFrom
	if value.Expression != nil {
		number, known := constantNumber(value.Expression.Value)
		if !known {
			return nil
		}
		// GitHub casts the result of a max-parallel expression to a 32-bit integer and uses the
		// matrix size when the result is below one (WorkflowTemplateConverter.cs).
		pos, whole, truncatedFrom = value.Expression.Pos, int(math.Trunc(number)), ""
		if math.Trunc(number) != number {
			truncatedFrom = strconv.FormatFloat(number, 'f', -1, 64)
		}
	}
	var out []reporting.StepFinding
	if truncatedFrom != "" {
		out = append(out, reporting.Warning("numeric-values", "truncated", pos, "\"max-parallel\" value %s is truncated to %d", truncatedFrom, whole))
	}
	if whole <= 0 {
		out = append(out, reporting.Warning("numeric-values", "non-positive", pos, "\"max-parallel\" must be greater than zero but is %d", whole))
	}
	return out
}

func constantNumber(field string) (float64, bool) {
	text, wrapped := strings.CutPrefix(strings.TrimSpace(field), "${{")
	if !wrapped {
		return 0, false
	}
	lexer := syntax.NewLexer(text)
	expression, err := syntax.NewParser().ParseExpression(lexer)
	if err != nil || lexer.Offset() != len(text) {
		return 0, false
	}
	value, known := evaluate.ConditionConstantValue(expression)
	number, isNumber := value.(float64)
	return number, known && isNumber && !math.IsNaN(number) && !math.IsInf(number, 0)
}

var decimalWithTrailingZero = regexp.MustCompile(`^[-+]?[0-9]*\.[0-9]*0$`)

type trailingZeroFloats struct {
	workflow workflows.BoundWorkflow
	out      []reporting.StepFinding
}

func TrailingZeroFloatsInWorkflow(workflow workflows.BoundWorkflow) []reporting.StepFinding {
	if !workflow.Present() {
		return nil
	}
	floats := &trailingZeroFloats{workflow: workflow}
	floats.env(workflow.Env)
	return floats.out
}

func TrailingZeroFloatsInJob(job workflows.BoundJob, resolved *reusableworkflows.ResolvedWorkflows) []reporting.StepFinding {
	if !job.Present() {
		return nil
	}
	floats := &trailingZeroFloats{workflow: job.Workflow()}
	floats.workflowCall(job.WorkflowCall, resolved)
	floats.env(job.Env)
	floats.container(job.Container)
	if job.Services != nil {
		for _, id := range slices.Sorted(maps.Keys(job.Services.Value)) {
			if service := job.Services.Value[id]; service != nil {
				floats.container(service.Container)
			}
		}
	}
	if job.Strategy != nil {
		floats.matrix(job.Strategy.Matrix)
	}
	return floats.out
}

func TrailingZeroFloatsInStep(step workflows.BoundStep) []reporting.StepFinding {
	if !step.Present() {
		return nil
	}
	floats := &trailingZeroFloats{workflow: step.Workflow()}
	if action, present := step.Action(); present {
		floats.inputs(action.Inputs)
		for _, insertion := range action.InputInsertions {
			floats.inputMapping(insertion)
		}
	}
	floats.env(step.Env)
	for i := range floats.out {
		floats.out[i].Step = step
	}
	return floats.out
}

func (f *trailingZeroFloats) inputs(inputs map[string]*definition.ActionArgument) {
	for _, name := range slices.Sorted(maps.Keys(inputs)) {
		if argument := inputs[name]; argument != nil {
			f.scalar(argument.Value)
		}
	}
}

func (f *trailingZeroFloats) inputMapping(mapping *definition.ActionInputMapping) {
	if mapping == nil {
		return
	}
	f.inputs(mapping.Inputs)
	for _, insertion := range mapping.Insertions {
		f.inputMapping(insertion)
	}
}

func (f *trailingZeroFloats) workflowCall(call *definition.WorkflowCall, resolved *reusableworkflows.ResolvedWorkflows) {
	if call == nil || call.Uses == nil || call.Uses.ContainsExpression() {
		return
	}
	metadata, err := resolved.LookupForCall(call.Uses.Value)
	if err != nil || metadata == nil {
		return
	}
	for _, name := range slices.Sorted(maps.Keys(call.Inputs)) {
		declared, known := metadata.Inputs[name]
		if input := call.Inputs[name]; input != nil && known && declared.Type == definition.WorkflowCallEventInputTypeString {
			f.scalar(input.Value)
		}
	}
}

func (f *trailingZeroFloats) container(container *definition.Container) {
	if container != nil {
		f.env(container.Env)
	}
}

func (f *trailingZeroFloats) env(env *definition.Env) {
	if env == nil {
		return
	}
	for _, name := range slices.Sorted(maps.Keys(env.Vars)) {
		if variable := env.Vars[name]; variable != nil {
			f.scalar(variable.Value)
		}
	}
	for _, insertion := range env.Insertions {
		f.env(insertion)
	}
}

func (f *trailingZeroFloats) scalar(value *definition.String) {
	if value == nil || !value.SourceScalar.HasSource || value.SourceScalar.Kind != codec.ScalarNode {
		return
	}
	f.report(value.SourceScalar.Value, value.SourceScalar.Tag, value.SourceScalar.Style, value.Pos)
}

func (f *trailingZeroFloats) matrix(matrix *definition.Matrix) {
	if matrix == nil {
		return
	}
	for _, axis := range slices.Sorted(maps.Keys(matrix.Rows)) {
		if row := matrix.Rows[axis]; row != nil {
			for _, value := range row.Values {
				f.matrixValue(value)
			}
		}
	}
	if matrix.Include != nil {
		for _, combination := range matrix.Include.Combinations {
			if combination != nil {
				for _, axis := range slices.Sorted(maps.Keys(combination.Assigns)) {
					if assign := combination.Assigns[axis]; assign != nil {
						f.matrixValue(assign.Value)
					}
				}
			}
		}
	}
	for _, insertion := range matrix.Insertions {
		f.matrix(insertion)
	}
}

func (f *trailingZeroFloats) matrixValue(value definition.RawYAMLValue) {
	switch value := value.(type) {
	case *definition.RawYAMLString:
		f.report(value.Value, value.Tag, value.Style, value.Position)
	case *definition.RawYAMLArray:
		for _, element := range value.Elems {
			f.matrixValue(element)
		}
	case *definition.RawYAMLObject:
		for _, property := range slices.Sorted(maps.Keys(value.Props)) {
			f.matrixValue(value.Props[property])
		}
	}
}

func (f *trailingZeroFloats) report(text, tag string, style codec.Style, position *sourcetext.Position) {
	if style != 0 || tag != definition.YamlTagFloat || !decimalWithTrailingZero.MatchString(text) {
		return
	}
	finding := reporting.Warning("numeric-values", "trailing-zero-float", position, "%s", trailingZeroFloatMessage(text))
	if edit, ok := quotedScalarEdit(f.workflow.ExpressionSources[sourcetext.ZeroIfNil(position)], text); ok {
		finding.Start, finding.End = edit.Start, edit.End
		finding.Fixes = []results.Fix{{Description: "Quote the value", Applicability: applicability.Suggested, Edits: []results.Edit{edit}}}
	}
	f.out = append(f.out, finding)
}

func trailingZeroFloatMessage(text string) string {
	if passed, known := runnerFloatText(text); known {
		return fmt.Sprintf("YAML reads the unquoted %s as the number %s. Quote it to keep %q", text, passed, text)
	}
	return fmt.Sprintf("YAML reads the unquoted %s as a number and drops its trailing zeros. Quote it to keep %q", text, text)
}

// The runner converts a YAML number to a string with the invariant .NET "G15" format.
func runnerFloatText(text string) (string, bool) {
	number, err := strconv.ParseFloat(text, 64)
	if err != nil || number == 0 && math.Signbit(number) {
		return "", false
	}
	formatted := strconv.FormatFloat(number, 'g', 15, 64)
	return formatted, !strings.ContainsAny(formatted, "eE")
}

func quotedScalarEdit(source *definition.ScriptSource, text string) (results.Edit, bool) {
	if source == nil || source.Value != text {
		return results.Edit{}, false
	}
	start, startOK := source.Position(1, 1)
	end, endOK := source.EndPos(1, len(text)+1)
	if !startOK || !endOK {
		return results.Edit{}, false
	}
	return results.Edit{Start: sourcetext.ZeroIfNil(start), End: sourcetext.ZeroIfNil(end), Replacement: strconv.Quote(text)}, true
}
