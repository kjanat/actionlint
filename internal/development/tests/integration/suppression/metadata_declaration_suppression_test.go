package suppression_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
)

func TestLocalActionDeclarationSuppressionCoversWorkflowCallSite(t *testing.T) {
	t.Parallel()
	const metadata = `name: inner
description: test
branding:
  icon: not-an-icon%s
inputs:
  1bad:%s
    description: bad
outputs:
  bad.out:%s
    description: no value
runs:
  using: composite
  steps:
    - run: echo ok
      shell: bash
`
	suppressed := []any{
		" # actionlint:ignore action-branding",
		" # ignore[id/invalid-input-id]",
		" # ignore[id/invalid-output-id, syntax-check/missing-field]",
	}
	unsuppressed := []any{"", "", ""}
	for _, tc := range []struct {
		name               string
		directives         []any
		callSiteDirective  string
		includeMetadata    bool
		wantFindingsInPath string
	}{
		{"workflow only, action directives", suppressed, "", false, ""},
		{"workflow and action, action directives", suppressed, "", true, ""},
		{"workflow only, call site directive", unsuppressed, " # ignore[action-branding, id, syntax-check]", false, ""},
		{"workflow only, no directives", unsuppressed, "", false, filepath.Join("inner", "action.yml")},
		{"workflow and action, no directives", unsuppressed, "", true, filepath.Join("inner", "action.yml")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, _ := testutil.ExecutableFixture(t, "shellcheck")
			fixturefiles.Write(t, root, ".github/actionlint.yaml", "tools: {shellcheck: false, ruff: false}\n")
			action := fixturefiles.Write(t, root, "inner/action.yml", fmt.Sprintf(metadata, tc.directives...))
			workflow := fixturefiles.Write(t, root, ".github/workflows/ci.yml", "on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v6\n      - uses: ./inner"+tc.callSiteDirective+"\n")
			paths := []string{workflow}
			if tc.includeMetadata {
				paths = append(paths, action)
			}
			result, err := checking.Check(t.Context(), checking.Options{WorkingDir: root}, checkrequest.Request{Kind: checkrequest.Files, Paths: paths})
			if err != nil {
				t.Fatal(err)
			}
			reported := make([]string, 0, len(result.Diagnostics))
			for _, diagnostic := range result.Diagnostics {
				reported = append(reported, fmt.Sprintf("%s:%d %s/%s", diagnostic.Path, diagnostic.Start.Line, diagnostic.Rule, diagnostic.Code))
			}
			if tc.wantFindingsInPath == "" {
				if len(reported) != 0 {
					t.Fatalf("want no diagnostics, got %q", reported)
				}
				return
			}
			want := map[string]bool{"action-branding": true, "id/invalid-input-id": true, "id/invalid-output-id": true, "syntax-check/missing-field": true}
			for _, diagnostic := range result.Diagnostics {
				selector := diagnostic.Rule
				if diagnostic.Code != "" && diagnostic.Rule != "action-branding" {
					selector += "/" + diagnostic.Code
				}
				if !want[selector] || diagnostic.Path != tc.wantFindingsInPath {
					t.Fatalf("unexpected diagnostic in %q", reported)
				}
				delete(want, selector)
			}
			if len(want) != 0 {
				t.Fatalf("missing %v in %q", want, reported)
			}
		})
	}
}

func TestNestedLocalActionCallSiteSuppressionCoversInnerDeclarationFinding(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, config, outerDirective string
		want                         []string
	}{
		{"no suppression", "", "", []string{filepath.Join("inner", "action.yml") + ":3 syntax-check/missing-field"}},
		{"inline suppression at outer call site", "", " # ignore[syntax-check]", nil},
		{"configured ignore of outer action", "ignores: [{rule: syntax-check, file: outer/action.yml}]\n", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, _ := testutil.ExecutableFixture(t, "shellcheck")
			fixturefiles.Write(t, root, ".github/actionlint.yaml", "tools: {shellcheck: false, ruff: false}\nlint: {rules: {disable: [workspace-relative-uses]}}\n"+tc.config)
			fixturefiles.Write(t, root, "inner/action.yml", "name: inner\nruns:\n  using: composite\n")
			fixturefiles.Write(t, root, "outer/action.yml", "name: outer\ndescription: test\nruns:\n  using: composite\n  steps:\n    - uses: ./inner"+tc.outerDirective+"\n")
			workflow := fixturefiles.Write(t, root, ".github/workflows/ci.yml", "on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v6\n      - uses: ./outer\n")
			result, err := checking.Check(t.Context(), checking.Options{WorkingDir: root}, checkrequest.Request{Kind: checkrequest.Files, Paths: []string{workflow}})
			if err != nil {
				t.Fatal(err)
			}
			reported := make([]string, 0, len(result.Diagnostics))
			for _, diagnostic := range result.Diagnostics {
				reported = append(reported, fmt.Sprintf("%s:%d %s/%s", diagnostic.Path, diagnostic.Start.Line, diagnostic.Rule, diagnostic.Code))
			}
			if !slices.Equal(reported, tc.want) {
				t.Fatalf("got %q, want %q", reported, tc.want)
			}
		})
	}
}

