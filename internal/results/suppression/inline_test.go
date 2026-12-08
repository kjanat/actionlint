package suppression

import (
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/results"

	"github.com/google/go-cmp/cmp"
)

func TestInlineSuppressionSpellings(t *testing.T) {
	t.Parallel()
	for _, declaration := range []string{
		"actionlint:ignore expression,shellcheck",
		"actionlint:ignore expression shellcheck",
		"actionlint:ignore\texpression\tshellcheck",
		"actionlint:ignore expression, shellcheck expression",
		"actionlint-ignore expression,shellcheck",
		"actionlint-ignore expression shellcheck",
		"actionlint-ignore\texpression,\tshellcheck",
		"ignore expression,shellcheck",
		"ignore expression shellcheck",
		"ignore\texpression,\tshellcheck",
		"ignore[expression,shellcheck]",
		"ignore[expression shellcheck]",
		"ignore[ expression,\tshellcheck expression ]",
	} {
		for _, next := range []string{"next: value", "next: ["} {
			for _, ending := range []string{"\n", "\r\n"} {
				t.Run(declaration+"/"+next+"/"+ending, func(t *testing.T) {
					t.Parallel()
					source := strings.ReplaceAll("run: | # "+declaration+" -- reviewed -- input\n  echo first\n  echo second\n"+next+"\n", "\n", ending)
					directives, findings := ParseInlineSuppressions([]byte(source), []string{"expression", "shellcheck"}, rule.Names{})
					want := []Directive{{
						Position: sourcetext.Position{Line: 1, Column: 8}, Lines: sourcetext.LineRange{First: 1, Last: 3},
						Selectors: []Selector{{RuleName: "expression"}, {RuleName: "shellcheck"}}, Reason: "reviewed -- input",
					}}
					if len(findings) != 0 {
						t.Fatalf("unexpected grammar diagnostics: %+v", findings)
					}
					if diff := cmp.Diff(want, directives); diff != "" {
						t.Fatal(diff)
					}
					result, _ := Evaluate(directives, nil, rule.Names{})
					for _, rule := range []string{"expression", "shellcheck"} {
						if !result.Suppresses(rule, sourcetext.LineRange{First: 2, Last: 2}) || result.Suppresses(rule, sourcetext.LineRange{First: 4, Last: 4}) {
							t.Fatalf("wrong declaration extent for %s", rule)
						}
					}
				})
			}
		}
	}
}

func TestInlineSuppressionNextLineSpellings(t *testing.T) {
	t.Parallel()
	for _, command := range []string{"actionlint:ignore-next-line", "actionlint-ignore-next-line", "ignore-next-line"} {
		for _, selectors := range []string{"expression,shellcheck", "expression shellcheck", "expression,\tshellcheck"} {
			t.Run(command+"/"+selectors, func(t *testing.T) {
				t.Parallel()
				source := "# " + command + " " + selectors + "\nrun: |\n  echo ok\nnext: value\n"
				directives, findings := ParseInlineSuppressions([]byte(source), []string{"expression", "shellcheck"}, rule.Names{})
				want := []Directive{{Position: sourcetext.Position{Line: 1, Column: 1}, Lines: sourcetext.LineRange{First: 2, Last: 3}, Selectors: []Selector{{RuleName: "expression"}, {RuleName: "shellcheck"}}}}
				if len(findings) != 0 {
					t.Fatalf("unexpected grammar diagnostics: %+v", findings)
				}
				if diff := cmp.Diff(want, directives); diff != "" {
					t.Fatal(diff)
				}
			})
		}
	}
}

func TestInlineSuppressionSpellingIsolation(t *testing.T) {
	t.Parallel()
	for _, declaration := range []string{"actionlint:ignore expression", "actionlint-ignore expression", "ignore[expression]", "ignore expression", "ignore-next-line expression"} {
		for _, next := range []string{"next: value", "next: ["} {
			source := "name: '# " + declaration + "' # ignored by another tool\nrun: |\n  # " + declaration + "\n  echo ok\n" + next + "\n"
			directives, findings := ParseInlineSuppressions([]byte(source), []string{"expression"}, rule.Names{})
			if len(directives) != 0 || len(findings) != 0 {
				t.Fatalf("text became a directive: %q: %+v, %+v", source, directives, findings)
			}
		}
	}
}

