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
				source := strings.ReplaceAll(`steps:
  - shell: '`+strings.ReplaceAll(shell, "'", "''")+`'
    run: |
      // actionlint:ignore-next-line expression -- reviewed
      import { input } from 'https://example.com/${{ github.sha }}/lib.ts';
      const ref = '${{ github.ref }}'; // ignore[expression, shellcheck]
      console.log('${{ github.workflow }}');
`, "\n", ending)
				directives, findings := ParseInlineSuppressions([]byte(source), []string{"expression", "shellcheck"}, rule.Names{})
				if len(findings) != 0 {
					t.Fatalf("unexpected grammar diagnostics: %+v", findings)
				}
				want := []Directive{
					{Position: sourcetext.Position{Line: 4, Column: 7}, Lines: sourcetext.LineRange{First: 5, Last: 5}, Rules: []string{"expression"}, Reason: "reviewed"},
					{Position: sourcetext.Position{Line: 6, Column: 40}, Lines: sourcetext.LineRange{First: 6, Last: 6}, Rules: []string{"expression", "shellcheck"}},
				}
				if diff := cmp.Diff(want, directives); diff != "" {
					t.Fatal(diff)
				}
				result, _ := Evaluate(directives, nil, rule.Names{})
				if result.Suppresses("expression", sourcetext.LineRange{First: 7, Last: 7}) || result.Suppresses("expression", sourcetext.LineRange{First: 3, Last: 3}) {
					t.Fatalf("directives cover lines outside their script lines: %+v", directives)
				}
			})
		}
	}
}

func TestScriptSuppressionDefaultShell(t *testing.T) {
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			directives, findings := ParseInlineSuppressions([]byte(tc.source), []string{"expression"}, rule.Names{})
			if len(directives) != tc.directives || len(directives)+len(findings) != 1 {
				t.Fatalf("want %d directives and one comment in total: %+v, %+v", tc.directives, directives, findings)
			}
		})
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
		{"division", "const a = b / c; // actionlint:ignore expression", true},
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
			source := "- shell: node {0}\n  run: |\n    " + strings.ReplaceAll(tc.script, "\n", "\n    ") + "\n"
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
	for _, tc := range []struct {
		name, shell, script, message string
		pos                          sourcetext.Position
	}{
		{"block comment", "node {0}", "/* actionlint:ignore expression */ f();", `use a "//" line comment for a suppression inside a script`, sourcetext.Position{Line: 3, Column: 5}},
		{"hash marker", "node {0}", "// # actionlint:ignore-next-line expression\nf();", `remove "#" from the "//" suppression comment`, sourcetext.Position{Line: 3, Column: 5}},
		{"shell script", "bash", "echo start\n  // actionlint:ignore-next-line expression\necho ok", `actionlint reads "//" suppression comments only in scripts that run with node, deno, bun, tsx or ts-node. put a "#" directive on the "run" line to cover the whole script`, sourcetext.Position{Line: 4, Column: 7}},
		{"last line", "node {0}", "f();\n// actionlint:ignore-next-line expression\n", `"actionlint:ignore-next-line" must be immediately followed by a script line`, sourcetext.Position{Line: 4, Column: 5}},
		{"blank line", "node {0}", "// actionlint-ignore-next-line expression\n\nf();", `"actionlint-ignore-next-line" must be immediately followed by a script line`, sourcetext.Position{Line: 3, Column: 5}},
		{"tab separator", "node {0}", "f();\n// ignore-next-line\texpression", `"ignore-next-line" must be immediately followed by a script line`, sourcetext.Position{Line: 4, Column: 5}},
		{"standalone same line", "node {0}", "// actionlint:ignore expression\nf();", `use "ignore-next-line", "actionlint-ignore-next-line" or "actionlint:ignore-next-line" in a comment before the declaration`, sourcetext.Position{Line: 3, Column: 5}},
		{"trailing next line", "node {0}", "f(); // actionlint:ignore-next-line expression\nf();", `"actionlint:ignore-next-line" must be on its own line immediately before the declaration`, sourcetext.Position{Line: 3, Column: 10}},
		{"unknown rule", "node {0}", "f(); // actionlint:ignore expresion", `unknown inline suppression rule "expresion". Did you mean "expression"? Run actionlint rules to list available rules.`, sourcetext.Position{Line: 3, Column: 10}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := "- shell: " + tc.shell + "\n  run: |\n    " + strings.ReplaceAll(tc.script, "\n", "\n    ") + "\n"
			directives, findings := ParseInlineSuppressions([]byte(source), []string{"expression"}, rule.Names{})
			if len(directives) != 0 || len(findings) != 1 || findings[0].Rule != "inline-suppression" || findings[0].Message != tc.message || findings[0].Start != tc.pos {
				t.Fatalf("want %q at %v: directives=%+v findings=%+v", tc.message, tc.pos, directives, findings)
			}
		})
	}
	for _, run := range []string{"|-\n    f();\n    // ignore-next-line expression", "\"// ignore-next-line expression\""} {
		source := "- shell: node {0}\n  run: " + run + "\n"
		directives, findings := ParseInlineSuppressions([]byte(source), []string{"expression"}, rule.Names{})
		if len(directives) != 0 || len(findings) != 1 || findings[0].Message != `"ignore-next-line" must be immediately followed by a script line` {
			t.Fatalf("directive on the last script line %q: %+v, %+v", run, directives, findings)
		}
	}
	for _, script := range []string{"// ignore the next line\necho ok", "echo ok // actionlint:ignore expression", "# actionlint:ignore-next-line expression\necho ok"} {
		source := "- shell: bash\n  run: |\n    " + strings.ReplaceAll(script, "\n", "\n    ") + "\n"
		if directives, findings := ParseInlineSuppressions([]byte(source), []string{"expression"}, rule.Names{}); len(directives) != 0 || len(findings) != 0 {
			t.Fatalf("shell text %q became a directive: %+v, %+v", script, directives, findings)
		}
	}
}

