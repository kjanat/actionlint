package expressions_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
)

const shellFragmentFormatterAction = `name: Format
description: Run the formatter with caller-provided flags
inputs:
  extraArgs:
    description: Shell fragment containing additional formatter flags
    default: ''
runs:
  using: composite
  steps:
    - shell: bash
      run: npx -y formatter ${{ inputs.extraArgs }}
`

const flagForwardingOuterAction = `name: Outer
description: Forward formatter flags
inputs:
  flags:
    description: formatter flags
runs:
  using: composite
  steps:
    - uses: ./.github/actions/format
      with:
        extraArgs: %s
`

const (
	unknownCallerScriptInterpolation  = "error: interpolated value may contain characters that change script syntax"
	literalCallerScriptInterpolation  = `warning: a calling step passes literal text to "inputs.extraArgs"`
	scriptInterpolationActionLocation = ".github/actions/format/action.yml:11:33"
)

func callerWorkflow(steps string) string {
	return "on: pull_request\npermissions: {}\njobs:\n  format:\n    runs-on: ubuntu-latest\n    steps:\n      " + strings.ReplaceAll(steps, "\n", "\n      ") + "\n"
}

func scriptInterpolationFindingsByCaller(t *testing.T, files map[string]string, checkedPaths ...string) []string {
	t.Helper()
	root, _ := testutil.ExecutableFixture(t, "shellcheck")
	if _, configured := files[".github/actionlint.yaml"]; !configured {
		fixturefiles.Write(t, root, ".github/actionlint.yaml", "tools: {shellcheck: false, ruff: false}\n")
	}
	for name, content := range files {
		fixturefiles.Write(t, root, name, content)
	}
	paths := make([]string, 0, len(checkedPaths))
	for _, path := range checkedPaths {
		paths = append(paths, filepath.Join(root, filepath.FromSlash(path)))
	}
	result, err := checking.Check(t.Context(), checking.Options{WorkingDir: root}, checkrequest.Request{Kind: checkrequest.Files, Paths: paths})
	if err != nil {
		t.Fatal(err)
	}
	findings := []string{}
	for _, diagnostic := range result.Diagnostics {
		location := fmt.Sprintf("%s:%d:%d", filepath.ToSlash(diagnostic.Path), diagnostic.Start.Line, diagnostic.Start.Column)
		if diagnostic.Rule != "script-interpolation" || diagnostic.Code != "unknown-script-value" || location != scriptInterpolationActionLocation {
			t.Fatalf("unexpected diagnostic at %s: %s/%s %s", location, diagnostic.Rule, diagnostic.Code, diagnostic.Message)
		}
		findings = append(findings, string(diagnostic.Severity.Effective())+": "+diagnostic.Message)
	}
	slices.Sort(findings)
	return findings
}

func assertScriptInterpolationFindings(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d findings %q, want %q", len(got), got, want)
	}
	for i := range want {
		if !strings.HasPrefix(got[i], want[i]) {
			t.Fatalf("finding %d is %q, want prefix %q; all findings %q", i, got[i], want[i], got)
		}
	}
}

func TestCallerSuppliedLiteralLowersCompositeScriptInterpolationToWarning(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, steps string
		want        []string
	}{
		{"literal", "- uses: ./.github/actions/format\n  with:\n    extraArgs: --check", []string{literalCallerScriptInterpolation}},
		{"literal under input name in other case", "- uses: ./.github/actions/format\n  with:\n    EXTRAARGS: --check", []string{literalCallerScriptInterpolation}},
		{"quoted literal with shell syntax", "- uses: ./.github/actions/format\n  with:\n    extraArgs: '--check; echo done'", []string{literalCallerScriptInterpolation}},
		{"untrusted event data", "- uses: ./.github/actions/format\n  with:\n    extraArgs: ${{ github.event.pull_request.title }}", []string{unknownCallerScriptInterpolation}},
		{"trusted context", "- uses: ./.github/actions/format\n  with:\n    extraArgs: ${{ github.sha }}", []string{unknownCallerScriptInterpolation}},
		{"literal joined with expression", "- uses: ./.github/actions/format\n  with:\n    extraArgs: --check ${{ github.sha }}", []string{unknownCallerScriptInterpolation}},
		{"literal expression", "- uses: ./.github/actions/format\n  with:\n    extraArgs: ${{ '--check' }}", []string{unknownCallerScriptInterpolation}},
		{"omitted input", "- uses: ./.github/actions/format", []string{unknownCallerScriptInterpolation}},
		{"input mapping expression", "- uses: ./.github/actions/format\n  with: ${{ fromJSON('{\"extraArgs\":\"--check\"}') }}", []string{unknownCallerScriptInterpolation}},
		{"one unsafe caller among safe callers", "- uses: ./.github/actions/format\n  with:\n    extraArgs: --check\n- uses: ./.github/actions/format\n  with:\n    extraArgs: ${{ github.event.pull_request.title }}\n- uses: ./.github/actions/format\n  with:\n    extraArgs: --verbose", []string{unknownCallerScriptInterpolation, literalCallerScriptInterpolation}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := scriptInterpolationFindingsByCaller(t, map[string]string{
				".github/actions/format/action.yml": shellFragmentFormatterAction,
				".github/workflows/caller.yml":      callerWorkflow(tc.steps),
			}, ".github/workflows/caller.yml")
			assertScriptInterpolationFindings(t, got, tc.want...)
		})
	}
}