func TestIgnoreProse(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"ignore", "ignore docs as they are built elsewhere.", "ignore unknown files"} {
		for _, next := range []string{"next: value", "next: ["} {
			source := "paths-ignore: # " + text + "\n  - '**/*.md'\n" + next + "\n"
			directives, findings := ParseInlineSuppressions([]byte(source), []string{"expression", "shellcheck"}, rule.Names{})
			if len(directives) != 0 || len(findings) != 0 {
				t.Fatalf("prose %q produced directives=%v findings=%v", text, directives, findings)
			}
		}
	}
}

func TestRuleNameSimilarToSelector(t *testing.T) {
	t.Parallel()
	for selectorText, want := range map[string]string{"unknown": "", "unknown/code": "", "shellchekc": "shellcheck", "shellchekc/SC2086": "shellcheck"} {
		if got := RuleNameSimilarToSelector(Selector{DiagnosticCode: selectorText}, []string{"expression", "shellcheck"}); got != want {
			t.Errorf("%s: similar rule name=%q, want %q", selectorText, got, want)
		}
	}
}

func TestNameOfNoRuleSelectsThatDiagnosticCodeOfAnyRule(t *testing.T) {
	t.Parallel()
	for _, declaration := range []string{"ignore[missing-key]", "actionlint:ignore missing-key", "ignore[vendor/check]"} {
		directives, findings := ParseInlineSuppressions([]byte("run: echo ok # "+declaration+"\n"), []string{"expression", "syntax-check"}, rule.Names{})
		if len(findings) != 0 || len(directives) != 1 || len(directives[0].Selectors) != 1 || !directives[0].Selectors[0].SelectsDiagnosticCodeOfAnyRule() {
			t.Fatalf("%s: directives=%+v findings=%+v, want one diagnostic code selector", declaration, directives, findings)
		}
		selector := directives[0].Selectors[0]
		code := selector.String()
		if !selector.MatchesDiagnostic(rule.Names{}, "syntax-check", code) || !selector.MatchesDiagnostic(rule.Names{}, "another-rule", code) || selector.MatchesDiagnostic(rule.Names{}, "syntax-check", "other-code") || selector.MatchesDiagnostic(rule.Names{}, code, "") {
			t.Fatalf("%s: selector %+v matches the wrong diagnostics", declaration, selector)
		}
	}
	const plain = "run: echo ok # ignore missing-key\nrun: echo ok # ignore expression/\n# ignore this for now\nrun: echo ok\n"
	if directives, findings := ParseInlineSuppressions([]byte(plain), []string{"expression", "syntax-check"}, rule.Names{}); len(directives) != 0 || len(findings) != 1 || findings[0].Start.Line != 2 {
		t.Fatalf("directives=%+v findings=%+v, want no directive and the malformed selector on line 2", directives, findings)
	}
	directives, plainIgnoreCommentsNamingNoRule, findings := ParseInlineSuppressionsAndPlainIgnoreCommentsNamingNoRule([]byte(plain), []string{"expression", "syntax-check"}, rule.Names{})
	if len(directives) != 0 || len(findings) != 1 || len(plainIgnoreCommentsNamingNoRule) != 1 ||
		plainIgnoreCommentsNamingNoRule[0].Position.Line != 1 || !slices.Equal(plainIgnoreCommentsNamingNoRule[0].Selectors, []Selector{{DiagnosticCode: "missing-key"}}) {
		t.Fatalf("directives=%+v plain=%+v findings=%+v, want the trailing comment on line 1 as the only plain ignore comment", directives, plainIgnoreCommentsNamingNoRule, findings)
	}
}

