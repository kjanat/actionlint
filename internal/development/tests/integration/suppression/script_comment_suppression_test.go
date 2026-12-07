package suppression_test

import (
	"reflect"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/results"
)

const scriptCommentSteps = `- shell: actions-shell deno {0}
  run: |
    // actionlint:ignore-next-line script-interpolation -- Import from the workflow commit
    import { input } from 'https://raw.githubusercontent.com/${{ github.repository }}/${{ github.sha }}/lib.ts';
    const ref = '${{ github.ref_name }}'; // actionlint:ignore script-interpolation
    console.log('${{ github.workflow }}');
`

func indent(text, prefix string) string {
	return strings.ReplaceAll(strings.TrimSuffix(text, "\n"), "\n", "\n"+prefix) + "\n"
}

func scriptCommentFindings(diagnostics []results.Diagnostic) map[string][]int {
	lines := map[string][]int{}
	for _, diagnostic := range diagnostics {
		lines[diagnostic.Rule] = append(lines[diagnostic.Rule], diagnostic.Start.Line)
	}
	return lines
}

func TestJavaScriptCommentSuppressionInWorkflow(t *testing.T) {
	t.Parallel()
	source := "on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      " +
		indent(scriptCommentSteps, "      ") + "      - shell: node {0}\n        run: |\n          f(); // actionlint:ignore script-interpolation\n" +
		"          const a = '${{ github.ref_name }}'; // ignore script-interpolation/unknown-script-value\n" +
		"          const b = '${{ github.ref_name }}'; // ignore script-interpolation/other-code\n"
	got := scriptCommentFindings(testutil.WorkflowDiagnostics(t, source, ""))
	if want := map[string][]int{"script-interpolation": {12, 17}, "unused-suppression": {15, 17}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestJavaScriptCommentSuppressionInCompositeAction(t *testing.T) {
	t.Parallel()
	root, _ := testutil.ExecutableFixture(t, "shellcheck")
	fixturefiles.Write(t, root, ".github/actionlint.yaml", "tools: {shellcheck: false, ruff: false}\n")
	fixturefiles.Write(t, root, "inner/action.yml", "name: inner\ndescription: test\nruns:\n  using: composite\n  steps:\n    "+indent(scriptCommentSteps, "    "))
	result := testutil.Composite(t, root, "- uses: ./inner", checking.Options{})
	if len(result.Diagnostics) != 1 || result.Diagnostics[0].Rule != "script-interpolation" || result.Diagnostics[0].Start.Line != 11 {
		t.Fatalf("want only the unsuppressed interpolation on line 11: %+v", result.Diagnostics)
	}
}

func TestJavaScriptCommentSuppressionScripts(t *testing.T) {
	t.Parallel()
	const header = "on: issues\npermissions: {}\njobs:\n  t:\n    runs-on: ubuntu-latest\n    steps:\n      - shell: node {0}\n"
	for _, tc := range []struct {
		name, run string
		want      map[string][]int
	}{
		{"trailing directive", "        run: |\n          console.log('${{ github.event.issue.title }}'); // actionlint:ignore script-injection\n", map[string][]int{}},
		{"url after template literal", "        run: |\n          const u = `${a}`; const t = '${{ github.event.issue.title }}'; const v = 'http://x'; // actionlint:ignore script-injection\n", map[string][]int{}},
		{"braces in expression string", "        run: |\n          const a = '${{ format('{0}}}', github.event.issue.title) }}'; // actionlint:ignore script-injection\n", map[string][]int{}},
		{"division after postfix increment", "        run: |\n          let i = 0; console.log('${{ github.event.issue.title }}'); const h = i++ / 2; const s = 'a/ // actionlint:ignore script-injection -- x';\n", map[string][]int{"script-injection": {9}, "inline-suppression": {9}}},
		{"regex after block", "        run: |\n          if (ok) { f(); } /'/.test('${{ github.event.issue.title }}'); // actionlint:ignore script-injection\n", map[string][]int{}},
		{"regex after function body", "        run: |\n          function g() {}\n          /'/.test('${{ github.event.issue.title }}'); // actionlint:ignore script-injection\n", map[string][]int{}},
		{"division after keyword property", "        run: |\n          console.log('${{ github.event.issue.title }}'); const h = obj.return / 2; const s = 'a/ // actionlint:ignore script-injection -- x';\n", map[string][]int{"script-injection": {9}, "inline-suppression": {9}}},
		{"division after actions expression", "        run: |\n          console.log('${{ github.event.issue.title }}'); const n = ${{ github.run_number }} / 2; const s = 'a/ // actionlint:ignore script-injection -- x';\n", map[string][]int{"script-injection": {9}, "script-interpolation": {9}, "inline-suppression": {9}}},
		{"division after function expression", "        run: |\n          console.log('${{ github.event.issue.title }}'); const r = function () {} / 2; const s = 'a/ // actionlint:ignore script-injection -- x';\n", map[string][]int{"script-injection": {9}, "inline-suppression": {9}}},
		{"division after class expression", "        run: |\n          console.log('${{ github.event.issue.title }}'); const r = class {} / 2; const s = 'a/ // actionlint:ignore script-injection -- x';\n", map[string][]int{"script-injection": {9}, "inline-suppression": {9}}},
		{"division after returned object", "        run: |\n          function f() { return {a: 1} / 2; } console.log('${{ github.event.issue.title }}'); const s = 'a/ // actionlint:ignore script-injection -- x';\n", map[string][]int{"script-injection": {9}}},
		{"division after object argument", "        run: |\n          console.log('${{ github.event.issue.title }}'); f({a: 1} / 2); const s = 'a/ // actionlint:ignore script-injection -- x';\n", map[string][]int{"script-injection": {9}}},
		{"division after parenthesized arrow object", "        run: |\n          console.log('${{ github.event.issue.title }}'); const g = () => ({a: 1} / 2); const s = 'a/ // actionlint:ignore script-injection -- x';\n", map[string][]int{"script-injection": {9}}},
		{"regex after else block", "        run: |\n          if (x) {} else {} /'/.test('${{ github.event.issue.title }}'); // actionlint:ignore script-injection\n", map[string][]int{}},
		{"regex after case block", "        run: |\n          switch (x) { case 1: {} /'/.test('${{ github.event.issue.title }}'); } // actionlint:ignore script-injection\n", map[string][]int{}},
		{"division after template object", "        run: |\n          console.log('${{ github.event.issue.title }}'); const t = `${ {a: 1} / 2 }`; const s = 'a/ // actionlint:ignore script-injection -- x';\n", map[string][]int{"script-injection": {9}}},
		{"regex after async arrow body", "        run: |\n          const h = async () => {}\n          /'/.test('${{ github.event.issue.title }}'); // actionlint:ignore script-injection\n", map[string][]int{}},
		{"division after array object", "        run: |\n          console.log('${{ github.event.issue.title }}'); const a = [{b: 1} / 2]; const s = 'a/ // actionlint:ignore script-injection -- x';\n", map[string][]int{"script-injection": {9}}},
		{"division after function expression argument", "        run: |\n          console.log('${{ github.event.issue.title }}'); x(function () {} / 2); const s = 'a/ // actionlint:ignore script-injection -- x';\n", map[string][]int{"script-injection": {9}}},
		{"division after ternary branch object", "        run: |\n          console.log('${{ github.event.issue.title }}'); const o = c ? {} : {} / 2; const s = 'a/ // actionlint:ignore script-injection -- x';\n", map[string][]int{"script-injection": {9}, "inline-suppression": {9}}},
		{"division after object key object", "        run: |\n          console.log('${{ github.event.issue.title }}'); const o = {k: {} / 2}; const s = 'a/ // actionlint:ignore script-injection -- x';\n", map[string][]int{"script-injection": {9}}},
		{"regex after labeled block", "        run: |\n          outer: {} /'/.test('${{ github.event.issue.title }}'); // actionlint:ignore script-injection\n", map[string][]int{}},
		{"division after ternary in object", "        run: |\n          console.log('${{ github.event.issue.title }}'); const o = {k: c ? 1 : {} / 2}; const s = 'a/ // actionlint:ignore script-injection -- x';\n", map[string][]int{"script-injection": {9}}},
		{"division after async function expression", "        run: |\n          console.log('${{ github.event.issue.title }}'); x = async function () {} / 2; const s = 'a/ // actionlint:ignore script-injection -- x';\n", map[string][]int{"script-injection": {9}, "inline-suppression": {9}}},
		{"regex after default block in unclosed switch", "        run: |\n          switch (x) { default: {} /'/.test('${{ github.event.issue.title }}'); // actionlint:ignore script-injection\n", map[string][]int{}},
		{"division after generator expression", "        run: |\n          console.log('${{ github.event.issue.title }}'); const f = function* () {} / 2; const s = 'a/ // actionlint:ignore script-injection -- x';\n", map[string][]int{"script-injection": {9}, "inline-suppression": {9}}},
		{"division after new class", "        run: |\n          console.log('${{ github.event.issue.title }}'); x = new class {} / 2; const s = 'a/ // actionlint:ignore script-injection -- x';\n", map[string][]int{"script-injection": {9}, "inline-suppression": {9}}},
		{"division after object value function", "        run: |\n          console.log('${{ github.event.issue.title }}'); const o = {f: function () {} / 2}; const s = 'a/ // actionlint:ignore script-injection -- x';\n", map[string][]int{"script-injection": {9}}},
		{"regex after label in unclosed block", "        run: |\n          { a: {} /'/.test('${{ github.event.issue.title }}'); // actionlint:ignore script-injection\n", map[string][]int{}},
		{"division after function in ternary branch", "        run: |\n          console.log('${{ github.event.issue.title }}'); x = c ? function () {} / 2 : 0; const s = 'a/ // actionlint:ignore script-injection -- x';\n", map[string][]int{"script-injection": {9}, "inline-suppression": {9}}},
		{"division after object after arrow default", "        run: |\n          console.log('${{ github.event.issue.title }}'); const g = (a = {}) => a; const h = {} / 2; const s = 'a/ // actionlint:ignore script-injection -- x';\n", map[string][]int{"script-injection": {9}, "inline-suppression": {9}}},
		{"shebang", "        run: |\n          #!/usr/bin/env node\n          console.log('${{ github.event.issue.title }}'); // actionlint:ignore script-injection\n", map[string][]int{}},
		{"double-quoted scalar", "        run: \"console.log('${{ github.event.issue.title }}') // actionlint:ignore script-injection\"\n", map[string][]int{"script-injection": {8}, "inline-suppression": {8}}},
		{"plain multiline scalar", "        run: console.log('${{ github.event.issue.title }}');\n          f(); // actionlint:ignore script-injection\n", map[string][]int{}},
		{"next line before kept blank line", "        run: |+\n          // actionlint:ignore-next-line script-injection\n\n", map[string][]int{"inline-suppression": {9}}},
		{"tab indentation", "        run: |\n          if (x) {\n          \tconsole.log('${{ github.event.issue.title }}'); // actionlint:ignore script-injection\n          }\n", map[string][]int{}},
		{"indentation indicator", "        run: |2\n            console.log('${{ github.event.issue.title }}'); // actionlint:ignore script-injection\n", map[string][]int{}},
		{"apostrophe in JSX text", "        run: |\n          const el = <p>Don't</p>; console.log('${{ github.event.issue.title }}'); // actionlint:ignore script-injection\n", map[string][]int{}},
		{"next line before a multi-line template", "        run: |\n          // actionlint:ignore-next-line script-injection\n          const t = `line1\n          ${'${{ github.event.issue.title }}'}`;\n", map[string][]int{"unused-suppression": {9}, "script-injection": {11}}},
		{"multi-line block comment", "        run: |\n          /* header\n             actionlint:ignore script-injection */\n          console.log('${{ github.event.issue.title }}');\n", map[string][]int{"script-injection": {11}}},
		{"non-ASCII before directive", "        run: |\n          console.log('é€😀 ${{ github.event.issue.title }}'); // actionlint:ignore script-injection\n", map[string][]int{}},
		{"block comment holding a closing marker in an expression", "        run: |\n          /* ${{ '*/' }} */ console.log('${{ github.event.issue.title }}'); // actionlint:ignore script-injection\n", map[string][]int{"script-interpolation": {9}}},
		{"block comment holding an unclosed expression", "        run: |\n          /* note ${{ */\n          console.log('${{ github.event.issue.title }}'); // actionlint:ignore script-injection\n", map[string][]int{"expression-syntax": {9}, "unused-suppression": {10}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := scriptCommentFindings(testutil.WorkflowDiagnostics(t, header+tc.run, "")); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
	source := strings.ReplaceAll(header+"        run: |\n          // actionlint:ignore-next-line script-injection\n          console.log('${{ github.event.issue.title }}');\n          console.log('${{ github.event.issue.body }}'); // ignore script-injection\n", "\n", "\r\n")
	if got := scriptCommentFindings(testutil.WorkflowDiagnostics(t, source, "")); len(got) != 0 {
		t.Fatalf("CRLF script directives: %v", got)
	}
	for _, tc := range []struct {
		name, shell, script string
		want                map[string][]int
	}{
		{"division after number with trailing dot", "node {0}", "console.log('${{ github.event.issue.title }}'); const h = 1. / 2; const s = 'a/ // actionlint:ignore script-injection -- x';", map[string][]int{"script-injection": {9}, "inline-suppression": {9}}},
		{"division after non-null assertion", "tsx {0}", "console.log('${{ github.event.issue.title }}'); const h = a! / 2; const s = 'a/ // actionlint:ignore script-injection -- x';", map[string][]int{"script-injection": {9}, "inline-suppression": {9}}},
		{"generic arrow before directive", "tsx {0}", "const id = <T,>(x: T): T => x;\n          console.log('${{ github.event.issue.title }}'); // actionlint:ignore script-injection", map[string][]int{}},
		{"angle-bracket cast before directive", "ts-node {0}", "const v = <string>input;\n          console.log('${{ github.event.issue.title }}'); // actionlint:ignore script-injection", map[string][]int{}},
		{"line-continued string after regex", "node {0}", "if (a) {} /'/.test(x); const p = 'p\\\n          q'; console.log('${{ github.event.issue.title }}'); const t = 'a/ // actionlint:ignore script-injection -- x';", map[string][]int{"script-injection": {10}, "inline-suppression": {10}}},
		{"less-than comparison before directive", "node {0}", "if (a < b) f();\n          console.log('${{ github.event.issue.title }}'); // actionlint:ignore script-injection", map[string][]int{}},
		{"division chain before next-line directive", "node {0}", "const days = ms / 1000 / 60 / 60 / 24;\n          // actionlint:ignore-next-line script-injection\n          console.log('${{ github.event.issue.title }}');", map[string][]int{}},
		{"HTML-like comment before next-line directive", "node {0}", "x = 1 <!-- don't\n          // actionlint:ignore-next-line script-injection\n          console.log('${{ github.event.issue.title }}');", map[string][]int{}},
		{"comparisons before trailing directive", "node {0}", "if (a < b && c < d) f();\n          console.log('${{ github.event.issue.title }}'); // actionlint:ignore script-injection", map[string][]int{}},
		{"comparisons on the directive line", "node {0}", "x = a < b; y = c > d; console.log('${{ github.event.issue.title }}'); // actionlint:ignore script-injection", map[string][]int{}},
		{"regex holding markup", "node {0}", "if (/<div>'/.test(s)) f();\n          console.log('${{ github.event.issue.title }}'); // actionlint:ignore script-injection", map[string][]int{}},
		{"many divisions on one line", "node {0}", "const v = a / b / c / d / e / f / g / h / i / j / k / l / m / n / o / p;\n          // actionlint:ignore-next-line script-injection\n          console.log('${{ github.event.issue.title }}');", map[string][]int{}},
		{"string URL paths and division", "node {0}", "const u = base + '/' + owner + '/' + repo; const n = x / 2;\n          // actionlint:ignore-next-line script-injection\n          console.log('${{ github.event.issue.title }}');", map[string][]int{}},
		{"closing tag in string after comparisons", "node {0}", "const el = cond < a > b ? 1 : 0; const z = '</a>';\n          console.log('${{ github.event.issue.title }}'); // actionlint:ignore script-injection", map[string][]int{}},
		{"unspaced division after non-null assertion", "deno run {0}", "console.log('${{ github.event.issue.title }}'); const n = m!/2; const s = 'a/ // actionlint:ignore script-injection -- x';", map[string][]int{"script-injection": {9}, "inline-suppression": {9}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := strings.Replace(header, "node {0}", tc.shell, 1) + "        run: |\n          " + tc.script + "\n"
			if got := scriptCommentFindings(testutil.WorkflowDiagnostics(t, source, "")); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestJavaScriptCommentSuppressionSharedScripts(t *testing.T) {
	t.Parallel()
	const header = "on: issues\npermissions: {}\njobs:\n"
	const script = "console.log('${{ github.event.issue.title }}'); // actionlint:ignore script-injection\n"
	mixed := map[string][]int{"script-injection": {9}, "inline-suppression": {9}}
	for _, tc := range []struct {
		name, jobs string
		want       map[string][]int
	}{
		{"run alias under node and bash", "  a:\n    runs-on: ubuntu-latest\n    steps:\n      - shell: node {0}\n        run: &s |\n          " + script + "  b:\n    runs-on: ubuntu-latest\n    steps:\n      - shell: bash\n        run: *s\n", mixed},
		{"run alias under node and deno", "  a:\n    runs-on: ubuntu-latest\n    steps:\n      - shell: node {0}\n        run: &s |\n          " + script + "  b:\n    runs-on: ubuntu-latest\n    steps:\n      - shell: deno run {0}\n        run: *s\n", map[string][]int{}},
		{"step list under node default and runner default", "  a:\n    runs-on: ubuntu-latest\n    defaults: {run: {shell: 'node {0}'}}\n    steps: &st\n      - run: |\n          " + script + "  b:\n    runs-on: ubuntu-latest\n    steps: *st\n", mixed},
		{"step list under node and bun defaults", "  a:\n    runs-on: ubuntu-latest\n    defaults: {run: {shell: 'node {0}'}}\n    steps: &st\n      - run: |\n          " + script + "  b:\n    runs-on: ubuntu-latest\n    defaults: {run: {shell: 'bun {0}'}}\n    steps: *st\n", map[string][]int{}},
		{"step alias with its own node shell", "  a:\n    runs-on: ubuntu-latest\n    steps:\n      - &step\n        shell: node {0}\n        run: |\n          " + script + "  b:\n    runs-on: ubuntu-latest\n    steps:\n      - *step\n", map[string][]int{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := scriptCommentFindings(testutil.WorkflowDiagnostics(t, header+tc.jobs, "")); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
