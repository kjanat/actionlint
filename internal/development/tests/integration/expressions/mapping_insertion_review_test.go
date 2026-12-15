package expressions_test

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/checking/scriptanalysis/registry"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"
	"actionlint.kjanat.dev/v2/internal/results"

	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/model/workflows/matrix"
)

func TestOpaqueMatrixInsertionPreservesKnownRows(t *testing.T) {
	t.Parallel()
	for _, nested := range []bool{false, true} {
		t.Run(strconv.FormatBool(nested), func(t *testing.T) {
			t.Parallel()
			matrixValue := "os: [not-a-runner, not-a-runner]\n        exclude: [{extra: 1}]\n        ${{ insert }}: ${{ fromJSON(vars.EXTRA) }}"
			if nested {
				matrixValue = "${{ insert }}:\n          " + strings.ReplaceAll(matrixValue, "\n        ", "\n          ")
			}
			source := "on: push\njobs:\n  test:\n    runs-on: ${{ matrix.os }}\n    strategy:\n      matrix:\n        " + matrixValue + "\n    steps: [{run: echo ok}]\n" + "\npermissions: {}\n"
			errs := lintMatrixWithKnownRunnerLabels(t, source)
			counts := map[string]int{}
			for _, err := range errs {
				counts[err.Rule]++
			}
			if len(errs) != 3 || counts["matrix"] != 1 || counts["runner-label"] != 2 {
				t.Fatalf("known row diagnostics lost: %v", errs)
			}
			workflow, parseErrors := parser.ParseWorkflow([]byte(source))
			if len(parseErrors) != 0 {
				t.Fatal(parseErrors)
			}
			if _, known := matrix.Resolve(workflow.Jobs["test"].Strategy).Combinations(256); known {
				t.Fatal("opaque insertion produced complete combinations")
			}
		})
	}
}

func TestDockerExpressionInsertedReservedInputs(t *testing.T) {
	t.Parallel()
	for _, scope := range []string{"with", "insert", "nested"} {
		for _, tc := range []struct{ name, object, entrypoint, args, want string }{
			{"empty entrypoint", `{"entrypoint":"","args":""}`, "", "", ""},
			{"array args", `{"args":[]}`, "", "", "with.args must be string but found array<any>"},
			{"object entrypoint", `{"entrypoint":{}}`, "", "", "with.entrypoint must be string but found {}"},
			{"constant fields", `{"ENTRYPOINT":"bash","args":"hello"}`, "bash", "hello", ""},
			{"empty args", `{"entrypoint":"bash","args":""}`, "bash", "", ""},
			{"evaluated strings", `{"entrypoint":"${{ missing }}","args":"${{ missing }}"}`, "${{ missing }}", "${{ missing }}", ""},
		} {
			t.Run(scope+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				expression := "${{ fromJSON('" + tc.object + "') }}"
				with := fmt.Sprintf("%q", expression)
				if scope != "with" {
					with = "{'${{ insert }}': " + fmt.Sprintf("%q", expression) + "}"
				}
				if scope == "nested" {
					with = "{'${{ insert }}': " + with + "}"
				}
				source := strings.Replace(insertionSectionWorkflow("with", with), "example/action@v1", "docker://alpine:3", 1)
				errs := diagnosticsBesideRejectedLiteralInsertions(t, source, "with", lintCredentialsExpressionTest(t, source))
				if tc.want != "" {
					if len(errs) != 1 || !strings.Contains(errs[0].Message, tc.want) {
						t.Fatalf("want %q, got %v", tc.want, errs)
					}
					return
				}
				if len(errs) != 0 {
					t.Fatal(errs)
				}
				workflow, _ := parser.ParseWorkflow([]byte(source))
				action := workflow.Jobs["test"].Steps[0].Exec.(*definition.ExecAction)
				if action.Entrypoint == nil || action.Entrypoint.Value != tc.entrypoint || action.Args == nil || action.Args.Value != tc.args {
					t.Fatalf("reserved fields lost: %+v", action)
				}
			})
		}
	}
}

