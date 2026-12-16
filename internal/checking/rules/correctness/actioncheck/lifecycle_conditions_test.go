package actioncheck_test

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/rules/correctness/actioncheck"
	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
)

func TestLifecycleConditions(t *testing.T) {
	t.Parallel()
	type want struct {
		rule, code   string
		line, column int
		message      string
	}
	const (
		javascript = "  using: node24\n  main: main.js\n  pre: main.js\n  post: main.js\n"
		docker     = "  using: docker\n  image: docker://alpine\n  pre-entrypoint: pre.sh\n  post-entrypoint: post.sh\n"
	)
	for _, tc := range []struct {
		name, runs, conditions string
		want                   []want
	}{
		{"JavaScript syntax error", javascript, "  pre-if: github.actor + \n", []want{{"expression-syntax", "expression-syntax", 8, 24, `has an invalid expression: got unexpected character '+' while lexing expression, expecting 'a'..'z', 'A'..'Z', '_', '0'..'9', ''', '}', '(', ')', '[', ']', '.', '!', '<', '>', '=', '&', '|', '*', ',', ' '. located at position 14 within the expression at "runs.pre-if" in action metadata`}}},
		{"JavaScript unknown function", javascript, "  post-if: unknownHook()\n", []want{{"expression-call", "expression-call", 8, 12, `calls unknown function "unknownhook" at "runs.post-if" in action metadata`}}},
		{"Docker syntax error", docker, "  pre-if: github.actor + \n", []want{{"expression-syntax", "expression-syntax", 8, 24, `has an invalid expression: got unexpected character '+' while lexing expression, expecting 'a'..'z', 'A'..'Z', '_', '0'..'9', ''', '}', '(', ')', '[', ']', '.', '!', '<', '>', '=', '&', '|', '*', ',', ' '. located at position 14 within the expression at "runs.pre-if" in action metadata`}}},
		{"Docker unknown function", docker, "  post-if: unknownHook()\n", []want{{"expression-call", "expression-call", 8, 12, `calls unknown function "unknownhook" at "runs.post-if" in action metadata`}}},
		{"unavailable context", javascript, "  post-if: probe.value\n", []want{{"context-availability", "expression-context", 8, 12, `uses context "probe" which is not available. available contexts are "env", "github", "inputs", "job", "matrix", "needs", "runner", "secrets", "steps", "strategy", "vars" at "runs.post-if" in action metadata`}}},
		{"special function arguments", docker, "  pre-if: always(github)\n", []want{{"expression-call", "expression-call", 8, 11, `calls function "always" with 1 argument(s); expected at least 0 and at most 0 at "runs.pre-if" in action metadata`}}},
		{"valid conditions", javascript, "  pre-if: runner.os == 'Linux'\n  post-if: always()\n", nil},
		{"valid runner contexts", docker, "  pre-if: success() && steps.build.outcome == 'success' && hashFiles('go.sum') != ''\n  post-if: cancelled() || failure() || vars.CLEANUP == env.CLEANUP\n", nil},
		{"condition that is always true", javascript, "  post-if: true\n", []want{{"if-cond", "constant-condition", 8, 12, `constant expression "true" in runs.post-if is always truthy. remove runs.post-if`}}},
		{"condition that is always false", docker, "  pre-if: false\n", []want{{"if-cond", "constant-condition", 8, 11, `constant expression "false" in runs.pre-if is always falsy. the pre step of the action never runs`}}},
		{"constant inside an expression that the schema forbids", javascript, "  pre-if: \"${{ 1 == 1 }}\"\n", []want{{"syntax-check", "expression-forbidden", 8, 11, `expressions are not allowed at "runs.pre-if" in action metadata`}}},
		{"condition without a value", javascript, "  post-if:\n", []want{{"syntax-check", "invalid-field-type", 8, 11, `expected a non-empty string at "runs.post-if" in action metadata`}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := "name: Probe\ndescription: Audit\nruns:\n" + tc.runs + tc.conditions
			meta, err := actionmeta.ParseActionMetadata("action.yml", []byte(source))
			if err != nil {
				t.Fatal(err)
			}
			for _, call := range []struct {
				name       string
				standalone bool
			}{{"standalone", true}, {"local call", false}} {
				findings := actioncheck.Standalone(meta, actionmeta.ReferencedFiles{})
				if !call.standalone {
					findings = actioncheck.Check(meta, &sourcetext.Position{Line: 2, Column: 15}, actionmeta.ReferencedFiles{})
				}
				if len(findings) != len(tc.want) {
					t.Fatalf("%s: want %d findings, got %+v", call.name, len(tc.want), findings)
				}
				for i, w := range tc.want {
					f := findings[i]
					if f.Rule != w.rule || f.Code != w.code || f.Start.Line != w.line || f.Start.Column != w.column || f.Message != w.message || f.Path != "action.yml" {
						t.Fatalf("%s: want %+v, got %+v", call.name, w, f)
					}
				}
			}
		})
	}
}
