package ruleconfig

import (
	"slices"
	"testing"
)

func TestScriptInterpolationAllowedExpressionMatching(t *testing.T) {
	t.Parallel()
	options, err := NewScriptInterpolationOptions("github.sha", "GitHub.Repository", "steps.build.outputs.version", "env.SAFE_VALUE", "ENV.Mixed_Case", "github.event.client_payload.safe", "github.event.client_payload.kind")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path []string
		want bool
	}{
		{[]string{"github", "sha"}, true},
		{[]string{"GITHUB", "Sha"}, true},
		{[]string{"github", "repository"}, true},
		{[]string{"github", "REPOSITORY"}, true},
		{[]string{"env", "SAFE_VALUE"}, true},
		{[]string{"ENV", "SAFE_VALUE"}, true},
		{[]string{"env", "safe_value"}, false},
		{[]string{"env", "Safe_Value"}, false},
		{[]string{"env", "Mixed_Case"}, true},
		{[]string{"env", "mixed_case"}, false},
		{[]string{"env", "MIXED_CASE"}, false},
		{[]string{"env", "SAFE_VALUE", "x"}, false},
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
		{[]string{"env"}, false},
		{[]string{"github", "event", "client_payload", "SAFE"}, true},
		{[]string{"github", "event", "client_payload", "ſafe"}, false},
		{[]string{"github", "event", "client_payload", "ＳＡＦＥ"}, false},
		{[]string{"github", "event", "client_payload", "Kind"}, false},
		{[]string{"env", "ſAFE_VALUE"}, false},
		{nil, false},
	} {
		if got := options.AllowsSpelledExpressionReferencePath(tc.path); got != tc.want {
			t.Errorf("AllowsSpelledExpressionReferencePath(%q) = %t, want %t", tc.path, got, tc.want)
		}
	}
	var unconfigured *ScriptInterpolationOptions
	if unconfigured.AllowsSpelledExpressionReferencePath([]string{"github", "sha"}) {
		t.Error("nil options allowed github.sha")
	}
	if new(ScriptInterpolationOptions).AllowsSpelledExpressionReferencePath([]string{"github", "sha"}) {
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
	if !options.AllowsSpelledExpressionReferencePath([]string{"inputs", "extra-args"}) || !options.AllowsSpelledExpressionReferencePath([]string{"github", "sha"}) {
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