func TestDiagnosticCodeSelectorFollowsThePolicyOfTheDiagnosticRule(t *testing.T) {
	t.Parallel()
	directives, findings := ParseInlineSuppressions([]byte("run: echo ok # ignore[code-a]\n"), []string{"expression", "shellcheck"}, rule.Names{})
	if len(findings) != 0 || len(directives) != 1 {
		t.Fatalf("directives=%+v findings=%+v", directives, findings)
	}
	line := sourcetext.LineRange{First: 1, Last: 1}
	evaluation, reports := Evaluate(directives, func(name string) Decision {
		return Decision{Suppress: name != "shellcheck", Report: name == "shellcheck"}
	}, rule.Names{})
	if len(reports) != 0 {
		t.Fatalf("reports before a diagnostic is known: %+v", reports)
	}
	if !evaluation.SuppressesDiagnostic("expression", "code-a", line) || evaluation.SuppressesDiagnostic("expression", "code-b", line) || evaluation.SuppressesDiagnostic("expression", "code-a", sourcetext.LineRange{First: 2, Last: 2}) {
		t.Fatal("diagnostic code selector suppresses the wrong diagnostics of an allowed rule")
	}
	if evaluation.SuppressesDiagnostic("shellcheck", "code-a", line) {
		t.Fatal("diagnostic code selector suppressed a rule whose suppression the policy forbids")
	}
	forbidden := evaluation.ReportsForDiagnostic("shellcheck", "code-a", line)
	if len(forbidden) != 1 || forbidden[0].Rule != "forbidden-suppression" || forbidden[0].Start.Line != 1 || forbidden[0].Message != "inline suppression of code-a is disallowed by policy.forbidden-suppression" {
		t.Fatalf("forbidden reports: %+v", forbidden)
	}
	if allowed := evaluation.ReportsForDiagnostic("expression", "code-a", line); len(allowed) != 0 {
		t.Fatalf("reports for an allowed rule: %+v", allowed)
	}
	withoutPolicy, _ := Evaluate(directives, nil, rule.Names{})
	if !withoutPolicy.SuppressesDiagnostic("shellcheck", "code-a", line) || len(withoutPolicy.ReportsForDiagnostic("shellcheck", "code-a", line)) != 0 {
		t.Fatal("a nil policy permits every exception")
	}
}

func TestActionSuppressionRuleNamesTheSplit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ declaration, detail string }{
		{"actionlint:ignore action", `use the rule IDs listed at`},
		{"ignore[action/missing-file]", `diagnostic code "missing-file" belongs to rule "missing-file"; see`},
	} {
		want := `rule "action" was split into one rule ID per action check; ` + tc.detail + ` https://github.com/kjanat/actionlint/blob/master/docs/config-migration.md#action-rule-split.`
		_, findings := ParseInlineSuppressions([]byte("main: dist/main.mjs # "+tc.declaration+"\n"), []string{"missing-file", "invalid-action-reference"}, rule.Names{})
		if len(findings) != 1 || findings[0].Message != want {
			t.Errorf("%s: findings=%v, want one finding with message %q", tc.declaration, findings, want)
		}
	}
}

func TestBracketedSuppressionTrailingTextMessage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		line    string
		message string
		column  int
	}{
		{"run: echo ok # ignore[expression]: reviewed caller", `unexpected text ": reviewed caller" after the closing bracket. Put a reason after " -- ", as in "ignore[expression] -- reviewed caller"`, 34},
		{"run: echo é #  ignore[expression]: reviewed caller", `unexpected text ": reviewed caller" after the closing bracket. Put a reason after " -- ", as in "ignore[expression] -- reviewed caller"`, 34},
		{"run: echo ok # ignore[expression] note -- reviewed", `unexpected text "note" after the closing bracket. Put a reason after " -- ", as in "ignore[expression] -- note -- reviewed"`, 35},
		{"run: echo ok # ignore[expression]]", `unexpected text "]" after the closing bracket. Put a reason after " -- ", as in "ignore[expression] -- REASON"`, 34},
		{"run: echo ok # ignore[expression][shellcheck]", `unexpected text "[shellcheck]" after the closing bracket. Put a reason after " -- ", as in "ignore[expression] -- REASON"`, 34},
		{"run: echo ok # ignore[expression", `inline suppression must use "ignore[RULE ...]" with a closing bracket`, 14},
		{"run: echo ok # ignore[expr[ession]", `inline suppression must use "ignore[RULE ...]" with a closing bracket`, 14},
	} {
		for _, next := range []string{"next: value", "next: ["} {
			t.Run(tc.line+"/"+next, func(t *testing.T) {
				t.Parallel()
				_, findings := ParseInlineSuppressions([]byte(tc.line+"\n"+next+"\n"), []string{"expression", "shellcheck"}, rule.Names{})
				want := []results.Diagnostic{{Rule: "inline-suppression", Start: sourcetext.Position{Line: 1, Column: tc.column}, Message: tc.message}}
				if diff := cmp.Diff(want, findings); diff != "" {
					t.Fatal(diff)
				}
			})
		}
	}
}

