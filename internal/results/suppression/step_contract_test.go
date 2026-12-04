package suppression

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/languages/byteoffset"
	"actionlint.kjanat.dev/v2/internal/model/rule"
)

func TestStepContractDirectivesAreNotInlineSuppressions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, source string }{
		{"parsed YAML", "steps:\n  - id: metadata\n    # actionlint: provides env.DEPLOY_ENV\n    # actionlint: outputs url: string, age: json<number>\n    run: python metadata.py # actionlint:outputs name\n"},
		{"recovered from malformed YAML", "steps: [\n  # actionlint: outputs url\n  run: echo ok # actionlint: provides env.A\n"},
		{"malformed contract", "steps:\n  - id: metadata\n    # actionlint: outputs\n    run: echo ok\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			directives, findings := ParseInlineSuppressions([]byte(tc.source), []string{"expression"}, rule.Names{})
			if len(directives) != 0 || len(findings) != 0 {
				t.Fatalf("directives=%+v findings=%+v, want none", directives, findings)
			}
		})
	}
}

func TestNextLineSuppressionBelowStepContractDirective(t *testing.T) {
	t.Parallel()
	source := "steps:\n  - id: metadata\n    # actionlint: outputs url\n    # ignore-next-line expression\n    run: echo ok\n"
	directives, findings := ParseInlineSuppressions([]byte(source), []string{"expression"}, rule.Names{})
	if len(findings) != 0 || len(directives) != 1 || directives[0].Lines != (sourcetext.LineRange{First: 5, Last: 5}) {
		t.Fatalf("directives=%+v findings=%+v, want one directive for line 5", directives, findings)
	}
	edit, ok := Remove([]byte(source), directives[0].Position, []string{"expression"}, []string{"expression"}, rule.Names{})
	if !ok {
		t.Fatal("no removal edit")
	}
	first, last, err := byteoffset.Range([]byte(source), sourcetext.YAML, edit.Start, edit.End)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := source[:first]+edit.Replacement+source[last:], "steps:\n  - id: metadata\n    # actionlint: outputs url\n    run: echo ok\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
