package workflow_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
)

func TestCacheOperationOfACalledWorkflowIsReportedAtItsCacheStep(t *testing.T) {
	t.Parallel()
	const atTheCacheStep = ".github/workflows/leaf.yml:7:15 cache-operation"
	for _, tc := range []struct {
		name, afterTheCall, afterTheCacheStep, config string
		linted                                        []string
		want                                          []string
	}{
		{name: "every file is linted", linted: []string{"caller.yml", "middle.yml", "leaf.yml"}, want: []string{atTheCacheStep}},
		{name: "only the caller is linted", linted: []string{"caller.yml"}, want: []string{atTheCacheStep}},
		{name: "suppressed at the call", afterTheCall: " # actionlint:ignore cache-operation -- reviewed", linted: []string{"caller.yml", "middle.yml", "leaf.yml"}},
		{name: "suppressed at the cache step", afterTheCacheStep: " # actionlint:ignore cache-operation -- reviewed", linted: []string{"caller.yml", "middle.yml", "leaf.yml"}},
		{name: "suppressed at the cache step of a file that is not linted", afterTheCacheStep: " # actionlint:ignore cache-operation -- reviewed", linted: []string{"caller.yml"}},
		{name: "ignored for the file of the cache step", config: "ignores: [{rule: cache-operation, file: .github/workflows/leaf.yml}]\n", linted: []string{"caller.yml", "middle.yml", "leaf.yml"}},
		{name: "ignored for the caller file", config: "ignores: [{rule: cache-operation, file: .github/workflows/caller.yml}]\n", linted: []string{"caller.yml", "middle.yml", "leaf.yml"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			fixturefiles.Write(t, root, ".git/HEAD", "ref: refs/heads/main\n")
			fixturefiles.Write(t, root, ".github/actionlint.yaml", "tools: {shellcheck: false, ruff: false}\n"+tc.config)
			fixturefiles.Write(t, root, ".github/workflows/caller.yml", "on: push\ncache-mode: read\npermissions: {}\njobs:\n  call:\n    uses: ./.github/workflows/middle.yml"+tc.afterTheCall+"\n")
			fixturefiles.Write(t, root, ".github/workflows/middle.yml", "on: workflow_call\npermissions: {}\njobs:\n  nested:\n    uses: ./.github/workflows/leaf.yml\n")
			fixturefiles.Write(t, root, ".github/workflows/leaf.yml", "on: workflow_call\npermissions: {}\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/cache/save@v5"+tc.afterTheCacheStep+"\n        with: {key: test, path: cache}\n")
			paths := make([]string, len(tc.linted))
			for i, name := range tc.linted {
				paths[i] = filepath.Join(root, ".github", "workflows", name)
			}
			result, err := checking.Check(t.Context(), checking.Options{WorkingDir: root}, checkrequest.Request{Kind: checkrequest.Files, Paths: paths})
			if err != nil {
				t.Fatal(err)
			}
			var reported []string
			for _, diagnostic := range result.Diagnostics {
				reported = append(reported, fmt.Sprintf("%s:%d:%d %s", filepath.ToSlash(diagnostic.Path), diagnostic.Start.Line, diagnostic.Start.Column, diagnostic.Rule))
			}
			if !slices.Equal(reported, tc.want) {
				t.Fatalf("got %q, want %q", reported, tc.want)
			}
		})
	}
}