func TestPlainIgnoreNextLineRecovery(t *testing.T) {
	t.Parallel()
	for _, next := range []string{"next: value", "next: ["} {
		for _, ending := range []string{"\n", "\r\n"} {
			source := strings.ReplaceAll("#ignore-next-line\texpression\nrun: |\n  echo ok\n"+next+"\n", "\n", ending)
			directives, findings := ParseInlineSuppressions([]byte(source), []string{"expression"}, rule.Names{})
			if len(findings) != 0 || len(directives) != 1 {
				t.Fatalf("plain next-line directive: %+v, %+v", directives, findings)
			}
			result, _ := Evaluate(directives, nil, rule.Names{})
			if !result.Suppresses("expression", sourcetext.LineRange{First: 2, Last: 3}) || result.Suppresses("expression", sourcetext.LineRange{First: 4, Last: 4}) {
				t.Fatalf("wrong declaration extent: %+v", directives)
			}
		}
	}
}

func TestInlineSuppressionMalformedSpellings(t *testing.T) {
	t.Parallel()
	for _, declaration := range []string{
		"actionlint:ignore expression,",
		"actionlint:ignore expression, ,shellcheck",
		"actionlint-ignore ,expression",
		"actionlint-ignore expression,,shellcheck",
		"actionlint-ignore",
		"actionlint-ignore-next-line expression",
		"ignore expression,,shellcheck",
		"ignore-next-line expression",
		"ignore[]",
		"ignore[ ]",
		"ignore[expression,]",
		"ignore[expression, ,shellcheck]",
		"ignore[expression",
		"ignore[expression]]",
		"ignore[expression][shellcheck]",
		"ignore[expression] trailing",
		"ignore[expression] --",
	} {
		for _, next := range []string{"next: value", "next: ["} {
			t.Run(declaration+"/"+next, func(t *testing.T) {
				t.Parallel()
				source := "run: echo ok # " + declaration + "\n" + next + "\n"
				directives, findings := ParseInlineSuppressions([]byte(source), []string{"expression", "shellcheck"}, rule.Names{})
				if len(directives) != 0 || len(findings) != 1 || findings[0].Rule != "inline-suppression" {
					t.Fatalf("malformed directive accepted: %+v, %+v", directives, findings)
				}
			})
		}
	}
}

func TestInlineSuppressionStages(t *testing.T) {
	t.Parallel()
	const source = `name: one
  two # actionlint:ignore cache-operation, cache-operation -- reviewed -- intentionally unused
run-name: |
  two # actionlint:ignore cache-operation, cache-operation -- reviewed -- intentionally unused
`
	comments := collectInlineSuppressionComments([]byte(source))
	if len(comments) != 1 || comments[0].pos != (sourcetext.Position{Line: 2, Column: 7}) || comments[0].standalone {
		t.Fatalf("want only the real closing comment at 2:7, got %+v", comments)
	}
	directive, err := parseInlineSuppression(comments[0], []string{"cache-operation"}, rule.Names{})
	if err != nil {
		t.Fatal(err)
	}
	want := Directive{
		Position: sourcetext.Position{Line: 2, Column: 7}, Lines: sourcetext.LineRange{First: 2, Last: 2},
		Selectors: []Selector{{RuleName: "cache-operation"}}, Reason: "reviewed -- intentionally unused",
	}
	if diff := cmp.Diff(want, directive, cmp.AllowUnexported(Directive{})); diff != "" {
		t.Fatal(diff)
	}
}

