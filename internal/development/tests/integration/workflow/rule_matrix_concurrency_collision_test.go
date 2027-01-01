package workflow_test

import (
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
)

func TestMatrixConcurrencyCollision(t *testing.T) {
	t.Parallel()
	const matrix = "    strategy:\n      matrix:\n        os: [macos-15, macos-26]\n        variant: [debug, release]\n"
	const one = "    strategy:\n      matrix:\n        os: [macos-15]\n"
	const dynamic = "    strategy:\n      matrix: ${{ fromJSON(vars.MATRIX) }}\n"
	const serialized = "    strategy:\n      max-parallel: 1\n      matrix:\n        os: [macos-15, macos-26]\n"
	const partial = "    strategy:\n      max-parallel: 3\n      matrix:\n        os: [macos-15, macos-26]\n        variant: [debug, release]\n"
	const cancel = "      cancel-in-progress: true\n"
	const collision = "${{ github.workflow }}-${{ github.event.pull_request.number || github.ref }}"
	const header = "on: pull_request\npermissions: {}\n"
	const job = "jobs:\n  test:\n"
	const steps = "    runs-on: ubuntu-latest\n    steps: [{run: echo ok}]\n"
	for _, tc := range []struct {
		name, group, strategy, option, workflow, condition, trigger string
		want                                                        bool
	}{
		{name: "reported shared key", group: collision, strategy: partial, option: cancel, want: true},
		{name: "literal shared key", group: "ci", strategy: matrix, option: cancel, want: true},
		{name: "constant true cancellation", group: "ci", strategy: matrix, option: "      cancel-in-progress: ${{ true }}\n", want: true},
		{name: "partially distinguishing axes", group: "${{ github.ref }}-${{ matrix.os }}", strategy: matrix, option: cancel, want: true},
		{name: "case-insensitive comparison", group: "test-${{ matrix.os }}", strategy: "    strategy:\n      matrix:\n        os: [Foo, foo]\n", option: cancel, want: true},
		{name: "distinct keys", group: "${{ github.ref }}-${{ matrix.os }}-${{ matrix.variant }}", strategy: matrix, option: cancel},
		{name: "single leg", group: collision, strategy: one, option: cancel},
		{name: "workflow scope", strategy: matrix, workflow: "concurrency:\n  group: CI\n  cancel-in-progress: true\n"},
		{name: "serial max-parallel", group: collision, strategy: serialized, option: cancel},
		{name: "whole strategy expression", group: collision, strategy: `    strategy: ${{ fromJSON('{"max-parallel":1,"matrix":{"os":["macos-15","macos-26"]}}') }}` + "\n", option: cancel},
		{name: "explicit queue", group: collision, strategy: matrix, option: "      queue: max\n      cancel-in-progress: false\n"},
		{name: "explicit queue single", group: collision, strategy: matrix, option: "      queue: single\n" + cancel},
		{name: "intentional cancel false serialization", group: collision, strategy: matrix, option: "      cancel-in-progress: false\n"},
		{name: "implicit cancellation absent", group: collision, strategy: matrix},
		{name: "unknown cancellation", group: collision, strategy: matrix, option: "      cancel-in-progress: ${{ vars.CANCEL == 'yes' }}\n"},
		{name: "unknown matrix", group: collision, strategy: dynamic, option: cancel},
		{name: "unknown group", group: "${{ vars.GROUP }}", strategy: matrix, option: cancel},
		{name: "job index", group: "${{ strategy.job-index }}", strategy: matrix, option: cancel},
		{name: "job skipped", group: collision, strategy: matrix, option: cancel, condition: "    if: ${{ false }}\n"},
		{name: "exclusion leaves a single leg", group: collision, strategy: "    strategy:\n      matrix:\n        os: [macos-15, macos-26]\n        exclude: [{os: macos-26}]\n", option: cancel},
		{name: "include-only matrix", group: "ci", strategy: "    strategy:\n      matrix:\n        include: [{os: macos-15}, {os: macos-26}]\n", option: cancel, want: true},
		{name: "missing include property", group: "${{ matrix.os }}", strategy: "    strategy:\n      matrix:\n        include: [{os: macos-15}, {variant: debug}, {variant: release}]\n", option: cancel},
		{name: "unknown max-parallel", group: "ci", strategy: "    strategy:\n      max-parallel: ${{ fromJSON(vars.PARALLEL) }}\n      matrix:\n        os: [macos-15, macos-26]\n", option: cancel},
		{name: "empty constant group", group: "${{ '' }}", strategy: matrix, option: cancel},
		{name: "empty matrix group", group: "${{ matrix.os }}", strategy: "    strategy:\n      matrix:\n        os: ['', '']\n", option: cancel},
		{name: "null constant group", group: "${{ null }}", strategy: matrix, option: cancel},
		{name: "unsupported matrix expression", group: "${{ format('{0}', matrix.os) }}", strategy: matrix, option: cancel},
		{name: "job-dependent context unknown", group: "${{ github.token }}", strategy: matrix, option: cancel},
		{name: "unknown Unicode fold", group: "${{ matrix.os }}", strategy: "    strategy:\n      matrix:\n        os: [K, K]\n", option: cancel},
		{name: "push head ref unavailable", group: "${{ github.head_ref }}", strategy: matrix, option: cancel, trigger: "push"},
		{name: "push pull request payload unavailable", group: "${{ github.event.pull_request.number }}", strategy: matrix, option: cancel, trigger: "push"},
		{name: "push base ref unavailable", group: "${{ github.base_ref }}", strategy: matrix, option: cancel, trigger: "push"},
		{name: "pull request head ref", group: "${{ github.head_ref }}", strategy: matrix, option: cancel, want: true},
		{name: "PR webhook payload can be empty", group: "${{ github.event.pull_request.number }}", strategy: matrix, option: cancel},
		{name: "PR webhook payload with run ID fallback", group: "${{ github.event.pull_request.number || github.run_id }}", strategy: matrix, option: cancel, want: true},
		{name: "mixed events missing fallback", group: "${{ github.head_ref }}", strategy: matrix, option: cancel, trigger: "[push, pull_request]"},
		{name: "mixed events nonempty fallback", group: "${{ github.head_ref || github.run_id }}", strategy: matrix, option: cancel, trigger: "[push, pull_request]", want: true},
		{name: "mixed events reported fallback", group: collision, strategy: matrix, option: cancel, trigger: "[push, pull_request]", want: true},
		{name: "mixed events empty fallback", group: "${{ github.head_ref || '' }}", strategy: matrix, option: cancel, trigger: "[push, pull_request]"},
		{name: "unknown ref event", group: "${{ github.ref }}", strategy: matrix, option: cancel, trigger: "workflow_call"},
		{name: "condition excludes push", group: "ci", strategy: matrix, option: cancel, trigger: "push", condition: "    if: github.event_name == 'pull_request'\n"},
		{name: "condition on reusable caller event is unknown", group: "ci", strategy: matrix, option: cancel, trigger: "workflow_call", condition: "    if: github.event_name == 'workflow_call'\n"},
		{name: "mixed caller event is unknown", group: "ci", strategy: matrix, option: cancel, trigger: "[push, workflow_call]", condition: "    if: github.event_name == 'workflow_call'\n"},
		{name: "condition limits to pull request", group: "${{ github.head_ref }}", strategy: matrix, option: cancel, trigger: "[push, pull_request]", condition: "    if: github.event_name == 'pull_request'\n", want: true},
		{name: "missing include property last", group: "${{ matrix.os }}", strategy: "    strategy:\n      matrix:\n        include: [{os: macos-15, variant: debug}, {os: macos-15, variant: release}, {variant: impossible}]\n", option: cancel},
		{name: "missing include property first", group: "${{ matrix.os }}", strategy: "    strategy:\n      matrix:\n        include: [{variant: impossible}, {os: macos-15, variant: debug}, {os: macos-15, variant: release}]\n", option: cancel},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := header + tc.workflow + job + tc.condition
			if tc.trigger != "" {
				source = strings.Replace(source, "on: pull_request", "on: "+tc.trigger, 1)
			}
			if tc.group != "" {
				source += "    concurrency:\n      group: " + tc.group + "\n" + tc.option
			}
			source += tc.strategy + steps
			count := 0
			for _, finding := range testutil.WorkflowDiagnostics(t, source, "lint: {rules: {suspicious: {matrix-concurrency-collision: warn}}}") {
				if finding.Rule != "matrix-concurrency-collision" {
					continue
				}
				count++
				if finding.Severity != "warning" || !strings.Contains(finding.Message, "max-parallel") || !strings.Contains(finding.Message, "workflow-level concurrency") || finding.Start.Line != 6+strings.Count(tc.condition, "\n") {
					t.Fatalf("unexpected diagnostic %+v", finding)
				}
			}
			if (count == 1) != tc.want || count > 1 {
				t.Fatalf("got %d collision findings, want one: %t", count, tc.want)
			}
		})
	}
}

