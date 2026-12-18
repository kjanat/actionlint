package ruleconfig

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/input/configuration/configdecode"
	"actionlint.kjanat.dev/v2/internal/languages/runnerjson"
)

type ScriptInterpolationOptions struct {
	allowedExpressions    []string
	allowedReferencePaths [][]string
}

type scriptInterpolationWire struct {
	AllowExpressions []string `yaml:"allow-expressions"`
}

const ExpressionReferencePathPattern = `^[A-Za-z_][A-Za-z0-9_-]*(?:\.[A-Za-z_][A-Za-z0-9_-]*)+$`

var expressionReferencePathExpression = regexp.MustCompile(ExpressionReferencePathPattern)

func NewScriptInterpolationOptions(allowedExpressions ...string) (*ScriptInterpolationOptions, error) {
	paths := make([][]string, 0, len(allowedExpressions))
	for _, expression := range allowedExpressions {
		if !expressionReferencePathExpression.MatchString(expression) {
			return nil, fmt.Errorf("invalid script-interpolation allowed expression %q: use a dotted context path such as github.sha", expression)
		}
		paths = append(paths, strings.Split(expression, "."))
	}
	return &ScriptInterpolationOptions{allowedExpressions: slices.Clone(allowedExpressions), allowedReferencePaths: paths}, nil
}

func (o *ScriptInterpolationOptions) DecodeConfig(value any) error {
	var wire scriptInterpolationWire
	if err := configdecode.Decode(value, &wire); err != nil {
		return err
	}
	next, err := NewScriptInterpolationOptions(wire.AllowExpressions...)
	if err != nil {
		return err
	}
	*o = *next
	return nil
}

func (o *ScriptInterpolationOptions) EncodeConfig() (any, error) {
	if o == nil {
		return scriptInterpolationWire{}, nil
	}
	return scriptInterpolationWire{AllowExpressions: slices.Clone(o.allowedExpressions)}, nil
}

func (o *ScriptInterpolationOptions) AllowsSpelledExpressionReferencePath(spelledPath []string) bool {
	if o == nil {
		return false
	}
	return slices.ContainsFunc(o.allowedReferencePaths, func(allowed []string) bool { return referencePathsMatch(allowed, spelledPath) })
}

func referencePathsMatch(allowed, spelled []string) bool {
	if len(allowed) != len(spelled) || !sameRunnerKey(allowed[0], spelled[0]) {
		return false
	}
	// Runners outside Windows build env with Ordinal keys: https://github.com/actions/runner/blob/a3df03d35a925d4e832af530442be1eea7412df4/src/Runner.Worker/StepsRunner.cs#L101-L105
	caseSensitive := sameRunnerKey(allowed[0], "env")
	for i := 1; i < len(allowed); i++ {
		if caseSensitive && allowed[i] != spelled[i] || !caseSensitive && !sameRunnerKey(allowed[i], spelled[i]) {
			return false
		}
	}
	return true
}

func sameRunnerKey(left, right string) bool {
	return runnerjson.OrdinalIgnoreCaseKey(left) == runnerjson.OrdinalIgnoreCaseKey(right)
}
