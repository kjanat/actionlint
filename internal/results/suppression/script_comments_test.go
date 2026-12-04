package suppression

import (
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/languages/byteoffset"
	"actionlint.kjanat.dev/v2/internal/languages/yaml/sourcemap"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"

	"github.com/google/go-cmp/cmp"
)

func compositeSteps(steps string) string {
	lines := strings.Split(steps, "\n")
	for i, line := range lines {
		if line != "" {
			lines[i] = "  " + line
		}
	}
	return "runs:\n  steps:\n" + strings.Join(lines, "\n")
}

func TestScriptSuppressionLines(t *testing.T) {
	t.Parallel()
	for _, shell := range []string{
		"node {0}",
		"deno run --allow-net {0}",
		"bun {0}",
		"tsx {0}",
		"ts-node {0}",
		"NODE.EXE {0}",
		`"C:\Program Files\nodejs\node.exe" {0}`,
		"actions-shell deno {0}",
		"/usr/local/bin/actions-shells.cmd bun {0}",
	} {
		for _, ending := range []string{"\n", "\r\n"} {
			t.Run(shell+ending, func(t *testing.T) {
				t.Parallel()
				source := strings.ReplaceAll(`runs:
  steps:
  - shell: '`+strings.ReplaceAll(shell, "'", "''")+`'
    run: |
      // actionlint:ignore-next-line expression -- reviewed
      import { input } from 'https://example.com/${{ github.sha }}/lib.ts';
      const ref = '${{ github.ref }}'; // ignore[expression, shellcheck/SC2086]
      console.log('${{ github.workflow }}');
`, "\n", ending)
				directives, findings := ParseInlineSuppressions([]byte(source), []string{"expression", "shellcheck"}, rule.Names{})
				if len(findings) != 0 {
					t.Fatalf("unexpected grammar diagnostics: %+v", findings)
				}
				want := []Directive{
					{Position: sourcetext.Position{Line: 5, Column: 7}, Lines: sourcetext.LineRange{First: 6, Last: 6}, Selectors: []Selector{{RuleName: "expression"}}, Reason: "reviewed"},
					{Position: sourcetext.Position{Line: 7, Column: 40}, Lines: sourcetext.LineRange{First: 7, Last: 7}, Selectors: []Selector{{RuleName: "expression"}, {RuleName: "shellcheck", DiagnosticCode: "SC2086"}}},
				}
				if diff := cmp.Diff(want, directives); diff != "" {
					t.Fatal(diff)
				}
				result, _ := Evaluate(directives, nil, rule.Names{})
				if result.Suppresses("expression", sourcetext.LineRange{First: 8, Last: 8}) || result.Suppresses("expression", sourcetext.LineRange{First: 4, Last: 4}) {
					t.Fatalf("directives cover lines outside their script lines: %+v", directives)
				}
				line := sourcetext.LineRange{First: 7, Last: 7}
				if !result.SuppressesDiagnostic("shellcheck", "SC2086", line) || result.SuppressesDiagnostic("shellcheck", "SC2016", line) {
					t.Fatalf("code selector must cover only SC2086 on its script line: %+v", directives)
				}
			})
		}
	}
}