func TestRuleAndDiagnosticCodeSelectors(t *testing.T) {
	t.Parallel()
	for _, declaration := range []string{
		"ignore[expression/code-a, shellcheck]",
		"actionlint:ignore expression/code-a shellcheck -- reviewed",
		"ignore expression/code-a,shellcheck",
	} {
		for _, next := range []string{"next: value", "next: ["} {
			t.Run(declaration+"/"+next, func(t *testing.T) {
				t.Parallel()
				directives, findings := ParseInlineSuppressions([]byte("run: echo ok # "+declaration+"\n"+next+"\n"), []string{"expression", "shellcheck"}, rule.Names{})
				if len(findings) != 0 || len(directives) != 1 || !slices.Equal(directives[0].Selectors, []Selector{{RuleName: "expression", DiagnosticCode: "code-a"}, {RuleName: "shellcheck"}}) {
					t.Fatalf("directives=%+v findings=%+v", directives, findings)
				}
				var policyRules []string
				evaluation, reports := Evaluate(directives, func(name string) Decision {
					policyRules = append(policyRules, name)
					return Decision{Suppress: true, Report: name == "expression"}
				}, rule.Names{})
				if !slices.Equal(policyRules, []string{"expression", "shellcheck"}) {
					t.Fatalf("policy received %q", policyRules)
				}
				if len(reports) != 1 || reports[0].Message != "inline suppression of expression/code-a is disallowed by policy.forbidden-suppression" {
					t.Fatalf("reports=%+v", reports)
				}
				line := sourcetext.LineRange{First: 1, Last: 1}
				for _, tc := range []struct {
					ruleName, diagnosticCode string
					want                     bool
				}{
					{"expression", "code-a", true},
					{"expression", "code-b", false},
					{"expression", "", false},
					{"shellcheck", "SC2086", true},
					{"shellcheck", "", true},
				} {
					if got := evaluation.SuppressesDiagnostic(tc.ruleName, tc.diagnosticCode, line); got != tc.want {
						t.Errorf("SuppressesDiagnostic(%q, %q) = %v, want %v", tc.ruleName, tc.diagnosticCode, got, tc.want)
					}
				}
				if evaluation.Suppresses("expression", line) || !evaluation.Suppresses("shellcheck", line) {
					t.Fatal("rule-wide query matched a code selector")
				}
			})
		}
	}
}

func TestSelectorMatchesDiagnostic(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		selector                 Selector
		ruleName, diagnosticCode string
		want                     bool
	}{
		{Selector{RuleName: "expression"}, "expression", "code-a", true},
		{Selector{RuleName: "expression"}, "expression", "", true},
		{Selector{RuleName: "expression", DiagnosticCode: "code-a"}, "expression", "code-a", true},
		{Selector{RuleName: "expression", DiagnosticCode: "code-a"}, "expression", "code-b", false},
		{Selector{RuleName: "expression", DiagnosticCode: "code-a"}, "expression", "", false},
		{Selector{RuleName: "expression", DiagnosticCode: "code-a"}, "shellcheck", "code-a", false},
	} {
		if got := tc.selector.MatchesDiagnostic(rule.Names{}, tc.ruleName, tc.diagnosticCode); got != tc.want {
			t.Errorf("%+v.MatchesDiagnostic(%q, %q) = %v, want %v", tc.selector, tc.ruleName, tc.diagnosticCode, got, tc.want)
		}
	}
}