func TestConstantInsertedKeyCollisions(t *testing.T) {
	t.Parallel()
	for _, section := range []string{"env", "with", "matrix"} {
		value := "one"
		if section == "matrix" {
			value = "[one]"
		}
		for _, tc := range []struct {
			name, mapping string
			duplicate     bool
		}{
			{"literal before expression", `{FOO: %s, '${{ insert }}': {"${{ 'foo' }}": %s}}`, true},
			{"expression before literal", `{'${{ insert }}': {"${{ 'foo' }}": %s}, FOO: %s}`, true},
			{"expression sibling", `{"${{ 'FOO' }}": %s, '${{ insert }}': {foo: %s}}`, true},
			{"nested expression", `{FOO: %s, '${{ insert }}': {'${{ insert }}': {"${{ 'foo' }}": %s}}}`, true},
			{"same inserted mapping", `{'${{ insert }}': {FOO: %s, "${{ 'foo' }}": %s}}`, true},
			{"numeric key", `{'42': %s, '${{ insert }}': {'${{ 42 }}': %s}}`, true},
			{"unknown key", `{FOO: %s, '${{ insert }}': {'${{ vars.KEY }}': %s}}`, false},
		} {
			t.Run(section+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				source := insertionSectionWorkflow(section, fmt.Sprintf(tc.mapping, value, value))
				_, errs := parser.ParseWorkflow([]byte(source))
				duplicates := 0
				for _, err := range syntaxErrorsBesideRejectedLiteralInsertions(t, source, section, errs) {
					if strings.Contains(err.Message, "is duplicated") {
						duplicates++
					} else {
						t.Fatalf("unexpected diagnostic: %v", err)
					}
				}
				if (duplicates > 0) != tc.duplicate {
					t.Fatalf("duplicate=%v, want=%v: %v", duplicates > 0, tc.duplicate, errs)
				}
			})
		}
	}
}

func TestDockerConstantInputKeys(t *testing.T) {
	t.Parallel()
	for _, scope := range []string{"with", "insert", "nested"} {
		for _, tc := range []struct{ name, mapping, entrypoint, args, want string }{
			{"empty entrypoint", `{"${{ 'entrypoint' }}": '', args: ''}`, "", "", ""},
			{"constant keys", `{"${{ 'ENTRYPOINT' }}": bash, "${{ 'args' }}": hello}`, "bash", "hello", ""},
			{"unknown key", `{'${{ vars.KEY }}': ''}`, "", "", ""},
			{"key expression checked", `{"${{ case(true, 'entrypoint', missing) }}": bash}`, "", "", `undefined variable "missing"`},
		} {
			t.Run(scope+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				mapping := tc.mapping
				for range map[string]int{"with": 0, "insert": 1, "nested": 2}[scope] {
					mapping = "{'${{ insert }}': " + mapping + "}"
				}
				source := strings.Replace(insertionSectionWorkflow("with", mapping), "example/action@v1", "docker://alpine:3", 1)
				errs := diagnosticsBesideRejectedLiteralInsertions(t, source, "with", lintCredentialsExpressionTest(t, source))
				if tc.want != "" {
					if len(errs) != 1 || !strings.Contains(errs[0].Message, tc.want) {
						t.Fatalf("want %q, got %v", tc.want, errs)
					}
					return
				}
				if len(errs) != 0 {
					t.Fatal(errs)
				}
				workflow, _ := parser.ParseWorkflow([]byte(source))
				action := workflow.Jobs["test"].Steps[0].Exec.(*definition.ExecAction)
				if tc.name == "unknown key" {
					if action.Entrypoint != nil || action.Args != nil {
						t.Fatal("unknown input name was resolved as a reserved field")
					}
				} else if action.Entrypoint == nil || action.Entrypoint.Value != tc.entrypoint || action.Args == nil || action.Args.Value != tc.args {
					t.Fatalf("reserved fields lost: %+v", action)
				}
			})
		}
	}
}

func TestActionInputResolutionAcrossConsumers(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"script", `"${{ 'script' }}"`, `"${{ 'SCRIPT' }}"`, `"${{ format('{0}', 'script') }}"`} {
		for depth := range 3 {
			t.Run(fmt.Sprintf("%s/depth=%d", key, depth), func(t *testing.T) {
				t.Parallel()
				mapping := "{" + key + ": '${{ github.event.issue.title }}'}"
				for range depth {
					mapping = "{'${{ insert }}': " + mapping + "}"
				}
				source := strings.Replace(insertionSectionWorkflow("with", mapping), "example/action@v1", "actions/github-script@v8", 1)
				source = strings.Replace(source, "on: push", "on: issues", 1)
				errs := diagnosticsBesideRejectedLiteralInsertions(t, source, "with", lintCredentialsExpressionTest(t, source))
				if len(errs) != 1 || !strings.Contains(errs[0].Message, "potentially untrusted") {
					t.Fatalf("script injection check missing: %v", errs)
				}
				workflow, _ := parser.ParseWorkflow([]byte(source))
				action := workflow.Jobs["test"].Steps[0].Exec.(*definition.ExecAction)
				names := definition.ResolvedActionInputs(action)
				found, count := false, 0
				for name := range names.KeyedEntries() {
					text, ok := name.ScalarString()
					found = found || ok && strings.EqualFold(text, "script")
					count++
				}
				if !names.Complete() || !found || count != 1 {
					t.Fatalf("metadata resolved different names: %v, complete=%v", count, names.Complete())
				}
				if _, known := definition.ActionInputValue(action, "script"); known {
					t.Fatal("untrusted script value was treated as a constant")
				}
			})
		}
	}
}

