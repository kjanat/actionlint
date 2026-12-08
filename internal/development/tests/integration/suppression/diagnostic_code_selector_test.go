package suppression_test

import (
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
)

func TestInlineSuppressionSelectsARuleADiagnosticCodeOrBoth(t *testing.T) {
	t.Parallel()
	const disallowSuppressions = "policy: {disallow-suppressions: true}"
	for _, tc := range []struct {
		name, comment, config string
		rules                 []string
		message               string
	}{
		{name: "rule", comment: "# ignore[syntax-check]"},
		{name: "diagnostic code", comment: "# ignore[missing-key]"},
		{name: "diagnostic code with prefixed directive", comment: "# actionlint:ignore missing-key -- reviewed"},
		{name: "rule and diagnostic code", comment: "# ignore[syntax-check/missing-key]"},
		{name: "another rule and the diagnostic code", comment: "# ignore[shellcheck/missing-key]", rules: []string{"syntax-check"}},
		{name: "rule and another diagnostic code", comment: "# ignore[syntax-check/unknown-key]", rules: []string{"syntax-check"}},
		{name: "name of no rule and no diagnostic code", comment: "# ignore[sytax-check]", rules: []string{"inline-suppression", "syntax-check"}, message: `unknown inline suppression rule "sytax-check". Did you mean "syntax-check"? Run actionlint rules to list available rules.`},
		{name: "unknown rule and the diagnostic code", comment: "# ignore[sytax-check/missing-key]", rules: []string{"inline-suppression", "syntax-check"}, message: `unknown inline suppression rule "sytax-check". Did you mean "syntax-check"? Run actionlint rules to list available rules.`},
		{name: "diagnostic code beside a name of no rule", comment: "# ignore[missing-key, sytax-check]", rules: []string{"inline-suppression", "syntax-check"}, message: `unknown inline suppression rule "sytax-check". Did you mean "syntax-check"? Run actionlint rules to list available rules.`},
		{name: "plain ignore with the diagnostic code", comment: "# ignore missing-key"},
		{name: "plain ignore with the diagnostic code and a reason", comment: "# ignore missing-key -- reviewed"},
		{name: "plain ignore with a misspelled diagnostic code is prose", comment: "# ignore mising-key", rules: []string{"syntax-check"}},
		{name: "plain ignore with the diagnostic code inside a sentence is prose", comment: "# ignore missing-key for now", rules: []string{"syntax-check"}},
		{name: "plain ignore sentence is prose", comment: "# ignore this for now", rules: []string{"syntax-check"}},
		{name: "diagnostic code under a policy that forbids suppressions", comment: "# ignore[missing-key]", config: disallowSuppressions, rules: []string{"forbidden-suppression", "syntax-check"}, message: "inline suppression of missing-key is disallowed by policy.forbidden-suppression"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := "on: push\npermissions: {}\njobs:\n  test: " + tc.comment + "\n    steps:\n      - run: echo hi\n"
			diagnostics := testutil.WorkflowDiagnostics(t, source, tc.config)
			var rules, messages []string
			for _, diagnostic := range diagnostics {
				rules = append(rules, diagnostic.Rule)
				messages = append(messages, diagnostic.Message)
			}
			slices.Sort(rules)
			if !slices.Equal(rules, tc.rules) {
				t.Fatalf("rules=%v, want %v; messages=%s", rules, tc.rules, strings.Join(messages, " | "))
			}
			if tc.message != "" && !slices.Contains(messages, tc.message) {
				t.Fatalf("messages=%s, want %q", strings.Join(messages, " | "), tc.message)
			}
		})
	}
}