func TestScriptSuppressionStepLocations(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source string
		directives   int
	}{
		{"workflow default", "defaults:\n  run:\n    shell: node {0}\njobs:\n  test:\n    steps:\n      - run: |\n          f() // ignore expression\n", 1},
		{"job default", "jobs:\n  test:\n    defaults:\n      run:\n        shell: deno run {0}\n    steps:\n      - run: |\n          f() // ignore expression\n", 1},
		{"step overrides default", "defaults:\n  run:\n    shell: node {0}\njobs:\n  test:\n    steps:\n      - shell: bash\n        run: |\n          // ignore-next-line expression\n          echo ok\n", 0},
		{"job overrides workflow", "defaults:\n  run:\n    shell: bash\njobs:\n  test:\n    defaults: {run: {shell: 'bun {0}'}}\n    steps:\n      - run: |\n          f() // ignore expression\n", 1},
		{"implicit bash", "jobs:\n  test:\n    steps:\n      - run: |\n          // ignore-next-line expression\n          echo ok\n", 0},
		{"parallel steps", "jobs:\n  test:\n    steps:\n      - parallel:\n          - shell: node {0}\n            run: f() // ignore expression\n", 1},
		{"shell alias", "jobs:\n  test:\n    steps:\n      - shell: &js node {0}\n        run: f()\n      - shell: *js\n        run: f() // ignore expression\n", 1},
		{"defaults alias", "x: &defaults {run: {shell: 'node {0}'}}\njobs:\n  test:\n    defaults: *defaults\n    steps:\n      - run: f() // ignore expression\n", 1},
		{"step alias", "jobs:\n  test:\n    steps:\n      - &step\n        shell: node {0}\n        run: f() // ignore expression\n      - *step\n", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			directives, findings := ParseInlineSuppressions([]byte(tc.source), []string{"expression"}, rule.Names{})
			if len(directives) != tc.directives || len(directives)+len(findings) != 1 {
				t.Fatalf("want %d directives and one comment in total: %+v, %+v", tc.directives, directives, findings)
			}
		})
	}
	for _, source := range []string{
		"env:\n  run: '// actionlint:ignore-next-line expression'\njobs:\n  test:\n    env:\n      run: '// actionlint:ignore-next-line expression'\n    steps: []\n",
		"jobs:\n  test:\n    steps:\n      - uses: owner/action@v1\n        with:\n          run: |\n            // actionlint:ignore-next-line expression\n            x\n",
		"- shell: node {0}\n  run: f() // ignore expression\n",
		"run: f() // ignore expression\nshell: node {0}\n",
		"jobs: [{steps: [{shell: 'node {0}', run: 'f() // ignore expression'}]}]\n",
		"runs:\n  steps:\n    run: f() // ignore expression\n",
	} {
		if directives, findings := ParseInlineSuppressions([]byte(source), []string{"expression"}, rule.Names{}); len(directives) != 0 || len(findings) != 0 {
			t.Fatalf("non-step run value %q became a directive: %+v, %+v", source, directives, findings)
		}
	}
}