func TestDeclarationSuppressionIsUsedWhenTheActionFileDisablesTheRule(t *testing.T) {
	t.Parallel()
	const metadata = `name: inner
description: test
inputs:
  1bad: # ignore[id/invalid-input-id]
    description: bad
runs:
  using: composite
  steps:
    - run: echo ok
      shell: bash
`
	root, _ := testutil.ExecutableFixture(t, "shellcheck")
	fixturefiles.Write(t, root, ".github/actionlint.yaml", "tools: {shellcheck: false, ruff: false}\noverrides: [{includes: ['inner/**'], lint: {rules: {disable: [id]}}}]\n")
	action := fixturefiles.Write(t, root, "inner/action.yml", metadata)
	workflow := fixturefiles.Write(t, root, ".github/workflows/ci.yml", "on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v6\n      - uses: ./inner\n")
	result, err := checking.Check(t.Context(), checking.Options{WorkingDir: root}, checkrequest.Request{Kind: checkrequest.Files, Paths: []string{workflow, action}})
	if err != nil {
		t.Fatal(err)
	}
	reported := make([]string, 0, len(result.Diagnostics))
	for _, diagnostic := range result.Diagnostics {
		reported = append(reported, fmt.Sprintf("%s:%d %s/%s %s", diagnostic.Path, diagnostic.Start.Line, diagnostic.Rule, diagnostic.Code, diagnostic.Message))
	}
	if len(reported) != 0 {
		t.Fatalf("want no diagnostics, got %q", reported)
	}
}

func TestDeclarationCodeSelectorKeepsItsPolicyReport(t *testing.T) {
	t.Parallel()
	const metadata = `name: inner
description: test
inputs:
  1bad: # ignore[%s]
    description: bad
runs:
  using: composite
  steps:
    - run: echo ok
      shell: bash
`
	for _, tc := range []struct {
		name, selector, report string
		want                   []string
	}{
		{"code selector, suppression reported", "invalid-input-id", "suppression", []string{filepath.Join("inner", "action.yml") + ":4 forbidden-suppression inline suppression of invalid-input-id is disallowed by policy.forbidden-suppression"}},
		{"rule and code selector, suppression reported", "id/invalid-input-id", "suppression", []string{filepath.Join("inner", "action.yml") + ":4 forbidden-suppression inline suppression of id/invalid-input-id is disallowed by policy.forbidden-suppression"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, _ := testutil.ExecutableFixture(t, "shellcheck")
			fixturefiles.Write(t, root, ".github/actionlint.yaml", "tools: {shellcheck: false, ruff: false}\npolicy: {disallow-suppressions: {report: "+tc.report+"}}\n")
			fixturefiles.Write(t, root, "inner/action.yml", fmt.Sprintf(metadata, tc.selector))
			workflow := fixturefiles.Write(t, root, ".github/workflows/ci.yml", "on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v6\n      - uses: ./inner\n")
			result, err := checking.Check(t.Context(), checking.Options{WorkingDir: root}, checkrequest.Request{Kind: checkrequest.Files, Paths: []string{workflow}})
			if err != nil {
				t.Fatal(err)
			}
			reported := make([]string, 0, len(result.Diagnostics))
			for _, diagnostic := range result.Diagnostics {
				reported = append(reported, fmt.Sprintf("%s:%d %s %s", diagnostic.Path, diagnostic.Start.Line, diagnostic.Rule, diagnostic.Message))
			}
			if !slices.Equal(reported, tc.want) {
				t.Fatalf("got %q, want %q", reported, tc.want)
			}
		})
	}
}
