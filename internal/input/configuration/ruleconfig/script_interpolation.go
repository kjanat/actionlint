package ruleconfig

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/input/configuration/configdecode"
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
		paths = append(paths, strings.Split(strings.ToLower(expression), "."))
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

func (o *ScriptInterpolationOptions) AllowsExpressionReferencePath(path []string) bool {
	if o == nil {
		return false
	}
	return slices.ContainsFunc(o.allowedReferencePaths, func(allowed []string) bool { return slices.Equal(allowed, path) })
}
