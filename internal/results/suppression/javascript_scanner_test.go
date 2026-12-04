package suppression

import (
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/rule"
)

type scriptDirectiveOutcome uint8

const (
	directiveIgnored scriptDirectiveOutcome = iota
	directiveAccepted
	directiveAmbiguous
)

const ambiguousDirectiveMessage = `the directive position is ambiguous. an earlier "/" can start a regular expression or divide. put the directive on its own line as "// actionlint:ignore-next-line RULE", outside strings, templates and comments`

func scriptDirectiveOutcomeOf(t *testing.T, script string) scriptDirectiveOutcome {
	t.Helper()
	source := compositeSteps("- shell: node {0}\n  run: |\n    " + strings.ReplaceAll(script, "\n", "\n    ") + "\n")
	directives, findings := ParseInlineSuppressions([]byte(source), []string{"expression"}, rule.Names{})
	switch {
	case len(directives) == 0 && len(findings) == 0:
		return directiveIgnored
	case len(directives) == 1 && len(findings) == 0:
		return directiveAccepted
	case len(directives) == 0 && len(findings) == 1 && findings[0].Message == ambiguousDirectiveMessage:
		return directiveAmbiguous
	}
	t.Fatalf("script %q: directives=%+v findings=%+v", script, directives, findings)
	return directiveIgnored
}

