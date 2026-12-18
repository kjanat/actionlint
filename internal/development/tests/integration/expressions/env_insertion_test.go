package expressions_test

import (
	"fmt"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"
)

func TestEnvironmentMappingInsertions(t *testing.T) {
	t.Parallel()
	for _, scope := range []struct{ name, source string }{
		{"workflow", "env:\n  BASE: keep\n  ${{ insert }}: %s\njobs:\n  check:\n    runs-on: ubuntu-latest\n    steps: [{run: echo ok}]\n"},
		{"job", "jobs:\n  check:\n    runs-on: ubuntu-latest\n    env:\n      BASE: keep\n      ${{ insert }}: %s\n    steps: [{run: echo ok}]\n"},
		{"step", "jobs:\n  check:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ok\n        env:\n          BASE: keep\n          ${{ insert }}: %s\n"},
		{"container", "jobs:\n  check:\n    runs-on: ubuntu-latest\n    container:\n      image: node:24\n      env:\n        BASE: keep\n        ${{ insert }}: %s\n    steps: [{run: echo ok}]\n"},
		{"service", "jobs:\n  check:\n    runs-on: ubuntu-latest\n    services:\n      database:\n        image: postgres:17\n        env:\n          BASE: keep\n          ${{ insert }}: %s\n    steps: [{run: echo ok}]\n"},
	} {
		for _, tc := range []struct{ name, value, want string }{
			{"unknown object", "${{ fromJSON(vars.GIT) }}", ""},
			{"known object", `${{ fromJSON('{"NAME":"value","NUMBER":42,"BOOL":false,"EMPTY":null}') }}`, ""},
			{"empty object expression", "${{ fromJSON('{}') }}", ""},
			{"empty literal object", "{}", ""},
			{"literal mapping", "{VALUE: '${{ github.repository }}'}", ""},
			{"nested insertion", "{'${{ insert }}': {VALUE: '${{ github.repository }}'}}", ""},
			{"literal expression result", `${{ fromJSON('{"VALUE":"${{ missing }}"}') }}`, ""},
			{"array expression", "${{ fromJSON('[]') }}", "env must be object but found array"},
			{"scalar expression", "${{ 'value' }}", "env must be object but found string"},
			{"invalid inserted value", `${{ fromJSON('{"VALUE":[]}') }}`, "env.VALUE must be string but found array"},
			{"undefined source", "${{ fromJSON(missing.VALUE) }}", `undefined variable "missing"`},
			{"undefined inserted expression", "{VALUE: '${{ missing }}'}", `undefined variable "missing"`},
			{"invalid inserted name", "{'BAD NAME': value}", `environment variable name "BAD NAME" is invalid`},
			{"invalid constant key", `{"${{ 'BAD NAME' }}": value}`, `environment variable name "BAD NAME" is invalid`},
			{"invalid formatted key", `{"${{ format('{0} {1}', 'BAD', 'NAME') }}": value}`, `environment variable name "BAD NAME" is invalid`},
			{"invalid nested constant key", `{'${{ insert }}': {"${{ 'BAD NAME' }}": value}}`, `environment variable name "BAD NAME" is invalid`},
			{"valid constant key", `{"${{ 'GOOD_NAME' }}": value}`, ""},
			{"unknown key", `{"${{ vars.NAME }}": value}`, ""},
			{"invalid expression name", `${{ fromJSON('{"BAD NAME":"value"}') }}`, `environment variable name "BAD NAME" is invalid`},
			{"invalid tab in expression name", `${{ fromJSON('{"BAD\tNAME":"value"}') }}`, `environment variable name "BAD\tNAME" is invalid`},
			{"lowercase expression name", `${{ fromJSON('{"text":"value"}') }}`, ""},
			{"invalid nested expression name", `{'${{ insert }}': "${{ fromJSON('{\"BAD NAME\":\"value\"}') }}"}`, `environment variable name "BAD NAME" is invalid`},
			{"rejected literal array", "[]", ""},
		} {
			t.Run(scope.name+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				source := "on: push\n" + fmt.Sprintf(scope.source, tc.value) + "permissions: {}\n"
				errs := diagnosticsBesideRejectedLiteralInsertions(t, source, "env", lintCredentialsExpressionTest(t, source))
				if tc.want == "" {
					if len(errs) != 0 {
						t.Fatalf("unexpected diagnostics: %v", errs)
					}
				} else if len(errs) != 1 || !strings.Contains(errs[0].Message, tc.want) {
					t.Fatalf("want one diagnostic containing %q, got %v", tc.want, errs)
				}
			})
		}
	}
}