func TestMatrixConcurrencyCollisionDoesNotSuppressMacOSWarning(t *testing.T) {
	t.Parallel()
	const source = "on: pull_request\npermissions: {}\njobs:\n  test:\n    concurrency:\n      group: ${{ github.workflow }}-${{ github.ref }}\n      cancel-in-progress: true\n    strategy:\n      matrix:\n        os: [macos-15, macos-26]\n    runs-on: ${{ matrix.os }}\n    steps: [{run: echo ok}]\n"
	found := false
	for _, finding := range excessiveMacOSRunnerUsageFindings(t, source, excessiveMacOSRunnerUsageEnabled) {
		if finding.Code == "superseded-pull-request-runs" {
			found = true
		}
	}
	if !found {
		t.Fatal("shared matrix group suppresses the warning")
	}
}

func TestMatrixConcurrencyCollisionNurseryIsOptIn(t *testing.T) {
	t.Parallel()
	const source = "on: push\npermissions: {}\njobs:\n  test:\n    concurrency:\n      group: ci\n      cancel-in-progress: true\n    strategy:\n      matrix:\n        os: [macos-15, macos-26]\n    runs-on: ubuntu-latest\n    steps: [{run: echo ok}]\n"
	for _, finding := range testutil.WorkflowDiagnostics(t, source, "") {
		if finding.Rule == "matrix-concurrency-collision" {
			t.Fatalf("nursery rule enabled without opt-in: %+v", finding)
		}
	}
}