func TestScriptSuppressionLexer(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, script string
		want         scriptDirectiveOutcome
	}{
		{"single-quoted string", "const a = '// actionlint:ignore expression';", directiveIgnored},
		{"double-quoted string", `const a = "x\" // actionlint:ignore expression";`, directiveIgnored},
		{"template literal", "const a = `\n  // actionlint:ignore expression\n`;", directiveIgnored},
		{"template expression text", "const a = `${ {b: 1}.b } // actionlint:ignore expression`;", directiveIgnored},
		{"nested template", "const a = `${ `${b}` } // actionlint:ignore expression`;", directiveIgnored},
		{"template expression", "const a = `${'`'}`; // actionlint:ignore expression", directiveAccepted},
		{"actions expression in template", "const a = `${{ github.sha }} // actionlint:ignore expression`;", directiveIgnored},
		{"actions expression", "const a = ${{ '// actionlint:ignore expression' }};", directiveIgnored},
		{"block comment body", "/* note\n// actionlint:ignore expression\n*/", directiveIgnored},
		{"regex quote", "const a = /'[/]/; // actionlint:ignore expression", directiveAccepted},
		{"regex after keyword", "function f() { return /'x/; } // actionlint:ignore expression", directiveAccepted},
		{"regex after typeof", "if (typeof /'/ === 'object') f(); // actionlint:ignore expression", directiveAccepted},
		{"regex after control-flow parenthesis", "if (ok) /'/.test(x); // actionlint:ignore expression", directiveAccepted},
		{"regex after nested control-flow parenthesis", "while (f(x)) /'/.test(x); // actionlint:ignore expression", directiveAccepted},
		{"division after call parenthesis", "const a = f(x) / 2; const b = '/'; // actionlint:ignore expression", directiveAccepted},
		{"unbalanced parenthesis", ")\nf(); // actionlint:ignore expression", directiveAccepted},
		{"division", "const a = b / c; // actionlint:ignore expression", directiveAccepted},
		{"division after actions expression", "const n = ${{ github.run_number }} / 2; const s = 'a/ // actionlint:ignore expression';", directiveAmbiguous},
		{"division after postfix increment", "const h = i++ / 2; const s = 'a/ // actionlint:ignore expression';", directiveIgnored},
		{"division after postfix decrement", "const h = i-- / 2; const s = 'a/ // actionlint:ignore expression';", directiveIgnored},
		{"division after keyword property", "const h = obj.return / 2; const s = 'a/ // actionlint:ignore expression';", directiveIgnored},
		{"division after optional keyword property", "const h = obj?.in / 2; const s = 'a/ // actionlint:ignore expression';", directiveIgnored},
		{"division after private field", "const h = this.#count / 2; const s = 'a/ // actionlint:ignore expression';", directiveIgnored},
		{"division after await identifier", "const h = await / 2; const s = 'a/ // actionlint:ignore expression';", directiveAmbiguous},
		{"division after object literal", "const a = {b: 1} / 2; const s = 'a/ // actionlint:ignore expression';", directiveAmbiguous},
		{"division after returned object literal", "return {b: 1} / 2; const s = 'a/ // actionlint:ignore expression';", directiveAmbiguous},
		{"regex after function body", "function g() {}\n/'/.test(x); // actionlint:ignore expression", directiveAccepted},
		{"regex after block", "if (ok) { f(); } /'/.test(x); // actionlint:ignore expression", directiveAccepted},
		{"regex after arrow body", "const f = () => {}\n/'/.test(x); // actionlint:ignore expression", directiveAccepted},
		{"regex after unbalanced brace", "}\n/'/.test(x); // actionlint:ignore expression", directiveAmbiguous},
		{"division after function expression", "const r = function () {} / 2; const s = 'a/ // actionlint:ignore expression';", directiveAmbiguous},
		{"division after function expression argument", "x(function f(a = {}) {} / 2); const s = 'a/ // actionlint:ignore expression';", directiveIgnored},
		{"division after class expression", "const r = class extends B {} / 2; const s = 'a/ // actionlint:ignore expression';", directiveAmbiguous},
		{"regex after class declaration", "class A {}\n/'/.test(x); // actionlint:ignore expression", directiveAccepted},
		{"regex after case block", "switch (x) { case 1: {} /'/.test(x); } // actionlint:ignore expression", directiveAccepted},
		{"regex after default block", "switch (x) { default: {} /'/.test(x); } // actionlint:ignore expression", directiveAccepted},
		{"regex after labeled block", "outer: {} /'/.test(x); // actionlint:ignore expression", directiveAccepted},
		{"division after ternary object", "const a = x ? {b: 1} : {c: 2} / 2; const s = 'a/ // actionlint:ignore expression';", directiveAmbiguous},
		{"division after nested object", "const a = {b: {c: 1} / 2}; const s = 'a/ // actionlint:ignore expression';", directiveIgnored},
		{"division after nullish object", "const a = x ?? {b: 1} / 2; const s = 'a/ // actionlint:ignore expression';", directiveAmbiguous},
		{"division after spread object", "const a = [...{b: 1} / 2]; const s = 'a/ // actionlint:ignore expression';", directiveIgnored},
		{"regex after try and finally blocks", "try {} finally {} /'/.test(x); // actionlint:ignore expression", directiveAccepted},
		{"regex after method body", "const o = {m() {}, n: /'/}; // actionlint:ignore expression", directiveAccepted},
		{"division after keyword-like name", "const a = returned / c; const d = '/'; // actionlint:ignore expression", directiveAccepted},
		{"comment seen only by the division reading", "x = {} / 1 // actionlint:ignore expression /;\nx;", directiveAmbiguous},
		{"comment seen only by the regex reading", "x = {} / 1; const s = 'a/ // actionlint:ignore expression';\nx;", directiveAmbiguous},
		{"directive on its own line after an ambiguous slash", "x = {} / 2; y = b / 3;\n// actionlint:ignore-next-line expression\nf();", directiveAccepted},
		{"quoted actions call", "const k = '${{ hashFiles('**/package-lock.json') }}'; // actionlint:ignore expression", directiveAccepted},
		{"unterminated quoted actions expression", "const a = '${{ x\nf(); // actionlint:ignore expression", directiveAccepted},
		{"comment text in quoted actions literal", "const x = '${{ format('x // ignore[expression] -- {0}', y) }}';", directiveIgnored},
		{"closing braces in actions literal", "const value = ${{ toJSON(x) || '{\"a\":{}}' }}; // ignore[expression]", directiveAccepted},
		{"doubled quote in actions literal", "const a = '${{ format('it''s }}', x) }}'; // actionlint:ignore expression", directiveAccepted},
		{"unterminated actions literal", "const a = ${{ format('x // actionlint:ignore expression", directiveIgnored},
		{"function expression division before quoted slash", "const n = function() {} / 2; const s = '/'; console.log('${{ github.ref }}'); // ignore[expression]", directiveAccepted},
		{"JSX text", "const view = <div>// ignore[expression] -- x</div>;", directiveAmbiguous},
		{"less-than comparison", "if (a < b) f(); // actionlint:ignore expression", directiveAccepted},
		{"url string", "import x from 'https://example.com/a.ts'; // actionlint:ignore expression", directiveAccepted},
		{"prose", "f(); // ignore the result", directiveIgnored},
		{"unterminated actions expression", "const a = ${{ github.sha // actionlint:ignore expression", directiveIgnored},
		{"unterminated string", "const a = 'x\nf(); // actionlint:ignore expression", directiveAccepted},
		{"escaped backtick", "const a = `\\` // actionlint:ignore expression`;", directiveIgnored},
		{"escaped regex slash", "const a = /\\/'/; // actionlint:ignore expression", directiveAccepted},
		{"unterminated regex", "const a = /'\nf(); // actionlint:ignore expression", directiveAccepted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := scriptDirectiveOutcomeOf(t, tc.script); got != tc.want {
				t.Fatalf("script %q: outcome %d, want %d", tc.script, got, tc.want)
			}
		})
	}
}

