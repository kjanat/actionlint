package correctness

import (
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/checking/rules/reporting"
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
	Help:            "Set max-parallel to a positive whole number. Quote an action input such as a version number to keep its trailing zeros.",
	Examples: []rule.Example{
		rule.WorkflowExample("",
			"    strategy:\n      max-parallel: 1.5\n      matrix:\n        n: [1, 2]\n", "    strategy:\n      max-parallel: 1\n      matrix:\n        n: [1, 2]\n"),
		rule.WorkflowExample("Quote a version number.",
			"    steps:\n      - uses: actions/setup-python@v6\n        with:\n          python-version: 3.10\n", "    steps:\n      - uses: actions/setup-python@v6\n        with:\n          python-version: \"3.10\"\n"),
	},
	Checks: define.Fixed(define.Checks{Job: NumericValues, Step: FloatActionInputsWithTrailingZeros}),
}

// NumericValues reports a max-parallel GitHub truncates or that cannot take effect.
func NumericValues(job workflows.BoundJob) []reporting.StepFinding {
	if !job.Present() || job.Strategy == nil {
		return nil
	}
	value := job.Strategy.MaxParallel
	if value == nil || value.Expression != nil {
		return nil
	}
	pos := value.Pos
	var out []reporting.StepFinding
	if from := value.TruncatedFrom; from != "" {
		out = append(out, reporting.Warning("numeric-values", "truncated", pos, "\"max-parallel\" value %s is truncated to %d", from, value.Value))
	}
	if value.Value <= 0 {
		out = append(out, reporting.Warning("numeric-values", "non-positive", pos, "\"max-parallel\" must be greater than zero but is %d", value.Value))
	}
	return out
}

var decimalWithTrailingZero = regexp.MustCompile(`^[-+]?[0-9]*\.[0-9]*0$`)

func FloatActionInputsWithTrailingZeros(step workflows.BoundStep) []reporting.StepFinding {
	action, present := step.Action()
	if !present {
		return nil
	}
	var out []reporting.StepFinding
	for _, name := range slices.Sorted(maps.Keys(action.Inputs)) {
		argument := action.Inputs[name]
		if argument == nil || argument.Value == nil || writtenThroughAlias(argument) {
			continue
		}
		scalar := argument.Value.SourceScalar
		if !scalar.HasSource || scalar.Kind != codec.ScalarNode || scalar.Style != 0 || scalar.Tag != definition.YamlTagFloat || !decimalWithTrailingZero.MatchString(scalar.Value) {
			continue
		}
		finding := reporting.Warning("numeric-values", "trailing-zero-float-input", argument.Value.Pos, "%s", floatActionInputMessage(argument.Name.Text(), scalar.Value))
		finding.Step = step
		if edit, ok := quotedScalarEdit(argument.Source, scalar.Value); ok {
			finding.Fixes = []results.Fix{{Description: "Quote the value", Applicability: applicability.Suggested, Edits: []results.Edit{edit}}}
		}
		out = append(out, finding)
	}
	return out
}

// YAML requires an anchor before each alias, so an aliased value starts before its key.
func writtenThroughAlias(argument *definition.ActionArgument) bool {
	value, valueKnown := argument.Value.Position()
	key, keyKnown := argument.Name.Position()
	return valueKnown && keyKnown && value.IsBefore(key)
}

func floatActionInputMessage(input, text string) string {
	if passed, known := runnerFloatText(text); known {
		return "input \"" + input + "\" receives " + passed + " instead of " + text + ". YAML reads an unquoted " + text + " as a number. Quote it to pass \"" + text + "\""
	}
	return "input \"" + input + "\" loses the trailing zeros of " + text + ". YAML reads an unquoted " + text + " as a number. Quote it to pass \"" + text + "\""
}

// The runner converts a YAML number to an input string with the invariant .NET "G15" format.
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