func TestEnvironmentInsertionDirectiveBoundary(t *testing.T) {
	t.Parallel()
	const source = `on: push
jobs:
  check:
    runs-on: ubuntu-latest
    steps:
      - run: echo ok
        env:
          %s: %s
permissions: {}
`
	for _, tc := range []struct{ name, key, value, want string }{
		{"compact", "${{insert}}", "${{ fromJSON(vars.GIT) }}", ""},
		{"ordinary uppercase identifier", "${{ INSERT }}", "plain", `undefined variable "INSERT"`},
		{"extra whitespace", "'  ${{  insert  }}  '", "${{ fromJSON(vars.GIT) }}", ""},
		{"literal key expression", "${{ 'insert' }}", "plain", ""},
		{"ordinary dynamic key", "${{ vars.NAME }}", "plain", ""},
		{"ordinary value", "VALUE", "${{ insert }}", `undefined variable "insert"`},
		{"property access", "${{ insert.VALUE }}", "plain", `undefined variable "insert"`},
		{"interpolation", "PREFIX_${{ insert }}", "plain", `undefined variable "insert"`},
		{"multiple expressions", "'${{ insert }}${{ vars.NAME }}'", "plain", `undefined variable "insert"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			errs := lintCredentialsExpressionTest(t, fmt.Sprintf(source, tc.key, tc.value))
			if tc.want == "" {
				if len(errs) != 0 {
					t.Fatalf("unexpected diagnostics: %v", errs)
				}
			} else if len(errs) != 1 || !strings.Contains(errs[0].Message, tc.want) {
				t.Fatalf("want one diagnostic containing %q, got %v", tc.want, errs)
			}
		})
	}
}

func TestEnvironmentInsertionAvailabilityAndPosition(t *testing.T) {
	t.Parallel()
	const source = `on: push
env:
  ${{ insert }}: ${{ fromJSON(env.DATA) }}
jobs:
  check:
    runs-on: ubuntu-latest
    steps: [{run: echo ok}]
permissions: {}
`
	errs := lintCredentialsExpressionTest(t, source)
	if len(errs) != 1 || !strings.Contains(errs[0].Message, `context "env" is not allowed`) || errs[0].Start.Line != 3 || errs[0].Start.Column != 31 {
		t.Fatalf("context restriction or source position lost: %v", errs)
	}
}

func TestEnvironmentInsertionAliases(t *testing.T) {
	t.Parallel()
	const source = `on: push
env: &shared
  SHARED: value
jobs:
  check:
    runs-on: ubuntu-latest
    steps:
      - run: echo ok
        env:
          ${{ insert }}: *shared
permissions: {}
`
	errs := lintCredentialsExpressionTest(t, source)
	if len(errs) != 1 || errs[0].Rule != "syntax-check" || errs[0].Message != `"${{ insert }}" in "env" section takes an expression, and GitHub rejects a mapping here` || errs[0].Start.Line != 2 || errs[0].Start.Column != 6 {
		t.Fatalf("want the aliased mapping rejected at its anchor, got %v", errs)
	}
	_, syntaxErrors := parser.ParseWorkflow([]byte(`on: push
env: &recursive
  ${{ insert }}: *recursive
jobs:
  check:
    runs-on: ubuntu-latest
    steps: [{run: echo ok}]
permissions: {}
`))
	for _, err := range syntaxErrors {
		if strings.Contains(err.Message, "recursive alias") {
			return
		}
	}
	t.Fatalf("recursive alias was not rejected: %v", syntaxErrors)
}