func TestScriptSuppressionFoldedScalar(t *testing.T) {
	t.Parallel()
	source := "- shell: node {0}\n  run: >\n    f(\n    a); // ignore expression\n\n    // ignore-next-line expression\n\n    g(\n    b);\n  name: next\n"
	directives, findings := ParseInlineSuppressions([]byte(source), []string{"expression"}, rule.Names{})
	if len(findings) != 0 {
		t.Fatal(findings)
	}
	want := []sourcetext.LineRange{{First: 3, Last: 4}, {First: 7, Last: 9}}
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
	source := definition.NewScriptSource("f(); // ignore expression")
	if comments := scriptSuppressionComments(source, true); len(comments) != 0 {
		t.Fatalf("comment without a source position: %+v", comments)
	}
	source.Spans = []sourcemap.Span{{Start: 3, End: len(source.Value), Document: sourcetext.Position{Line: 5, Column: 10}}}
	comments := scriptSuppressionComments(source, true)
	if len(comments) != 1 || comments[0].pos.Line != 5 || comments[0].startLine != 0 || comments[0].endLine != 0 {
		t.Fatalf("want the comment line without a script line range: %+v", comments)
	}
	directive, err := parseInlineSuppression(comments[0], []string{"expression"}, rule.Names{})
	if err != nil || directive.Lines != (sourcetext.LineRange{First: 5, Last: 5}) {
		t.Fatalf("directive=%+v err=%+v", directive, err)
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
				content := []byte(strings.ReplaceAll(header+tc.script, "\n", ending))
				directives, invalid := ParseInlineSuppressions(content, allowed, rule.Names{})
				if len(invalid) != 0 || len(directives) == 0 {
					t.Fatalf("invalid fixture: %+v %+v", directives, invalid)
				}
				edit, ok := Remove(content, directives[len(directives)-1].Position, tc.remove, allowed, rule.Names{})
				if !ok {
					t.Fatal("no removal edit")
				}
				if got, want := apply(t, content, edit.Start, edit.End, edit.Replacement), strings.ReplaceAll(header+tc.want, "\n", ending); got != want {
					t.Fatalf("got %q, want %q", got, want)
				}
			})
		}
	}
	for _, tc := range []struct {
		name, script, want string
		line               int
	}{
		{"same line", "    f(); // ignore shellcheck\n", "    f(); // ignore[shellcheck, expression]\n", 3},
		{"next line", "    // actionlint-ignore-next-line shellcheck -- reviewed\n    f();\n", "    // actionlint-ignore-next-line shellcheck, expression -- reviewed\n    f();\n", 4},
	} {
		for _, ending := range []string{"\n", "\r\n"} {
			t.Run("edit/"+tc.name+ending, func(t *testing.T) {
				t.Parallel()
				content := []byte(strings.ReplaceAll(header+tc.script, "\n", ending))
				edit, ok := Edit(content, tc.line, "expression", allowed, rule.Names{})
				if !ok {
					t.Fatal("no suppression edit")
				}
				if got, want := apply(t, content, edit.Start, edit.End, edit.Replacement), strings.ReplaceAll(header+tc.want, "\n", ending); got != want {
					t.Fatalf("got %q, want %q", got, want)
				}
			})
		}
	}
}
