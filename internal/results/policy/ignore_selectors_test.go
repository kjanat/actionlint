package policy

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/configuration/rulebinding"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/results/finding"
)

func TestIgnoreSelectors(t *testing.T) {
	t.Parallel()
	rules, err := configuration.NewRuleSet([]rule.Declaration{{Name: "shellcheck", Category: "correctness", Maturity: "stable", Recommended: true, Aliases: []rule.Alias{{Name: "old-shellcheck"}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		selector, name, code string
		ignored              bool
	}{
		{"shellcheck", "shellcheck", "SC2086", true},
		{"old-shellcheck", "shellcheck", "SC2086", true},
		{"SC2086", "shellcheck", "SC2086", true},
		{"SC2086", "another-plugin", "SC2086", true},
		{"shellcheck/SC2086", "shellcheck", "SC2086", true},
		{"old-shellcheck/SC2086", "shellcheck", "SC2086", true},
		{"shellcheck/SC2086", "another-plugin", "SC2086", false},
		{"shellcheck/SC2086", "shellcheck", "SC2016", false},
		{"vendor/check", "another-plugin", "vendor/check", true},
		{"shellcheck/vendor/check", "shellcheck", "vendor/check", true},
		{"vendor/check", "vendor/check", "", true},
		{"vendor/check/detail", "vendor/check", "detail", true},
		{"vendor/check/detail", "vendor/check", "other", false},
		{"vendor/check/detail", "vendor", "check/detail", true},
		{"vendor/check/detail", "vendor/check", "vendor/check/detail", true},
		{"SC208", "shellcheck", "SC2086", false},
		{"SC2086", "shellcheck", "", false},
		{"shell.*", "shellcheck", "SC2086", false},
	} {
		t.Run(tc.selector+"/"+tc.name+"/"+tc.code, func(t *testing.T) {
			t.Parallel()
			selectors, err := CompileIgnoreSelectors([]string{tc.selector, tc.selector})
			if err != nil {
				t.Fatal(err)
			}
			registry := rulebinding.NewRegistry(rules)
			scope := registry.Prepare(nil, nil, nil)
			input := []*finding.Finding{{Rule: tc.name, Code: tc.code, Message: "some message"}}
			input[0].Binding = scope.Rule(tc.name).ID()
			published, err := Publish([]Batch{{Processor: Processor{RuleSet: rules}, Policy: DocumentInputs{Path: "workflow.yml", IgnoreSelectors: selectors, Scope: scope, Bindings: registry.Seal()}, Findings: input}}, nil)
			findings := published.Findings[0]
			if err != nil || (len(findings) == 0) != tc.ignored {
				t.Fatalf("findings=%+v err=%v, want ignored=%t", findings, err, tc.ignored)
			}
		})
	}
}

func TestInvalidIgnoreSelectors(t *testing.T) {
	t.Parallel()
	for _, value := range []string{"", " ", "a b", "a,b", "/code", "rule/"} {
		if _, err := CompileIgnoreSelectors([]string{value}); err == nil {
			t.Errorf("accepted invalid selector %q", value)
		}
	}
}

func TestActionIgnoreSelectorsNameTheSplit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ value, detail string }{
		{"action", `use the rule IDs listed at`},
		{"action/missing-file", `diagnostic code "missing-file" belongs to rule "missing-file"; see`},
	} {
		want := `invalid --ignore selector "` + tc.value + `": rule "action" was split into one rule ID per action check; ` + tc.detail + ` https://github.com/kjanat/actionlint/blob/master/docs/config-migration.md#action-rule-split`
		if _, err := CompileIgnoreSelectors([]string{"missing-file", tc.value}); err == nil || err.Error() != want {
			t.Errorf("got %v, want %q", err, want)
		}
	}
	if _, err := CompileIgnoreSelectors([]string{"action-branding/invalid-branding-icon", "actions"}); err != nil {
		t.Fatal(err)
	}
}
