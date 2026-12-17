package workflow_test

import (
	"path/filepath"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
)

// https://github.com/kjanat/actionlint-rs/actions/runs/50150877100
// https://github.com/kjanat/actionlint-rs/actions/runs/50150877359
func TestNumberInputBeyondTheFloatRangeInACallNeverRunsTheCalledJob(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		value string
		want  []string
	}{
		{digitsBeyondTheFloatRange, []string{`.github/workflows/caller.yml:7:10: input "n" of reusable workflow "./.github/workflows/callee.yml" gets a number beyond the float range, and the called job never runs a step [expression]`}},
		{"5", nil},
	} {
		root := t.TempDir()
		fixturefiles.Write(t, root, ".github/workflows/callee.yml", "on:\n  workflow_call:\n    inputs:\n      n:\n        type: number\n        required: true\npermissions: {}\njobs:\n  callee:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo\n")
		fixturefiles.Write(t, root, ".github/workflows/caller.yml", "on: push\npermissions: {}\njobs:\n  call:\n    uses: ./.github/workflows/callee.yml\n    with:\n      n: "+tc.value+"\n")
		result, err := checking.Check(t.Context(), checking.Options{WorkingDir: root}, checkrequest.Request{Kind: checkrequest.Files, Paths: []string{filepath.Join(root, ".github", "workflows", "caller.yml")}})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, diagnostic := range result.Diagnostics {
			diagnostic.Path = filepath.ToSlash(diagnostic.Path)
			got = append(got, formatDiagnostic(diagnostic.Diagnostic))
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("findings differ\n got: %q\nwant: %q", got, tc.want)
		}
	}
}