func TestSelectorsForPluginRuleNamesWithSlashes(t *testing.T) {
	t.Parallel()
	allowed := []string{"expression", "custom", "custom/check"}
	for _, tc := range []struct {
		declaration string
		want        Selector
	}{
		{"ignore[custom/check]", Selector{RuleName: "custom/check"}},
		{"ignore[custom/check/CODE]", Selector{RuleName: "custom/check", DiagnosticCode: "CODE"}},
		{"ignore[custom/CODE]", Selector{RuleName: "custom", DiagnosticCode: "CODE"}},
		{"actionlint:ignore custom/check -- reviewed", Selector{RuleName: "custom/check"}},
		{"ignore custom/check", Selector{RuleName: "custom/check"}},
		{"ignore custom/check/CODE", Selector{RuleName: "custom/check", DiagnosticCode: "CODE"}},
	} {
		directives, findings := ParseInlineSuppressions([]byte("run: echo ok # "+tc.declaration+"\n"), allowed, rule.Names{})
		if len(findings) != 0 || len(directives) != 1 || !slices.Equal(directives[0].Selectors, []Selector{tc.want}) {
			t.Errorf("%s: directives=%+v findings=%+v, want %+v", tc.declaration, directives, findings, tc.want)
		}
	}
	_, findings := ParseInlineSuppressions([]byte("run: echo ok # ignore[custom/check/]\n"), allowed, rule.Names{})
	const want = `inline suppression selector "custom/check/" needs a diagnostic code after "/", as in "custom/check/CODE"`
	if len(findings) != 1 || findings[0].Message != want {
		t.Fatalf("findings=%+v, want %q", findings, want)
	}
}

func TestRuleAndDiagnosticCodeSelectorErrors(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ declaration, message string }{
		{"ignore[expression/]", `inline suppression selector "expression/" needs a diagnostic code after "/", as in "expression/CODE"`},
		{"actionlint:ignore expression/", `inline suppression selector "expression/" needs a diagnostic code after "/", as in "expression/CODE"`},
		{"ignore[]", `unknown inline suppression rule "". Run actionlint rules to list available rules.`},
	} {
		_, findings := ParseInlineSuppressions([]byte("run: echo ok # "+tc.declaration+"\n"), []string{"expression", "shellcheck"}, rule.Names{})
		if len(findings) != 1 || findings[0].Message != tc.message {
			t.Errorf("%s: findings=%+v, want %q", tc.declaration, findings, tc.message)
		}
	}
	if directives, findings := ParseInlineSuppressions([]byte("run: echo ok # ignore expresion/code-a\n"), []string{"expression"}, rule.Names{}); len(directives) != 0 || len(findings) != 0 {
		t.Fatalf("bare prose with an unknown rule became a directive: %+v, %+v", directives, findings)
	}
}

func TestSelectorEqualToTheWholeDiagnosticCodeSelectsIt(t *testing.T) {
	t.Parallel()
	directives, findings := ParseInlineSuppressions([]byte("run: echo ok # ignore[grant/license-policy]\n"), []string{"grant", "expression"}, rule.Names{})
	if len(findings) != 0 || len(directives) != 1 || !slices.Equal(directives[0].Selectors, []Selector{{RuleName: "grant", DiagnosticCode: "license-policy"}}) {
		t.Fatalf("directives=%+v findings=%+v", directives, findings)
	}
	selector := directives[0].Selectors[0]
	line := sourcetext.LineRange{First: 1, Last: 1}
	evaluation, _ := Evaluate(directives, func(name string) Decision {
		return Decision{Suppress: name != "expression", Report: name == "expression"}
	}, rule.Names{})
	for _, tc := range []struct {
		ruleName, diagnosticCode string
		matches, suppressed      bool
	}{
		{"grant", "license-policy", true, true},
		{"grant", "grant/license-policy", true, true},
		{"another-rule", "grant/license-policy", true, true},
		{"expression", "grant/license-policy", true, false},
		{"grant", "other-code", false, false},
		{"another-rule", "license-policy", false, false},
	} {
		if got := selector.MatchesDiagnostic(rule.Names{}, tc.ruleName, tc.diagnosticCode); got != tc.matches {
			t.Errorf("%s %s: matches=%t, want %t", tc.ruleName, tc.diagnosticCode, got, tc.matches)
		}
		if got := evaluation.SuppressesDiagnostic(tc.ruleName, tc.diagnosticCode, line); got != tc.suppressed {
			t.Errorf("%s %s: suppressed=%t, want %t", tc.ruleName, tc.diagnosticCode, got, tc.suppressed)
		}
	}
}