func TestCallerSuppliedLiteralFollowsCompositeInputForwarding(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, forwarded, outerCall string
		want                       []string
	}{
		{"forwarded literal", "${{ inputs.flags }}", "- uses: ./.github/actions/outer\n  with:\n    flags: --check", []string{literalCallerScriptInterpolation}},
		{"forwarded untrusted event data", "${{ inputs.flags }}", "- uses: ./.github/actions/outer\n  with:\n    flags: ${{ github.event.pull_request.title }}", []string{unknownCallerScriptInterpolation}},
		{"forwarded omitted input", "${{ inputs.flags }}", "- uses: ./.github/actions/outer", []string{unknownCallerScriptInterpolation}},
		{"forwarded literal with appended text", "${{ inputs.flags }} --verbose", "- uses: ./.github/actions/outer\n  with:\n    flags: --check", []string{unknownCallerScriptInterpolation}},
		{"literal inside outer action", "--check", "- uses: ./.github/actions/outer\n  with:\n    flags: ${{ github.event.pull_request.title }}", []string{literalCallerScriptInterpolation}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := scriptInterpolationFindingsByCaller(t, map[string]string{
				".github/actions/format/action.yml": shellFragmentFormatterAction,
				".github/actions/outer/action.yml":  fmt.Sprintf(flagForwardingOuterAction, tc.forwarded),
				".github/workflows/caller.yml":      callerWorkflow(tc.outerCall),
			}, ".github/workflows/caller.yml")
			assertScriptInterpolationFindings(t, got, tc.want...)
		})
	}
}

func TestCallerSuppliedLiteralThroughReusableWorkflowKeepsError(t *testing.T) {
	t.Parallel()
	reusable := "on:\n  workflow_call:\n    inputs:\n      flags:\n        type: string\n        required: true\npermissions: {}\njobs:\n  format:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: ./.github/actions/format\n        with:\n          extraArgs: ${{ inputs.flags }}\n"
	caller := "on: push\npermissions: {}\njobs:\n  call:\n    uses: ./.github/workflows/reusable.yml\n    with:\n      flags: --check\n"
	got := scriptInterpolationFindingsByCaller(t, map[string]string{
		".github/actions/format/action.yml": shellFragmentFormatterAction,
		".github/workflows/reusable.yml":    reusable,
		".github/workflows/caller.yml":      caller,
	}, ".github/workflows/caller.yml", ".github/workflows/reusable.yml")
	assertScriptInterpolationFindings(t, got, unknownCallerScriptInterpolation)
}

func TestStandaloneActionKeepsErrorBesideLiteralCaller(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		".github/actions/format/action.yml": shellFragmentFormatterAction,
		".github/workflows/caller.yml":      callerWorkflow("- uses: ./.github/actions/format\n  with:\n    extraArgs: --check"),
	}
	t.Run("action alone", func(t *testing.T) {
		t.Parallel()
		got := scriptInterpolationFindingsByCaller(t, files, ".github/actions/format/action.yml")
		assertScriptInterpolationFindings(t, got, unknownCallerScriptInterpolation)
	})
	t.Run("action and literal caller", func(t *testing.T) {
		t.Parallel()
		got := scriptInterpolationFindingsByCaller(t, files, ".github/actions/format/action.yml", ".github/workflows/caller.yml")
		assertScriptInterpolationFindings(t, got, unknownCallerScriptInterpolation, literalCallerScriptInterpolation)
	})
}

func TestCallerSuppliedLiteralLeavesReferenceInsideLargerExpressionAnError(t *testing.T) {
	t.Parallel()
	got := scriptInterpolationFindingsByCaller(t, map[string]string{
		".github/actions/format/action.yml": strings.Replace(shellFragmentFormatterAction, "${{ inputs.extraArgs }}", "${{ format('{0}', inputs.extraArgs) }}", 1),
		".github/workflows/caller.yml":      callerWorkflow("- uses: ./.github/actions/format\n  with:\n    extraArgs: --check"),
	}, ".github/workflows/caller.yml")
	assertScriptInterpolationFindings(t, got, unknownCallerScriptInterpolation)
}

func TestConfiguredScriptInterpolationLevelOverridesLiteralCallerWarning(t *testing.T) {
	t.Parallel()
	got := scriptInterpolationFindingsByCaller(t, map[string]string{
		".github/actionlint.yaml":           "tools: {shellcheck: false, ruff: false}\nlint: {rules: {correctness: {script-interpolation: {level: error}}}}\n",
		".github/actions/format/action.yml": shellFragmentFormatterAction,
		".github/workflows/caller.yml":      callerWorkflow("- uses: ./.github/actions/format\n  with:\n    extraArgs: --check"),
	}, ".github/workflows/caller.yml")
	assertScriptInterpolationFindings(t, got, "error: a calling step passes literal text")
}