func TestActionInputObjectResultsStayData(t *testing.T) {
	t.Parallel()
	for _, mapping := range []string{
		`"${{ fromJSON('{\"script\":\"${{ github.event.issue.title }}\"}') }}"`,
		`{'${{ insert }}': "${{ fromJSON('{\"script\":\"${{ github.event.issue.title }}\"}') }}"}`,
	} {
		source := strings.Replace(insertionSectionWorkflow("with", mapping), "example/action@v1", "actions/github-script@v8", 1)
		if errs := lintCredentialsExpressionTest(t, source); len(errs) != 0 {
			t.Fatalf("evaluated script string interpreted as source: %v", errs)
		}
		workflow, _ := parser.ParseWorkflow([]byte(source))
		action := workflow.Jobs["test"].Steps[0].Exec.(*definition.ExecAction)
		if value, known := definition.ActionInputValue(action, "script"); !known || value != "${{ github.event.issue.title }}" {
			t.Fatalf("resolved value=%q, known=%v", value, known)
		}
	}
}

func TestResolvedMatrixKeysReachConsumers(t *testing.T) {
	t.Parallel()
	for depth := range 3 {
		for _, key := range []string{"${{ 'os' }}", "${{ 'OS' }}", "${{ format('{0}', 'os') }}"} {
			t.Run(fmt.Sprintf("depth=%d/%s", depth, key), func(t *testing.T) {
				t.Parallel()
				matrixValue := fmt.Sprintf("{%q: [ubuntu-latest]}", key)
				for range depth {
					matrixValue = "{'${{ insert }}': " + matrixValue + "}"
				}
				source := "on: push\njobs:\n  test:\n    runs-on: ${{ matrix.os }}\n    strategy:\n      matrix: " + matrixValue + "\n    steps: [{run: echo ok}]\n" + "\npermissions: {}\n"
				if errs := lintMatrixWithKnownRunnerLabels(t, source); len(errs) != 0 {
					t.Fatalf("resolved axis rejected: %v", errs)
				}
				workflow, errs := parser.ParseWorkflow([]byte(source))
				if len(errs) != 0 {
					t.Fatal(errs)
				}
				mapping := workflow.Jobs["test"].Strategy.Matrix
				for range depth {
					mapping = mapping.Insertions[0]
				}
				row := mapping.Rows["os"]
				if row == nil || row.Name == nil || row.Name.Value != key || row.Name.Pos.Line != 6 {
					t.Fatalf("resolved ID or source key lost: %+v", row)
				}
				invalid := strings.Replace(source, "ubuntu-latest", "not-a-runner", 1)
				if errs := lintMatrixWithKnownRunnerLabels(t, invalid); len(errs) != 1 || errs[0].Rule != "runner-label" {
					t.Fatalf("resolved axis bypassed runner validation: %v", errs)
				}
			})
		}
	}
}

func lintMatrixWithKnownRunnerLabels(t *testing.T, source string) []results.Diagnostic {
	t.Helper()
	cfg, err := checking.ConfigurationRules().ParseConfig([]byte("repository: {runners: []}"))
	if err != nil {
		t.Fatal(err)
	}
	options := checking.Options{Tools: registry.Registrations(registry.ToolSelections{"shellcheck": {Command: ""}})}
	sources := []workspace.InputFile{{Path: "workflow.yml", InputPath: "workflow.yml", Content: []byte(source), Config: cfg}}
	result, err := checking.Analyze(t.Context(), options, sources)
	errs, err := testutil.Diagnostics(result, err)
	if err != nil {
		t.Fatal(err)
	}
	return errs
}

func TestUnknownScriptInputNames(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"actions/github-script@v8", "example/action@v1"} {
		for _, key := range []string{"${{ inputs.input-name }}", "${{ vars.NAME }}", "${{ 'github-token' }}"} {
			for depth := range 3 {
				t.Run(fmt.Sprintf("%s/%s/depth=%d", action, key, depth), func(t *testing.T) {
					t.Parallel()
					mapping := fmt.Sprintf("{%q: '${{ github.event.issue.title }}'}", key)
					if key == "${{ 'github-token' }}" {
						mapping = fmt.Sprintf("{script: return, %q: '${{ github.event.issue.title }}'}", key)
					}
					for range depth {
						mapping = "{'${{ insert }}': " + mapping + "}"
					}
					source := strings.Replace(insertionSectionWorkflow("with", mapping), "example/action@v1", action, 1)
					source = strings.Replace(source, "on: push", "on: {issues: {}, workflow_dispatch: {inputs: {input-name: {type: string}}}}", 1)
					errs := diagnosticsBesideRejectedLiteralInsertions(t, source, "with", lintCredentialsExpressionTest(t, source))
					if action == "actions/github-script@v8" && key != "${{ 'github-token' }}" {
						if len(errs) != 1 || !strings.Contains(errs[0].Message, "potentially untrusted") {
							t.Fatalf("unknown script name bypassed injection check: %v", errs)
						}
					} else if len(errs) != 0 {
						t.Fatalf("non-script input checked as executable: %v", errs)
					}
				})
			}
		}
	}
}