func TestScriptSuppressionLexer(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, script string
		directive    bool
	}{
		{"single-quoted string", "const a = '// actionlint:ignore expression';", false},
		{"double-quoted string", `const a = "x\" // actionlint:ignore expression";`, false},
		{"template literal", "const a = `\n  // actionlint:ignore expression\n`;", false},
		{"template expression text", "const a = `${ {b: 1}.b } // actionlint:ignore expression`;", false},
		{"nested template", "const a = `${ `${b}` } // actionlint:ignore expression`;", false},
		{"template expression", "const a = `${'`'}`; // actionlint:ignore expression", true},
		{"actions expression in template", "const a = `${{ github.sha }} // actionlint:ignore expression`;", false},
		{"actions expression", "const a = ${{ '// actionlint:ignore expression' }};", false},
		{"block comment body", "/* note\n// actionlint:ignore expression\n*/", false},
		{"regex quote", "const a = /'[/]/; // actionlint:ignore expression", true},
		{"regex after keyword", "function f() { return /'x/; } // actionlint:ignore expression", true},
		{"regex after typeof", "if (typeof /'/ === 'object') f(); // actionlint:ignore expression", true},
		{"regex after control-flow parenthesis", "if (ok) /'/.test(x); // actionlint:ignore expression", true},
		{"regex after nested control-flow parenthesis", "while (f(x)) /'/.test(x); // actionlint:ignore expression", true},
		{"division after call parenthesis", "const a = f(x) / 2; const b = '/'; // actionlint:ignore expression", true},
		{"unbalanced parenthesis", ")\nf(); // actionlint:ignore expression", true},
		{"division", "const a = b / c; // actionlint:ignore expression", true},
		{"division after actions expression", "const n = ${{ github.run_number }} / 2; const s = 'a/ // actionlint:ignore expression';", false},
		{"division after postfix increment", "const h = i++ / 2; const s = 'a/ // actionlint:ignore expression';", false},
		{"division after postfix decrement", "const h = i-- / 2; const s = 'a/ // actionlint:ignore expression';", false},
		{"division after keyword property", "const h = obj.return / 2; const s = 'a/ // actionlint:ignore expression';", false},
		{"division after optional keyword property", "const h = obj?.in / 2; const s = 'a/ // actionlint:ignore expression';", false},
		{"division after object literal", "const a = {b: 1} / 2; const s = 'a/ // actionlint:ignore expression';", false},
		{"division after returned object literal", "return {b: 1} / 2; const s = 'a/ // actionlint:ignore expression';", false},
		{"regex after function body", "function g() {}\n/'/.test(x); // actionlint:ignore expression", true},
		{"regex after block", "if (ok) { f(); } /'/.test(x); // actionlint:ignore expression", true},
		{"regex after arrow body", "const f = () => {}\n/'/.test(x); // actionlint:ignore expression", true},
		{"regex after unbalanced brace", "}\n/'/.test(x); // actionlint:ignore expression", true},
		{"division after function expression", "const r = function () {} / 2; const s = 'a/ // actionlint:ignore expression';", false},
		{"division after named function expression argument", "x(function f(a = {}) {} / 2); const s = 'a/ // actionlint:ignore expression';", false},
		{"division after class expression", "const r = class extends B {} / 2; const s = 'a/ // actionlint:ignore expression';", false},
		{"regex after class declaration", "class A {}\n/'/.test(x); // actionlint:ignore expression", true},
		{"regex after case block", "switch (x) { case 1: {} /'/.test(x); } // actionlint:ignore expression", true},
		{"regex after default block", "switch (x) { default: {} /'/.test(x); } // actionlint:ignore expression", true},
		{"regex after labeled block", "outer: {} /'/.test(x); // actionlint:ignore expression", true},
		{"division after ternary object", "const a = x ? {b: 1} : {c: 2} / 2; const s = 'a/ // actionlint:ignore expression';", false},
		{"division after object property object", "const a = {b: {c: 1} / 2}; const s = 'a/ // actionlint:ignore expression';", false},
		{"division after nullish object", "const a = x ?? {b: 1} / 2; const s = 'a/ // actionlint:ignore expression';", false},
		{"division after spread object", "const a = [...{b: 1} / 2]; const s = 'a/ // actionlint:ignore expression';", false},
		{"regex after try and finally blocks", "try {} finally {} /'/.test(x); // actionlint:ignore expression", true},
		{"regex after method body", "const o = {m() {}, n: /'/}; // actionlint:ignore expression", true},
		{"division after keyword-like name", "const a = returned / c; const d = '/'; // actionlint:ignore expression", true},
		{"url string", "import x from 'https://example.com/a.ts'; // actionlint:ignore expression", true},
		{"prose", "f(); // ignore the result", false},
		{"unterminated actions expression", "const a = ${{ github.sha // actionlint:ignore expression", false},
		{"unterminated string", "const a = 'x\nf(); // actionlint:ignore expression", true},
		{"escaped backtick", "const a = `\\` // actionlint:ignore expression`;", false},
		{"escaped regex slash", "const a = /\\/'/; // actionlint:ignore expression", true},
		{"unterminated regex", "const a = /'\nf(); // actionlint:ignore expression", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := compositeSteps("- shell: node {0}\n  run: |\n    " + strings.ReplaceAll(tc.script, "\n", "\n    ") + "\n")
			directives, findings := ParseInlineSuppressions([]byte(source), []string{"expression"}, rule.Names{})
			if len(findings) != 0 || (len(directives) == 1) != tc.directive || len(directives) > 1 {
				t.Fatalf("script %q: directives=%+v findings=%+v", tc.script, directives, findings)
			}
		})
	}
}

