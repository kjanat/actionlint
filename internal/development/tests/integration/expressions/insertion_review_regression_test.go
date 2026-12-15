package expressions_test

import (
	"fmt"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
)

func TestInsertedUnknownMatrixAxisKeepsKnownProperties(t *testing.T) {
	t.Parallel()
	for depth := range 3 {
		t.Run(fmt.Sprintf("depth=%d", depth), func(t *testing.T) {
			t.Parallel()
			matrix := `{'${{ vars.AXIS }}': [ubuntu-latest], count: [1]}`
			for range depth {
				matrix = "{'${{ insert }}': " + matrix + "}"
			}
			source := "on: push\njobs:\n  test:\n    runs-on: ${{ matrix.os }}\n    strategy:\n      matrix: " + matrix + "\n    steps: [{run: echo ok}]\n" + "\npermissions: {}\n"
			if errs := lintCredentialsExpressionTest(t, source); len(errs) != 0 {
				t.Fatalf("unknown axis rejected: %v", errs)
			}
		})
	}
	for _, insertion := range []string{
		`{'${{ vars.AXIS }}': [ubuntu-latest], known: [one]}`,
		`{'${{ insert }}': {'${{ vars.AXIS }}': [ubuntu-latest]}, known: [one]}`,
	} {
		source := "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    strategy:\n      matrix:\n        '${{ insert }}': " + insertion + "\n    steps:\n      - env:\n          OS: ${{ matrix.os }}\n          KNOWN: ${{ matrix.known }}\n        run: printf '%s %s' \"$OS\" \"$KNOWN\"\n" + "\npermissions: {}\n"
		if findings := lintCredentialsExpressionTest(t, source); len(findings) != 0 {
			t.Fatalf("dynamic insertion rejected: %v", findings)
		}
	}
}

func TestActionMetadataDuplicatesAcrossInsertions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		value                       string
		duplicates, rejectedMapping int
	}{
		{`{FOO: one, '${{ insert }}': "${{ fromJSON('{\"foo\":\"two\"}') }}"}`, 1, 0},
		{`{'${{ insert }}': "${{ fromJSON('{\"foo\":\"one\"}') }}", FOO: two}`, 1, 0},
		{`{'${{ insert }}': "${{ fromJSON('{\"foo\":\"one\"}') }}", '${{ insert }}': "${{ fromJSON('{\"FOO\":\"two\"}') }}"}`, 1, 0},
		{`{FOO: one, '${{ insert }}': {FOO: two}}`, 0, 1},
		{`{FOO: one, '${{ insert }}': {'${{ insert }}': {foo: two}}}`, 0, 1},
		{`{FOO: one, '${{ insert }}': {"${{ 'foo' }}": two}}`, 0, 1},
	} {
		value := tc.value
		source := "name: test\ndescription: test\nruns:\n  using: composite\n  steps:\n    - shell: bash\n      run: echo ok\n      env: " + value + "\n"
		result, err := checking.Analyze(t.Context(), checking.Options{}, []workspace.InputFile{{Path: "action.yml", Content: []byte(source)}})
		if err != nil {
			t.Fatal(err)
		}
		duplicates, rejectedMapping := 0, 0
		for _, finding := range result.Diagnostics {
			switch {
			case strings.Contains(finding.Message, "duplicate key"):
				duplicates++
			case finding.Message == `"${{ insert }}" takes an expression, and the runner fails the step that uses the action for a mapping at "runs.steps[0].env" in action metadata`:
				rejectedMapping++
			default:
				t.Fatalf("mapping %s: unexpected finding %+v", value, finding)
			}
		}
		if duplicates != tc.duplicates || rejectedMapping != tc.rejectedMapping {
			t.Fatalf("mapping %s: want %d duplicates and %d rejected mappings, got %+v", value, tc.duplicates, tc.rejectedMapping, result.Diagnostics)
		}
	}
}