func TestMatrixSourceKeyExpressions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ key, want, rule string }{
		{"${{ missing }}", `undefined variable "missing"`, "expression-reference"},
		{"${{ env.NAME }}", `context "env" is not allowed`, "context-availability"},
		{"${{ 1 + }}", "unexpected character", "expression-syntax"},
		{"${{ 'axis' }}", "", ""},
		{"${{ vars.AXIS }}", "", ""},
	} {
		for _, value := range []string{"[one]", `"${{ fromJSON('[\"one\"]') }}"`} {
			for depth := range 3 {
				t.Run(fmt.Sprintf("%s/%s/depth=%d", tc.key, value, depth), func(t *testing.T) {
					t.Parallel()
					matrixValue := fmt.Sprintf("{%q: %s}", tc.key, value)
					for range depth {
						matrixValue = "{'${{ insert }}': " + matrixValue + "}"
					}
					source := "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    strategy:\n      matrix: " + matrixValue + "\n    steps: [{run: echo ok}]\n" + "\npermissions: {}\n"
					errs := lintCredentialsExpressionTest(t, source)
					if tc.want == "" {
						if len(errs) != 0 {
							t.Fatal(errs)
						}
						return
					}
					if len(errs) != 1 || errs[0].Rule != tc.rule || !strings.Contains(errs[0].Message, tc.want) || errs[0].Start.Line != 6 {
						t.Fatalf("want one key diagnostic containing %q at line 6, got %v", tc.want, errs)
					}
				})
			}
		}
	}
}

func TestResolvedEmptyMappingKeys(t *testing.T) {
	t.Parallel()
	for _, section := range []string{"env", "with", "matrix"} {
		value := "one"
		if section == "matrix" {
			value = "[one]"
		}
		for _, key := range []string{"", "${{ '' }}", "${{ format('{0}', '') }}", "${{ null }}", "${{ vars.KEY }}", "${{ 'valid' }}"} {
			for depth := range 3 {
				t.Run(fmt.Sprintf("%s/%s/depth=%d", section, key, depth), func(t *testing.T) {
					t.Parallel()
					mapping := fmt.Sprintf("{%q: %s}", key, value)
					for range depth {
						mapping = "{'${{ insert }}': " + mapping + "}"
					}
					source := insertionSectionWorkflow(section, mapping)
					_, errs := parser.ParseWorkflow([]byte(source))
					errs = syntaxErrorsBesideRejectedLiteralInsertions(t, source, section, errs)
					if key == "${{ vars.KEY }}" || key == "${{ 'valid' }}" {
						if len(errs) != 0 {
							t.Fatal(errs)
						}
						return
					}
					if len(errs) != 1 || errs[0].Message != "string should not be empty" {
						t.Fatalf("want one empty-key diagnostic, got %v", errs)
					}
				})
			}
		}
	}
}

func TestMatrixReservedKeyProvenance(t *testing.T) {
	t.Parallel()
	for _, section := range []string{"include", "exclude"} {
		source := "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    strategy:\n      matrix:\n        axis: [one]\n        \"${{ case(true, '" + section + "', missing) }}\": [{axis: one}]\n    steps: [{run: echo ok}]\n" + "\npermissions: {}\n"
		findings := lintCredentialsExpressionTest(t, source)
		if len(findings) != 1 || !strings.Contains(findings[0].Message, `undefined variable "missing"`) {
			t.Fatalf("%s: %v", section, findings)
		}
	}
}

func TestDynamicMatrixKeyDoesNotInventClosedShape(t *testing.T) {
	t.Parallel()
	source := "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    strategy:\n      matrix:\n        '${{ vars.AXIS }}': [one]\n    steps:\n      - env:\n          VALUE: ${{ matrix.runtime_axis }}\n        run: printf '%s' \"$VALUE\"\npermissions: {}\n"
	findings := lintCredentialsExpressionTest(t, source)
	if len(findings) != 0 {
		t.Fatal(findings)
	}
}