func TestScriptSuppressionLexerEndOfScript(t *testing.T) {
	t.Parallel()
	for _, tail := range []string{"'x", "'x\\", "`x", "`${ {", "/x", "${{ x"} {
		script := "f(); // a\n" + tail
		if comments := javaScriptComments(script); len(comments) != 1 || comments[0].offset != 5 || comments[0].text != "a" {
			t.Fatalf("script %q: %+v", script, comments)
		}
	}
	if comments := javaScriptComments("f(); /* actionlint:ignore expression"); len(comments) != 1 || !comments[0].block || comments[0].text != "actionlint:ignore expression" {
		t.Fatalf("unterminated block comment: %+v", comments)
	}
}

func TestScriptSuppressionProblems(t *testing.T) {
	t.Parallel()
	const endsLine = `a "//" suppression comment must end its YAML line. write the script as a block scalar such as "run: |"`
	for _, tc := range []struct {
		name, shell, script, message string
		pos                          sourcetext.Position
	}{
		{"block comment", "node {0}", "/* actionlint:ignore expression */ f();", `use a "//" line comment for a suppression inside a script`, sourcetext.Position{Line: 5, Column: 7}},
		{"hash marker", "node {0}", "// # actionlint:ignore-next-line expression\nf();", `remove "#" from the "//" suppression comment`, sourcetext.Position{Line: 5, Column: 7}},
		{"shell script", "bash", "echo start\n  // actionlint:ignore-next-line expression\necho ok", `actionlint reads "//" suppression comments only in scripts that run with node, deno, bun, tsx or ts-node. put a "#" directive on the "run" line to cover the whole script`, sourcetext.Position{Line: 6, Column: 9}},
		{"last line", "node {0}", "f();\n// actionlint:ignore-next-line expression\n", `"actionlint:ignore-next-line" must be immediately followed by a script line`, sourcetext.Position{Line: 6, Column: 7}},
		{"blank line", "node {0}", "// actionlint-ignore-next-line expression\n\nf();", `"actionlint-ignore-next-line" must be immediately followed by a script line`, sourcetext.Position{Line: 5, Column: 7}},
		{"tab separator", "node {0}", "f();\n// ignore-next-line\texpression", `"ignore-next-line" must be immediately followed by a script line`, sourcetext.Position{Line: 6, Column: 7}},
		{"standalone same line", "node {0}", "// actionlint:ignore expression\nf();", `use "ignore-next-line", "actionlint-ignore-next-line" or "actionlint:ignore-next-line" in a comment before the declaration`, sourcetext.Position{Line: 5, Column: 7}},
		{"trailing next line", "node {0}", "f(); // actionlint:ignore-next-line expression\nf();", `"actionlint:ignore-next-line" must be on its own line immediately before the declaration`, sourcetext.Position{Line: 5, Column: 12}},
		{"unknown rule", "node {0}", "f(); // actionlint:ignore expresion", `unknown inline suppression rule "expresion". Did you mean "expression"? Run actionlint rules to list available rules.`, sourcetext.Position{Line: 5, Column: 12}},
		{"empty diagnostic code", "node {0}", "f(); // ignore expression/", `inline suppression selector "expression/" needs a diagnostic code after "/", as in "expression/CODE"`, sourcetext.Position{Line: 5, Column: 12}},
		{"text after bracket", "node {0}", "f(); //  ignore[expression] reviewed", `unexpected text "reviewed" after the closing bracket. Put a reason after " -- ", as in "ignore[expression] -- reviewed"`, sourcetext.Position{Line: 5, Column: 35}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := compositeSteps("- shell: " + tc.shell + "\n  run: |\n    " + strings.ReplaceAll(tc.script, "\n", "\n    ") + "\n")
			directives, findings := ParseInlineSuppressions([]byte(source), []string{"expression"}, rule.Names{})
			if len(directives) != 0 || len(findings) != 1 || findings[0].Rule != "inline-suppression" || findings[0].Message != tc.message || findings[0].Start != tc.pos {
				t.Fatalf("want %q at %v: directives=%+v findings=%+v", tc.message, tc.pos, directives, findings)
			}
		})
	}
	for _, tc := range []struct{ run, message string }{
		{"|-\n    f();\n    // ignore-next-line expression", `"ignore-next-line" must be immediately followed by a script line`},
		{"// ignore-next-line expression", `"ignore-next-line" must be immediately followed by a script line`},
		{"\"f(); // ignore expression\"", endsLine},
		{"'f(); // ignore expression'", endsLine},
		{"f(); // ignore expression # note", endsLine},
		{">\n    f(); // ignore expression\n    g();", endsLine},
	} {
		source := compositeSteps("- shell: node {0}\n  run: " + tc.run + "\n")
		directives, findings := ParseInlineSuppressions([]byte(source), []string{"expression"}, rule.Names{})
		if len(directives) != 0 || len(findings) != 1 || findings[0].Message != tc.message {
			t.Fatalf("run %q: want %q: %+v, %+v", tc.run, tc.message, directives, findings)
		}
	}
	if directives, findings := ParseInlineSuppressions([]byte(compositeSteps("- shell: node {0}\n  run: f(); // ignore expression\n")), []string{"expression"}, rule.Names{}); len(directives) != 1 || len(findings) != 0 {
		t.Fatalf("plain scalar ending its line: %+v, %+v", directives, findings)
	}
	for _, script := range []string{"// ignore the next line\necho ok", "echo ok // actionlint:ignore expression", "# actionlint:ignore-next-line expression\necho ok"} {
		source := compositeSteps("- shell: bash\n  run: |\n    " + strings.ReplaceAll(script, "\n", "\n    ") + "\n")
		if directives, findings := ParseInlineSuppressions([]byte(source), []string{"expression"}, rule.Names{}); len(directives) != 0 || len(findings) != 0 {
			t.Fatalf("shell text %q became a directive: %+v, %+v", script, directives, findings)
		}
	}
}

