package workflow_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/results"
)

const excessiveMacOSRunnerUsageEnabled = "lint: {rules: {conventions: {excessive-macos-runner-usage: on}}}"

func excessiveMacOSRunnerUsageFindings(t *testing.T, source, config string) []results.Diagnostic {
	t.Helper()
	var findings []results.Diagnostic
	for _, finding := range testutil.WorkflowDiagnostics(t, source, config) {
		if finding.Rule == "excessive-macos-runner-usage" {
			findings = append(findings, finding)
		}
	}
	return findings
}

func excessiveMacOSRunnerUsageSummary(findings []results.Diagnostic) []string {
	summary := make([]string, 0, len(findings))
	for _, finding := range findings {
		summary = append(summary, fmt.Sprintf("%d:%s:%s", finding.Start.Line, finding.Severity, finding.Code))
	}
	return summary
}

func TestExcessiveMacOSRunnerUsage(t *testing.T) {
	t.Parallel()
	const steps = "    steps:\n      - run: echo ok\n"
	const macOSMatrix = "    strategy:\n      matrix:\n        os: [macos-15, macos-26]\n    runs-on: ${{ matrix.os }}\n" + steps
	const sixMacOSJobs = "    strategy:\n      matrix:\n        os: [macos-15, macos-26]\n        go: ['1.24', '1.25', '1.26']\n    runs-on: ${{ matrix.os }}\n" + steps
	const cancel = "concurrency:\n  group: ${{ github.workflow }}-${{ github.event.pull_request.number || github.ref }}\n  cancel-in-progress: true\n"
	for _, tc := range []struct {
		name, source string
		want         []string
	}{
		{"single macOS release job", "on: {push: {tags: ['v*']}}\npermissions: {}\njobs:\n  release:\n    runs-on: macos-15\n" + steps, nil},
		{"single macOS pull request job", "on: pull_request\npermissions: {}\njobs:\n  test:\n    runs-on: macos-15\n" + steps, nil},
		{"two macOS labels and three Go versions on pull requests", "on: pull_request\npermissions: {}\njobs:\n  test:\n" + sixMacOSJobs, []string{"1:warning:superseded-pull-request-runs", "6:error:matrix-above-macos-job-limit"}},
		{"two macOS pull request jobs", "on: pull_request\npermissions: {}\njobs:\n  test:\n" + macOSMatrix, []string{"1:warning:superseded-pull-request-runs"}},
		{"macOS jobs counted across jobs", "on:\n  pull_request:\npermissions: {}\njobs:\n  build:\n    runs-on: macos-15\n" + steps + "  test:\n    runs-on: macos-26\n" + steps, []string{"2:warning:superseded-pull-request-runs"}},
		{"self-hosted macOS jobs", "on: pull_request\npermissions: {}\njobs:\n  test:\n    strategy:\n      matrix:\n        n: [1, 2, 3, 4, 5, 6]\n    runs-on: [self-hosted, macOS, ARM64]\n" + steps, nil},
		{"runner choice between operating systems", "on: [pull_request, workflow_dispatch]\npermissions: {}\njobs:\n  test:\n    strategy:\n      matrix:\n        n: [1, 2, 3]\n    runs-on: ${{ github.event_name == 'workflow_dispatch' && 'macos-15' || 'ubuntu-latest' }}\n" + steps, nil},
		{"runner choice between macOS labels", "on: [pull_request, workflow_dispatch]\npermissions: {}\njobs:\n  test:\n    strategy:\n      matrix:\n        n: [1, 2, 3]\n    runs-on: ${{ github.event_name == 'workflow_dispatch' && 'macos-15' || 'macos-26' }}\n" + steps, []string{"1:warning:superseded-pull-request-runs"}},
		{"matrix object property", "on: pull_request\npermissions: {}\njobs:\n  test:\n    strategy:\n      matrix:\n        cfg:\n          - {runner: macos-15, arch: arm64}\n          - {runner: macos-26, arch: arm64}\n          - {runner: macos-15-intel, arch: x64}\n        v: [1, 2]\n    runs-on: ${{ matrix.cfg.runner }}\n" + steps, []string{"1:warning:superseded-pull-request-runs", "6:error:matrix-above-macos-job-limit"}},
		{"matrix expression choosing the label", "on: pull_request\npermissions: {}\njobs:\n  test:\n    strategy:\n      matrix:\n        mac: [true, false]\n    runs-on: ${{ matrix.mac && 'macos-15' || 'ubuntu-latest' }}\n" + steps, nil},
		{"matrix expression choosing macOS labels", "on: pull_request\npermissions: {}\njobs:\n  test:\n    strategy:\n      matrix:\n        intel: [true, false]\n    runs-on: ${{ matrix.intel && 'macos-15-intel' || 'macos-15' }}\n" + steps, []string{"1:warning:superseded-pull-request-runs"}},
		{"cancellation constant false", "on: pull_request\npermissions: {}\nconcurrency:\n  group: ${{ github.workflow }}-${{ github.ref }}\n  cancel-in-progress: ${{ false }}\njobs:\n  test:\n" + macOSMatrix, []string{"1:warning:superseded-pull-request-runs"}},
		{"run-dependent cancellation", "on: pull_request\npermissions: {}\nconcurrency:\n  group: ci-${{ github.ref }}\n  cancel-in-progress: ${{ github.run_number > 1 }}\njobs:\n  test:\n" + macOSMatrix, nil},
		{"cancellation only for push events", "on: pull_request\npermissions: {}\nconcurrency:\n  group: ${{ github.workflow }}-${{ github.ref }}\n  cancel-in-progress: ${{ github.event_name == 'push' }}\njobs:\n  test:\n" + macOSMatrix, []string{"1:warning:superseded-pull-request-runs"}},
		{"Linux and Windows jobs counted separately", "on: pull_request\npermissions: {}\njobs:\n  test:\n    strategy:\n      matrix:\n        os: [macos-15, ubuntu-latest, windows-latest]\n        go: ['1.25', '1.26']\n        exclude: [{os: macos-15, go: '1.25'}]\n    runs-on: ${{ matrix.os }}\n" + steps, nil},
		{"workflow cancels superseded runs", "on: pull_request\npermissions: {}\n" + cancel + "jobs:\n  test:\n" + macOSMatrix, nil},
		{"workflow group shared after the first run", "on: pull_request\npermissions: {}\nconcurrency:\n  group: ${{ github.run_number > 1 && 'ci' || 'initial' }}\n  cancel-in-progress: true\njobs:\n  test:\n" + macOSMatrix, nil},
		{"workflow group of the run id", "on: pull_request\npermissions: {}\nconcurrency:\n  group: ${{ github.run_id }}\n  cancel-in-progress: true\njobs:\n  test:\n" + macOSMatrix, []string{"1:warning:superseded-pull-request-runs"}},
		{"workflow group of the workflow and the run id", "on: pull_request\npermissions: {}\nconcurrency:\n  group: ${{ github.workflow }}-${{ github.run_id }}\n  cancel-in-progress: true\njobs:\n  test:\n" + macOSMatrix, []string{"1:warning:superseded-pull-request-runs"}},
		{"job group of the run id", "on: pull_request\npermissions: {}\njobs:\n  test:\n    concurrency:\n      group: test-${{ github.run_id }}\n      cancel-in-progress: true\n" + macOSMatrix, []string{"1:warning:superseded-pull-request-runs"}},
		{"workflow group of the head ref with a run id fallback", "on: pull_request\npermissions: {}\nconcurrency:\n  group: ${{ github.head_ref || github.run_id }}\n  cancel-in-progress: true\njobs:\n  test:\n" + macOSMatrix, nil},
		{"workflow cancellation from an expression", "on: pull_request\npermissions: {}\nconcurrency:\n  group: ci-${{ github.ref }}\n  cancel-in-progress: ${{ github.event_name == 'pull_request' }}\njobs:\n  test:\n" + macOSMatrix, nil},
		{"workflow concurrency from an expression", "on: pull_request\npermissions: {}\nconcurrency: ${{ fromJSON('{\"group\":\"ci\",\"cancel-in-progress\":true}') }}\njobs:\n  test:\n" + macOSMatrix, nil},
		{"workflow group without cancellation", "on: pull_request\npermissions: {}\nconcurrency:\n  group: ci-${{ github.ref }}\njobs:\n  test:\n" + macOSMatrix, []string{"1:warning:superseded-pull-request-runs"}},
		{"workflow cancellation disabled", "on: pull_request\npermissions: {}\nconcurrency:\n  group: ci-${{ github.ref }}\n  cancel-in-progress: false\njobs:\n  test:\n" + macOSMatrix, []string{"1:warning:superseded-pull-request-runs"}},
		{"job cancels superseded runs", "on: pull_request\npermissions: {}\njobs:\n  test:\n    concurrency:\n      group: test-${{ matrix.os }}-${{ github.ref }}\n      cancel-in-progress: true\n" + macOSMatrix, nil},
		{"pull request types without synchronize", "on: {pull_request: {types: [opened, labeled]}}\npermissions: {}\njobs:\n  test:\n" + macOSMatrix, nil},
		{"pull request types with synchronize", "on: {pull_request: {types: [synchronize]}}\npermissions: {}\njobs:\n  test:\n" + macOSMatrix, []string{"1:warning:superseded-pull-request-runs"}},
		{"pull_request_target", "on: [pull_request_target, push]\npermissions: {}\njobs:\n  test:\n" + macOSMatrix, []string{"1:warning:superseded-pull-request-runs"}},
		{"job limited to push events", "on: [pull_request, push]\npermissions: {}\njobs:\n  test:\n    if: github.event_name == 'push'\n" + macOSMatrix, nil},
		{"job condition always true", "on: pull_request\npermissions: {}\njobs:\n  test:\n    if: true\n" + macOSMatrix, []string{"1:warning:superseded-pull-request-runs"}},
		{"dynamic matrix", "on: pull_request\npermissions: {}\njobs:\n  test:\n    strategy:\n      matrix:\n        os: ${{ fromJSON(vars.MACOS_RUNNERS) }}\n    runs-on: ${{ matrix.os }}\n" + steps, nil},
		{"dynamic runner label", "on: pull_request\npermissions: {}\njobs:\n  test:\n    strategy:\n      matrix:\n        go: ['1.25', '1.26']\n    runs-on: ${{ vars.RUNNER }}\n" + steps, nil},
		{"matrix above the limit on push", "on: push\npermissions: {}\njobs:\n  test:\n" + sixMacOSJobs, []string{"6:error:matrix-above-macos-job-limit"}},
		{"matrix at the limit", "on: push\npermissions: {}\njobs:\n  test:\n    strategy:\n      matrix:\n        os: [macos-15, macos-26]\n        go: ['1.24', '1.25', '1.26']\n        exclude: [{os: macos-15, go: '1.24'}]\n    runs-on: ${{ matrix.os }}\n" + steps, nil},
		{"job that never runs", "on: push\npermissions: {}\njobs:\n  test:\n    if: false\n" + sixMacOSJobs, nil},
		{"job limited to an absent trigger", "on: push\npermissions: {}\njobs:\n  test:\n    if: github.event_name == 'schedule'\n" + sixMacOSJobs, nil},
		{"job limited to one of the triggers", "on: {push: null, schedule: [{cron: '0 0 * * *'}]}\npermissions: {}\njobs:\n  test:\n    if: github.event_name == 'schedule'\n" + sixMacOSJobs, []string{"7:error:matrix-above-macos-job-limit"}},
		{"concurrency group name from an expression", "on: pull_request\npermissions: {}\nconcurrency: ${{ 'ci' }}\njobs:\n  test:\n" + macOSMatrix, []string{"1:warning:superseded-pull-request-runs"}},
		{"concurrency mapping from an expression without cancellation", "on: pull_request\npermissions: {}\nconcurrency: ${{ fromJSON('{\"group\":\"ci\",\"cancel-in-progress\":false}') }}\njobs:\n  test:\n" + macOSMatrix, []string{"1:warning:superseded-pull-request-runs"}},
		{"concurrency mapping from an expression with cancellation", "on: pull_request\npermissions: {}\nconcurrency: ${{ fromJSON('{\"group\":\"ci\",\"cancel-in-progress\":true}') }}\njobs:\n  test:\n" + macOSMatrix, nil},
		{"job concurrency group name from an expression", "on: pull_request\npermissions: {}\njobs:\n  test:\n    concurrency: ${{ format('test-{0}', github.ref) }}\n" + macOSMatrix, nil},
		{"concurrency from an unknown expression", "on: pull_request\npermissions: {}\nconcurrency: ${{ fromJSON(vars.CONCURRENCY) }}\njobs:\n  test:\n" + macOSMatrix, nil},
		{"reusable workflow call", "on: pull_request\npermissions: {}\njobs:\n  call:\n    uses: octo-org/example/.github/workflows/test.yml@v1\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := excessiveMacOSRunnerUsageSummary(excessiveMacOSRunnerUsageFindings(t, tc.source, excessiveMacOSRunnerUsageEnabled))
			if !slices.Equal(got, tc.want) {
				t.Fatalf("findings = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestExcessiveMacOSRunnerUsageMessages(t *testing.T) {
	t.Parallel()
	source := "on: [push, pull_request]\npermissions: {}\njobs:\n  build:\n    runs-on: macos-15\n    steps:\n      - run: echo ok\n" +
		"  test:\n    strategy:\n      matrix:\n        os: [macos-15, macos-26, ubuntu-latest]\n        go: ['1.24', '1.25', '1.26']\n    runs-on: ${{ matrix.os }}\n    steps:\n      - run: echo ok\n"
	findings := excessiveMacOSRunnerUsageFindings(t, source, excessiveMacOSRunnerUsageEnabled)
	want := []string{
		`each new commit on a pull request starts another "pull_request" run while the superseded run can keep 7 macOS jobs running (job "build": 1, job "test": 6), ` +
			`and no concurrency group cancels the superseded run. add workflow-level concurrency with group "${{ github.workflow }}-${{ github.event.pull_request.number || github.ref }}" and cancel-in-progress: true`,
		`job "test" starts 6 macOS jobs in each "push" or "pull_request" run, above the max-macos-jobs-per-matrix limit of 5. matrix axes "go" (3 values) and "os" (2 values) produce them. ` +
			`remove macOS combinations with exclude or shorter axes, or raise the limit for intended coverage. strategy.max-parallel only limits how many of them run at once`,
	}
	var got []string
	for _, finding := range findings {
		got = append(got, finding.Message)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("messages:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestExcessiveMacOSRunnerUsageNamesReachableTriggers(t *testing.T) {
	t.Parallel()
	source := "on: {push: null, schedule: [{cron: '0 0 * * *'}], workflow_dispatch: null}\npermissions: {}\njobs:\n  test:\n    if: github.event_name != 'push'\n    strategy:\n      matrix:\n        os: [macos-15, macos-26]\n        go: ['1.24', '1.25', '1.26']\n    runs-on: ${{ matrix.os }}\n    steps:\n      - run: echo ok\n"
	findings := excessiveMacOSRunnerUsageFindings(t, source, excessiveMacOSRunnerUsageEnabled)
	if len(findings) != 1 || !strings.Contains(findings[0].Message, `in each "schedule" or "workflow_dispatch" run`) {
		t.Fatalf("findings = %+v, want the reachable triggers in the message", findings)
	}
}

func TestExcessiveMacOSRunnerUsageMatrixAxes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, matrix, want string
	}{
		{"one axis", "        os: [macos-15, macos-26, macos-15-intel, macos-26-intel, macos-15-large, macos-26-large]\n", `matrix axis "os" (6 values) produces them`},
		{"include entries", "        include:\n" +
			"          - {os: macos-15, xcode: '16.0'}\n          - {os: macos-15, xcode: '16.1'}\n          - {os: macos-15, xcode: '16.2'}\n" +
			"          - {os: macos-26, xcode: '26.0'}\n          - {os: macos-26, xcode: '26.1'}\n          - {os: macos-26, xcode: '26.2'}\n", "matrix include entries produce them"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := "on: push\npermissions: {}\njobs:\n  test:\n    strategy:\n      matrix:\n" + tc.matrix + "    runs-on: ${{ matrix.os }}\n    steps:\n      - run: echo ok\n"
			findings := excessiveMacOSRunnerUsageFindings(t, source, excessiveMacOSRunnerUsageEnabled)
			if len(findings) != 1 || !strings.Contains(findings[0].Message, tc.want) || !strings.Contains(findings[0].Message, "starts 6 macOS jobs") {
				t.Fatalf("findings = %+v, want a message containing %q", findings, tc.want)
			}
		})
	}
}

func TestExcessiveMacOSRunnerUsageSelectionAndLimit(t *testing.T) {
	t.Parallel()
	const source = "on: push\npermissions: {}\njobs:\n  test:\n    strategy:\n      matrix:%s\n        os: [macos-15, macos-26]\n        go: ['1.24', '1.25', '1.26']\n    runs-on: ${{ matrix.os }}\n    steps:\n      - run: echo ok\n"
	limit := func(n int) string {
		return fmt.Sprintf("lint: {rules: {conventions: {excessive-macos-runner-usage: {level: on, options: {max-macos-jobs-per-matrix: %d}}}}}", n)
	}
	for _, tc := range []struct {
		name, config, comment string
		want                  []string
	}{
		{"disabled by default", "", "", nil},
		{"enabled", excessiveMacOSRunnerUsageEnabled, "", []string{"6:error:matrix-above-macos-job-limit"}},
		{"warning level", "lint: {rules: {conventions: {excessive-macos-runner-usage: warn}}}", "", []string{"6:warning:matrix-above-macos-job-limit"}},
		{"experimental preset", "lint: {experimental: true}", "", []string{"6:error:matrix-above-macos-job-limit"}},
		{"limit covers the matrix", limit(6), "", nil},
		{"lower limit", limit(3), "", []string{"6:error:matrix-above-macos-job-limit"}},
		{"suppressed", excessiveMacOSRunnerUsageEnabled, " # ignore[excessive-macos-runner-usage]", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := excessiveMacOSRunnerUsageSummary(excessiveMacOSRunnerUsageFindings(t, fmt.Sprintf(source, tc.comment), tc.config))
			if !slices.Equal(got, tc.want) {
				t.Fatalf("findings = %v, want %v", got, tc.want)
			}
		})
	}
}