func TestScriptSuppressionSlashReadings(t *testing.T) {
	t.Parallel()
	type expected struct{ divisionThenString, regexThenDirective, divisionThenDirective scriptDirectiveOutcome }
	for _, tc := range []struct {
		name, operand string
		want          expected
	}{
		{"identifier", "a", expected{directiveIgnored, directiveIgnored, directiveAccepted}},
		{"closing parenthesis", "f(x)", expected{directiveIgnored, directiveIgnored, directiveAccepted}},
		{"closing bracket", "a[0]", expected{directiveIgnored, directiveIgnored, directiveAccepted}},
		{"block", "if (x) {}", expected{directiveAmbiguous, directiveAccepted, directiveAmbiguous}},
		{"object literal", "x = {}", expected{directiveAmbiguous, directiveAccepted, directiveAmbiguous}},
		{"function expression", "x = function () {}", expected{directiveAmbiguous, directiveAccepted, directiveAmbiguous}},
		{"class expression", "x = class {}", expected{directiveAmbiguous, directiveAccepted, directiveAmbiguous}},
		{"keyword", "return", expected{directiveAccepted, directiveAccepted, directiveIgnored}},
		{"keyword as property", "o.return", expected{directiveIgnored, directiveIgnored, directiveAccepted}},
		{"postfix increment", "i++", expected{directiveIgnored, directiveIgnored, directiveAccepted}},
		{"actions expression", "${{ github.run_number }}", expected{directiveAmbiguous, directiveAccepted, directiveAmbiguous}},
	} {
		for _, pattern := range []struct {
			suffix string
			want   scriptDirectiveOutcome
		}{
			{" / 2; const s = 'a/ // actionlint:ignore expression -- x';", tc.want.divisionThenString},
			{" /'/.test(y); // actionlint:ignore expression", tc.want.regexThenDirective},
			{" / 2; // ignore[expression]", tc.want.divisionThenDirective},
		} {
			t.Run(tc.name+pattern.suffix, func(t *testing.T) {
				t.Parallel()
				if got := scriptDirectiveOutcomeOf(t, tc.operand+pattern.suffix); got != pattern.want {
					t.Fatalf("outcome %d, want %d", got, pattern.want)
				}
			})
		}
	}
}

func TestScriptSuppressionReadingLimit(t *testing.T) {
	t.Parallel()
	comments := scanJavaScriptComments("if (x) {} / 2; // a\n// b", 1)
	if len(comments) != 2 || !comments[0].ambiguous || !comments[1].ambiguous {
		t.Fatalf("comments after the reading limit must be ambiguous: %+v", comments)
	}
	if comments := javaScriptComments("if (x) {} / 2; // a\n// b"); len(comments) != 2 || !comments[0].ambiguous || comments[1].ambiguous {
		t.Fatalf("only the trailing comment depends on the slash reading: %+v", comments)
	}
}

func TestScriptSuppressionLexerEndOfScript(t *testing.T) {
	t.Parallel()
	for _, tail := range []string{"'x", "'x\\", "`x", "`${ {", "/x", "${{ x"} {
		script := "f(); // a\n" + tail
		if comments := javaScriptComments(script); len(comments) != 1 || comments[0].offset != 5 || comments[0].text != "a" || comments[0].ambiguous {
			t.Fatalf("script %q: %+v", script, comments)
		}
	}
	if comments := javaScriptComments("f(); /* actionlint:ignore expression"); len(comments) != 1 || !comments[0].block || comments[0].text != "actionlint:ignore expression" {
		t.Fatalf("unterminated block comment: %+v", comments)
	}
}