func TestScriptSuppressionFoldedScalar(t *testing.T) {
	t.Parallel()
	source := compositeSteps("- shell: node {0}\n  run: >\n    f(\n    a); // ignore expression\n\n    // ignore-next-line expression\n\n    g(\n    b);\n  name: next\n")
	directives, findings := ParseInlineSuppressions([]byte(source), []string{"expression"}, rule.Names{})
	if len(findings) != 0 {
		t.Fatal(findings)
	}
	want := []sourcetext.LineRange{{First: 5, Last: 6}, {First: 9, Last: 11}}
	if len(directives) != len(want) {
		t.Fatalf("directives=%+v", directives)
	}
	for i, directive := range directives {
		if directive.Lines != want[i] {
			t.Fatalf("directive %d covers %+v, want %+v", i, directive.Lines, want[i])
		}
	}
}

func TestScriptSuppressionUnmappedPositions(t *testing.T) {
	t.Parallel()
	lines := []string{"", "", "", "", "      f(); // ignore expression"}
	source := definition.NewScriptSource("f(); // ignore expression")
	if comments := scriptSuppressionComments(source, true, lines); len(comments) != 0 {
		t.Fatalf("comment without a source position: %+v", comments)
	}
	source.Spans = []sourcemap.Span{{Start: 3, End: len(source.Value), Document: sourcetext.Position{Line: 5, Column: 10}}}
	comments := scriptSuppressionComments(source, true, lines)
	if len(comments) != 1 || comments[0].pos.Line != 5 || comments[0].startLine != 0 || comments[0].endLine != 0 || comments[0].problem != "" {
		t.Fatalf("want the comment line without a script line range: %+v", comments)
	}
	directive, err := parseInlineSuppression(comments[0], []string{"expression"}, rule.Names{})
	if err != nil || directive.Lines != (sourcetext.LineRange{First: 5, Last: 5}) {
		t.Fatalf("directive=%+v err=%+v", directive, err)
	}
	source.Spans = []sourcemap.Span{{Start: 3, End: 10, Document: sourcetext.Position{Line: 5, Column: 10}}}
	if comments := scriptSuppressionComments(source, true, lines); len(comments) != 1 || !strings.HasPrefix(comments[0].problem, `a "//" suppression comment must end its YAML line`) {
		t.Fatalf("comment without a mapped end: %+v", comments)
	}
}