func TestMatrixConcurrencyCollisionOnlyLinuxLegsDoNotUnsuppressMacOSWarning(t *testing.T) {
	t.Parallel()
	const source = "on: pull_request\npermissions: {}\njobs:\n  test:\n    concurrency:\n      group: ci-${{ github.ref }}-${{ matrix.os }}\n      cancel-in-progress: true\n    strategy:\n      matrix:\n        include: [{os: macos-15, variant: debug}, {os: macos-26, variant: release}, {os: ubuntu-latest, variant: debug}, {os: ubuntu-latest, variant: release}]\n    runs-on: ${{ matrix.os }}\n    steps: [{run: echo ok}]\n"
	const config = "lint: {rules: {suspicious: {matrix-concurrency-collision: warn}, conventions: {excessive-macos-runner-usage: on}}}"
	collisions := 0
	for _, finding := range testutil.WorkflowDiagnostics(t, source, config) {
		switch finding.Rule {
		case "matrix-concurrency-collision":
			collisions++
		case "excessive-macos-runner-usage":
			if finding.Code == "superseded-pull-request-runs" {
				t.Errorf("distinct macOS keys should suppress their warning: %+v", finding)
			}
		}
	}
	if collisions != 1 {
		t.Fatalf("Linux legs still collide, got %d diagnostics", collisions)
	}
}
