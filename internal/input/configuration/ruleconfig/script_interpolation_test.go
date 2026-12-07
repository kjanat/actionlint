package ruleconfig

import (
	"slices"
	"testing"
)

func TestScriptInterpolationAllowedExpressionMatching(t *testing.T) {
	t.Parallel()
	options, err := NewScriptInterpolationOptions("github.sha", "GitHub.Repository", "steps.build.outputs.version")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path []string
		want bool
	}{
		{[]string{"github", "sha"}, true},
		{[]string{"github", "repository"}, true},
		{[]string{"steps", "build", "outputs", "version"}, true},
		{[]string{"github"}, false},
		{[]string{"github", "sh"}, false},
		{[]string{"github", "sha_extra"}, false},
		{[]string{"github", "sha", "length"}, false},
		{[]string{"github", "repository_owner"}, false},
		{[]string{"github", "event", "sha"}, false},
		{[]string{"steps", "build", "outputs"}, false},
		{[]string{"steps", "build.outputs", "version"}, false},
		{[]string{"steps", "build", "outputs.version"}, false},
		{[]string{"env", "sha"}, false},
		{nil, false},
	} {
		if got := options.AllowsExpressionReferencePath(tc.path); got != tc.want {
			t.Errorf("AllowsExpressionReferencePath(%q) = %t, want %t", tc.path, got, tc.want)
		}
	}
	var unconfigured *ScriptInterpolationOptions
	if unconfigured.AllowsExpressionReferencePath([]string{"github", "sha"}) {
		t.Error("nil options allowed github.sha")
	}
	if new(ScriptInterpolationOptions).AllowsExpressionReferencePath([]string{"github", "sha"}) {
		t.Error("empty options allowed github.sha")
	}
}

func TestScriptInterpolationAllowedExpressionValidation(t *testing.T) {
	t.Parallel()
	for _, expression := range []string{"", "github", "github.*", "github.sha*", "*.sha", "github..sha", ".github.sha", "github.sha.", "github.sha ", "github['sha']", "github[0]", "1github.sha", "github.1sha", "format('{0}', github.sha)", "github.sha || github.ref"} {
		if _, err := NewScriptInterpolationOptions(expression); err == nil {
			t.Errorf("accepted allowed expression %q", expression)
		}
	}
	for _, input := range []string{"allow-expressions: ['github.*']", "allow-expressions: [github]", "allow-prefixes: [runner]", "allow-expression: [github.sha]"} {
		var options ScriptInterpolationOptions
		if err := decodeTestConfig([]byte(input), &options); err == nil {
			t.Errorf("accepted %s", input)
		}
	}
}

func TestScriptInterpolationOptionsRoundTrip(t *testing.T) {
	t.Parallel()
	var options ScriptInterpolationOptions
	if err := decodeTestConfig([]byte("allow-expressions: [GitHub.SHA, github.repository, inputs.extra-args]"), &options); err != nil {
		t.Fatal(err)
	}
	if !options.AllowsExpressionReferencePath([]string{"inputs", "extra-args"}) || !options.AllowsExpressionReferencePath([]string{"github", "sha"}) {
		t.Fatalf("decoded options missed configured paths: %+v", options)
	}
	encoded, err := options.EncodeConfig()
	if err != nil {
		t.Fatal(err)
	}
	wire, ok := encoded.(scriptInterpolationWire)
	if !ok {
		t.Fatalf("encoded %T", encoded)
	}
	if want := []string{"GitHub.SHA", "github.repository", "inputs.extra-args"}; !slices.Equal(wire.AllowExpressions, want) {
		t.Fatalf("encoded %q, want %q", wire.AllowExpressions, want)
	}
	var unconfigured *ScriptInterpolationOptions
	encoded, err = unconfigured.EncodeConfig()
	if wire, ok := encoded.(scriptInterpolationWire); err != nil || !ok || wire.AllowExpressions != nil {
		t.Fatalf("nil options encoded %+v, %v", encoded, err)
	}
}