func TestScriptSuppressionEdits(t *testing.T) {
	t.Parallel()
	allowed := []string{"expression", "shellcheck"}
	const header = "- shell: node {0}\n  run: |\n"
	apply := func(t *testing.T, content []byte, start, end sourcetext.Position, replacement string) string {
		t.Helper()
		first, last, err := byteoffset.Range(content, sourcetext.YAML, start, end)
		if err != nil {
			t.Fatal(err)
		}
		return string(content[:first]) + replacement + string(content[last:])
	}
	for _, tc := range []struct {
		name, script, want string
		remove             []string
	}{
		{"trailing", "    f(); // actionlint:ignore expression\n", "    f();\n", []string{"expression"}},
		{"partial", "    f(); // ignore[expression, shellcheck] -- reviewed\n", "    f(); // ignore[shellcheck] -- reviewed\n", []string{"expression"}},
		{"partial spelled", "    f(); // actionlint:ignore expression,shellcheck\n", "    f(); // actionlint:ignore shellcheck\n", []string{"expression"}},
		{"next line", "    // actionlint-ignore-next-line expression\n    f();\n", "    f();\n", []string{"expression"}},
		{"do not activate preceding directive", "    // ignore-next-line expression\n    // ignore-next-line shellcheck\n    f();\n", "    // ignore-next-line expression\n\n    f();\n", []string{"shellcheck"}},
	} {
		for _, ending := range []string{"\n", "\r\n"} {
			t.Run("remove/"+tc.name+ending, func(t *testing.T) {
				t.Parallel()
				content := []byte(strings.ReplaceAll(compositeSteps(header+tc.script), "\n", ending))
				directives, invalid := ParseInlineSuppressions(content, allowed, rule.Names{})
				if len(invalid) != 0 || len(directives) == 0 {
					t.Fatalf("invalid fixture: %+v %+v", directives, invalid)
				}
				edit, ok := Remove(content, directives[len(directives)-1].Position, tc.remove, allowed, rule.Names{})
				if !ok {
					t.Fatal("no removal edit")
				}
				if got, want := apply(t, content, edit.Start, edit.End, edit.Replacement), strings.ReplaceAll(compositeSteps(header+tc.want), "\n", ending); got != want {
					t.Fatalf("got %q, want %q", got, want)
				}
			})
		}
	}
	for _, tc := range []struct {
		name, script, want string
		line               int
	}{
		{"same line", "    f(); // ignore shellcheck\n", "    f(); // ignore[shellcheck, expression]\n", 5},
		{"next line", "    // actionlint-ignore-next-line shellcheck -- reviewed\n    f();\n", "    // actionlint-ignore-next-line shellcheck, expression -- reviewed\n    f();\n", 6},
	} {
		for _, ending := range []string{"\n", "\r\n"} {
			t.Run("edit/"+tc.name+ending, func(t *testing.T) {
				t.Parallel()
				content := []byte(strings.ReplaceAll(compositeSteps(header+tc.script), "\n", ending))
				edit, ok := Edit(content, tc.line, "expression", allowed, rule.Names{})
				if !ok {
					t.Fatal("no suppression edit")
				}
				if got, want := apply(t, content, edit.Start, edit.End, edit.Replacement), strings.ReplaceAll(compositeSteps(header+tc.want), "\n", ending); got != want {
					t.Fatalf("got %q, want %q", got, want)
				}
			})
		}
	}
}
