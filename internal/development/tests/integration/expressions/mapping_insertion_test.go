package expressions_test

import (
	"fmt"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"

	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/model/workflows/matrix"
)

func TestActionInputMappingInsertions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, value, want string }{
		{"dynamic", "${{ fromJSON(vars.EXTRA) }}", ""},
		{"object", `${{ fromJSON('{"token":"value"}') }}`, ""},
		{"literal", "{token: '${{ github.token }}'}", ""},
		{"nested", "{'${{ insert }}': {token: '${{ github.token }}'}}", ""},
		{"empty", "{}", ""},
		{"conditional", `${{ fromJSON(false && 'bad JSON' || '{}') }}`, ""},
		{"case mapping", `${{ case(true, fromJSON('{"token":"value"}'), fromJSON('bad JSON')) }}`, ""},
		{"case skipped mapping", `${{ case(false, fromJSON('bad JSON'), fromJSON('{}')) }}`, ""},
		{"array", "${{ fromJSON('[]') }}", "with must be object"},
		{"nested array", `${{ fromJSON('{"token":[]}') }}`, "with.token must be string"},
		{"undefined", "${{ missing }}", `undefined variable "missing"`},
		{"rejected literal sequence", "[]", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: example/action@v1
        with:
          path: source
          ${{ insert }}: ` + tc.value + "\n" + "\npermissions: {}\n"
			errs := diagnosticsBesideRejectedLiteralInsertions(t, source, "with", lintCredentialsExpressionTest(t, source))
			if tc.want == "" {
				if len(errs) != 0 {
					t.Fatal(errs)
				}
			} else if len(errs) != 1 || !strings.Contains(errs[0].Message, tc.want) {
				t.Fatalf("want %q, got %v", tc.want, errs)
			}
		})
	}
}

func TestMatrixMappingInsertions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, matrix string
		count        int
		want         string
	}{
		{"inserted axis", `base: [one], '${{ insert }}': "${{ fromJSON('{\"extra\":[1,2]}') }}"`, 2, ""},
		{"literal axis", `base: [one], '${{ insert }}': {extra: [1,2]}`, 2, ""},
		{"nested literal axis", `base: [one], '${{ insert }}': {'${{ insert }}': {extra: [1,2]}}`, 2, ""},
		{"constant include key", `base: [one], '${{ insert }}': {"${{ 'include' }}": [{base: two}]}`, 2, ""},
		{"constant exclude key", `base: [one,two], '${{ insert }}': {"${{ 'exclude' }}": [{base: two}]}`, 1, ""},
		{"case-selected insertion", `base: [one], '${{ insert }}': "${{ case(true, fromJSON('{\"extra\":[1,2]}'), fromJSON('bad JSON')) }}"`, 2, ""},
		{"empty insertion", `base: [one], '${{ insert }}': {}`, 1, ""},
		{"empty expression insertion", `base: [one], '${{ insert }}': "${{ fromJSON('{}') }}"`, 1, ""},
		{"dynamic insertion", `base: [one], '${{ insert }}': "${{ fromJSON(vars.EXTRA) }}"`, -1, ""},
		{"inserted exclude", `base: [one], '${{ insert }}': "${{ fromJSON('{\"extra\":[1,2],\"exclude\":[{\"extra\":1}]}') }}"`, 1, ""},
		{"inserted include", `base: [one], '${{ insert }}': "${{ fromJSON('{\"include\":[{\"base\":\"two\"}]}') }}"`, 2, ""},
		{"expression splicing", `item: [before, "${{ fromJSON('[\"one\",\"two\"]') }}", after]`, 4, ""},
		{"literal nested array", `item: [before, [one,two], after]`, 3, ""},
		{"empty splicing", `item: [before, "${{ fromJSON('[]') }}", after]`, 2, ""},
		{"include splicing", `include: [{item: before}, "${{ fromJSON('[{\"item\":\"one\"},{\"item\":\"two\"}]') }}", {item: after}]`, 4, ""},
		{"one level splicing", `item: ["${{ fromJSON('[[1,2],[3,4]]') }}"]`, 2, ""},
		{"literal result stays data", `base: [one], '${{ insert }}': "${{ fromJSON('{\"extra\":[\"${{ missing }}\"]}') }}"`, 1, ""},
		{"invalid source", `base: [one], '${{ insert }}': "${{ fromJSON('[]') }}"`, 0, "matrix insertion must be object"},
		{"invalid axis", `base: [one], '${{ insert }}': "${{ fromJSON('{\"extra\":1}') }}"`, 0, "must be array"},
		{"undefined source", `base: [one], '${{ insert }}': "${{ missing }}"`, 0, `undefined variable "missing"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    strategy:
      matrix: {` + tc.matrix + `}
    steps: [{run: echo ok}]
` + "\npermissions: {}\n"
			errs := lintCredentialsExpressionTest(t, source)
			if tc.want != "" {
				if len(errs) != 1 || !strings.Contains(errs[0].Message, tc.want) {
					t.Fatalf("want %q, got %v", tc.want, errs)
				}
				return
			}
			if len(errs) != 0 {
				t.Fatal(errs)
			}
			workflow, syntaxErrors := parser.ParseWorkflow([]byte(source))
			if len(syntaxErrors) != 0 {
				t.Fatal(syntaxErrors)
			}
			combinations, known := matrix.Resolve(workflow.Jobs["test"].Strategy).Combinations(256)
			if tc.count < 0 {
				if known {
					t.Fatal("unknown insertion became a closed matrix")
				}
				return
			}
			if !known || len(combinations) != tc.count {
				t.Fatalf("want %d combinations, got known=%v %v", tc.count, known, combinations)
			}
		})
	}
}

func TestCaseMappingSelection(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ expr, want string }{
		{`case(true, false, 'fallback')`, ""},
		{`case(true, false, fromJSON('bad JSON'))`, ""},
		{`case(false, fromJSON('bad JSON'), false)`, ""},
		{`case(true, fromJSON('{"X":1}'), fromJSON('{}'))`, ""},
		{`case('false', 'yes', 'no')`, "predicate must be boolean"},
		{`case(1, 'yes', 'no')`, "predicate must be boolean"},
		{`case(null, 'yes', 'no')`, "predicate must be boolean"},
		{`case(false, 'yes', fromJSON('bad JSON'))`, "broken JSON"},
		{`case(true, false, unknownFunction())`, "undefined function"},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			t.Parallel()
			source := fmt.Sprintf("on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ok\n        env:\n          VALUE: ${{ toJSON(%s) }}\npermissions: {}\n", tc.expr)
			errs := lintCredentialsExpressionTest(t, source)
			if tc.want == "" {
				if len(errs) != 0 {
					t.Fatal(errs)
				}
			} else if len(errs) != 1 || !strings.Contains(errs[0].Message, tc.want) {
				t.Fatalf("want %q, got %v", tc.want, errs)
			}
		})
	}
}

func TestMappingInsertionPreservesDiagnostics(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, source, want string }{
		{"inserted runner labels", `on: push
jobs:
  test:
    runs-on: ${{ matrix.os }}
    strategy:
      matrix:
        base: [one]
        ${{ insert }}: ${{ fromJSON('{"os":["not-a-runner"]}') }}
    steps: [{run: echo ok}]
permissions: {}
`, `label "not-a-runner" is unknown`},
		{"inserted duplicate axis", `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    strategy:
      matrix:
        ${{ insert }}: ${{ fromJSON('{"item":["one","one"]}') }}
    steps: [{run: echo ok}]
permissions: {}
`, "duplicate value"},
		{"inserted script input", `on: issues
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/github-script@v8
        with:
          ${{ insert }}: {script: "${{ github.event.issue.title }}"}
permissions: {}
`, "potentially untrusted"},
		{"unknown axis types", `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    strategy:
      matrix:
        base: [one]
        ${{ insert }}: ${{ fromJSON(vars.EXTRA) }}
    steps:
      - env:
          VALUE: ${{ matrix.extra }}
        run: printf '%s' "$VALUE"
permissions: {}
`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			errs := diagnosticsBesideRejectedLiteralInsertions(t, tc.source, "with", lintMatrixWithKnownRunnerLabels(t, tc.source))
			if tc.want == "" {
				if len(errs) != 0 {
					t.Fatal(errs)
				}
			} else if len(errs) != 1 || !strings.Contains(errs[0].Message, tc.want) {
				t.Fatalf("want %q, got %v", tc.want, errs)
			}
		})
	}
}

func TestUnsupportedStructuralTemplatesRemainRejected(t *testing.T) {
	t.Parallel()
	for _, source := range []string{
		"on: push\njobs: ${{ fromJSON('{}') }}\n",
		"on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps: ${{ fromJSON('[{\"run\":\"echo ok\"}]') }}\npermissions: {}\n",
		"on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ok\n        env:\n          ${{ each value in vars.VALUES }}: text\npermissions: {}\n",
	} {
		if errs := lintCredentialsExpressionTest(t, source); len(errs) == 0 {
			t.Fatalf("unsupported structural template accepted: %s", source)
		}
	}
}

func TestRepeatedMappingInsertions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, section, first, second string }{
		{"environment", "env", "{FIRST: one}", "{SECOND: two}"},
		{"inputs", "with", "{first: one}", "{second: two}"},
		{"matrix", "matrix", "{first: [one]}", "{second: [two]}"},
	} {
		for _, nested := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/nested=%v", tc.name, nested), func(t *testing.T) {
				t.Parallel()
				contents := "{'${{ insert }}': " + tc.first + ", '${{ insert }}': " + tc.second + "}"
				if nested {
					contents = "{'${{ insert }}': " + contents + "}"
				}
				source := insertionSectionWorkflow(tc.section, contents)
				workflow, errs := parser.ParseWorkflow([]byte(source))
				if errs = syntaxErrorsBesideRejectedLiteralInsertions(t, source, tc.section, errs); len(errs) != 0 {
					t.Fatal(errs)
				}
				switch tc.section {
				case "env":
					env := workflow.Env
					if nested {
						env = env.Insertions[0]
					}
					if len(env.Insertions) != 2 || env.Insertions[1].Vars["second"] == nil {
						t.Fatalf("insertion lost: %+v", env)
					}
				case "with":
					action := workflow.Jobs["test"].Steps[0].Exec.(*definition.ExecAction)
					inputs := definition.ResolvedActionInputs(action)
					second := false
					for name := range inputs.KeyedEntries() {
						text, ok := name.ScalarString()
						second = second || ok && strings.EqualFold(text, "second")
					}
					if !inputs.Complete() || !second {
						t.Fatalf("insertion lost: %+v", inputs)
					}
				case "matrix":
					resolved := matrix.Resolve(workflow.Jobs["test"].Strategy)
					combinations, known := resolved.Combinations(16)
					second := resolved.Reachable("second")
					if !known || len(combinations) != 1 || !second.Complete || len(second.Values) != 1 {
						t.Fatalf("insertion lost: combinations=%v second=%+v", combinations, second)
					}
				}
			})
		}
	}
}

func insertionSectionWorkflow(section, mapping string) string {
	prefix := "on: push\n"
	job := "jobs:\n  test:\n    runs-on: ubuntu-latest\n"
	steps := "    steps: [{uses: 'example/action@v1', with: " + mapping + "}]\n"
	switch section {
	case "env":
		return prefix + "env: " + mapping + "\n" + job + "    steps: [{run: echo ok}]\npermissions: {}\n"
	case "matrix":
		return prefix + job + "    strategy:\n      matrix: " + mapping + "\n    steps: [{run: echo ok}]\npermissions: {}\n"
	default:
		return prefix + job + steps + "permissions: {}\n"
	}
}

func TestInsertedMappingKeyCollisions(t *testing.T) {
	t.Parallel()
	for _, section := range []string{"env", "with", "matrix"} {
		for _, mapping := range []string{
			`{key: [one], '${{ insert }}': {KEY: [two]}}`,
			`{'${{ insert }}': {KEY: [one]}, key: [two]}`,
			`{'${{ insert }}': {key: [one]}, '${{ insert }}': {KEY: [two]}}`,
			`{'${{ insert }}': {'${{ insert }}': {key: [one]}}, '${{ insert }}': {KEY: [two]}}`,
			`{key: [one], '${{ insert }}': "${{ fromJSON('{\"KEY\":[\"two\"]}') }}"}`,
		} {
			t.Run(section+mapping, func(t *testing.T) {
				t.Parallel()
				_, errs := parser.ParseWorkflow([]byte(insertionSectionWorkflow(section, mapping)))
				found := false
				for _, err := range errs {
					found = found || strings.Contains(err.Message, "is duplicated")
				}
				if !found {
					t.Fatalf("missing expanded key collision: %v", errs)
				}
			})
		}
	}
	_, errs := parser.ParseWorkflow([]byte("on: push\njobs: {}\n'${{ insert }}': {}\n'${{ insert }}': {}\n"))
	found := false
	for _, err := range errs {
		found = found || strings.Contains(err.Message, "is duplicated")
	}
	if !found {
		t.Fatalf("directive exempted outside supported sections: %v", errs)
	}
}

func TestDockerInsertedReservedInputs(t *testing.T) {
	t.Parallel()
	for _, nested := range []bool{false, true} {
		for _, entrypoint := range []string{"bash", ""} {
			t.Run(fmt.Sprintf("nested=%v/entrypoint=%q", nested, entrypoint), func(t *testing.T) {
				t.Parallel()
				mapping := "{entrypoint: '" + entrypoint + "', args: hello}"
				if nested {
					mapping = "{'${{ insert }}': " + mapping + "}"
				}
				source := strings.Replace(insertionSectionWorkflow("with", "{'${{ insert }}': "+mapping+"}"), "example/action@v1", "docker://alpine:3", 1)
				workflow, errs := parser.ParseWorkflow([]byte(source))
				if errs = syntaxErrorsBesideRejectedLiteralInsertions(t, source, "with", errs); len(errs) != 0 {
					t.Fatal(errs)
				}
				action := workflow.Jobs["test"].Steps[0].Exec.(*definition.ExecAction)
				if action.Entrypoint == nil || action.Entrypoint.Value != entrypoint || action.Args == nil || action.Args.Value != "hello" {
					t.Fatalf("reserved inputs lost: %+v", action)
				}
			})
		}
	}
}
