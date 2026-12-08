package workflow_test

import (
	"slices"
	"testing"
)

func TestExcessiveMacOSRunnerUsageReviewProbes(t *testing.T) {
	t.Parallel()
	const steps = "    steps:\n      - run: echo ok\n"
	for _, tc := range []struct {
		name, source string
		want         []string
	}{
		{"m01 self-hosted macOS matrix", "on: release\npermissions: {}\njobs:\n  build:\n    strategy:\n      matrix:\n        n: [1, 2, 3, 4, 5, 6]\n    runs-on: [self-hosted, macOS, ARM64]\n" + steps, nil},
		{"m02 self-hosted macOS pull request jobs", "on: pull_request\npermissions: {}\njobs:\n  a:\n    runs-on: [self-hosted, macOS]\n" + steps + "  b:\n    runs-on: [self-hosted, macOS]\n" + steps, nil},
		{"m03 include extends a combination", "on: pull_request\npermissions: {}\njobs:\n  test:\n    strategy:\n      matrix:\n        os: [ubuntu-latest, macos-latest]\n        include:\n          - os: macos-latest\n            experimental: true\n    runs-on: ${{ matrix.os }}\n" + steps, nil},
		{"m04 include and exclude with a retired label", "on: pull_request\npermissions: {}\njobs:\n  test:\n    strategy:\n      matrix:\n        os: [macos-14, macos-15, ubuntu-latest]\n        go: [\"1.22\", \"1.23\", \"1.24\"]\n        exclude:\n          - os: macos-14\n            go: \"1.22\"\n        include:\n          - os: macos-26\n            go: \"1.24\"\n    runs-on: ${{ matrix.os }}\n" + steps, []string{"1:warning:superseded-pull-request-runs"}},
		{"m05 fromJSON literal axis", "on: pull_request\npermissions: {}\njobs:\n  test:\n    strategy:\n      matrix:\n        os: ${{ fromJSON('[\"macos-14\",\"macos-15\",\"macos-26\"]') }}\n        v: [1, 2]\n    runs-on: ${{ matrix.os }}\n" + steps, []string{"1:warning:superseded-pull-request-runs"}},
		{"m06 labels object and runner group", "on: pull_request\npermissions: {}\njobs:\n  a:\n    runs-on:\n      labels: [macos-15]\n" + steps + "  b:\n    runs-on:\n      group: mac-runners\n      labels: [macos-15]\n" + steps, nil},
		{"m07 job-level cancellation", "on: pull_request\npermissions: {}\njobs:\n  test:\n    concurrency:\n      group: mac\n      cancel-in-progress: true\n    strategy:\n      matrix:\n        os: [macos-14, macos-15]\n    runs-on: ${{ matrix.os }}\n" + steps, nil},
		{"m08 types lists with a retired label", "on:\n  pull_request:\n    types: [opened, reopened]\n  pull_request_target:\n    types: [synchronize]\npermissions: {}\njobs:\n  test:\n    strategy:\n      matrix:\n        os: [macos-14, macos-15]\n    runs-on: ${{ matrix.os }}\n" + steps, nil},
		{"m09 reusable workflow call", "on: pull_request\npermissions: {}\njobs:\n  mac:\n    uses: ./.github/workflows/mac.yml\n  test:\n    runs-on: macos-15\n" + steps, nil},
		{"m10 cancellation for push events with a retired label", "on: pull_request\npermissions: {}\nconcurrency:\n  group: ${{ github.workflow }}-${{ github.ref }}\n  cancel-in-progress: ${{ github.event_name == 'push' }}\njobs:\n  test:\n    strategy:\n      matrix:\n        os: [macos-14, macos-15]\n    runs-on: ${{ matrix.os }}\n" + steps, nil},
		{"m11 workflow_call with a retired label", "on:\n  workflow_call:\npermissions: {}\njobs:\n  test:\n    strategy:\n      matrix:\n        os: [macos-14, macos-15]\n        n: [1, 2, 3]\n    runs-on: ${{ matrix.os }}\n" + steps, nil},
		{"m12 larger runners", "on: pull_request\npermissions: {}\njobs:\n  test:\n    strategy:\n      matrix:\n        os: [macos-15-xlarge, macos-15-large, macos-13]\n    runs-on: ${{ matrix.os }}\n" + steps, []string{"1:warning:superseded-pull-request-runs"}},
		{"n01 retired labels", "on: pull_request\npermissions: {}\njobs:\n  a:\n    runs-on: macos-14\n" + steps + "  b:\n    runs-on: macos-14\n" + steps, nil},
		{"n02 include and exclude", "on: pull_request\npermissions: {}\njobs:\n  test:\n    strategy:\n      matrix:\n        os: [macos-15, macos-26, ubuntu-latest]\n        go: [\"1.22\", \"1.23\", \"1.24\"]\n        exclude:\n          - os: macos-15\n            go: \"1.22\"\n        include:\n          - os: macos-15-intel\n            go: \"1.24\"\n    runs-on: ${{ matrix.os }}\n" + steps, []string{"1:warning:superseded-pull-request-runs", "6:error:matrix-above-macos-job-limit"}},
		{"n03 pull_request_target synchronize", "on:\n  pull_request:\n    types: [opened, reopened]\n  pull_request_target:\n    types: [synchronize]\npermissions: {}\njobs:\n  test:\n    strategy:\n      matrix:\n        os: [macos-15, macos-26]\n    runs-on: ${{ matrix.os }}\n" + steps, []string{"4:warning:superseded-pull-request-runs"}},
		{"n04 constant false cancellation", "on: pull_request\npermissions: {}\nconcurrency:\n  group: ${{ github.workflow }}-${{ github.ref }}\n  cancel-in-progress: ${{ false }}\njobs:\n  test:\n    strategy:\n      matrix:\n        os: [macos-15, macos-26]\n    runs-on: ${{ matrix.os }}\n" + steps, []string{"1:warning:superseded-pull-request-runs"}},
		{"n05 workflow_call matrix", "on:\n  workflow_call:\npermissions: {}\njobs:\n  test:\n    strategy:\n      matrix:\n        os: [macos-15, macos-26]\n        n: [1, 2, 3]\n    runs-on: ${{ matrix.os }}\n" + steps, []string{"7:error:matrix-above-macos-job-limit"}},
		{"n06 matrix object property", "on: pull_request\npermissions: {}\njobs:\n  test:\n    strategy:\n      matrix:\n        cfg:\n          - {runner: macos-15, arch: arm64}\n          - {runner: macos-26, arch: arm64}\n          - {runner: macos-15-intel, arch: x64}\n        v: [1, 2]\n    runs-on: ${{ matrix.cfg.runner }}\n" + steps, []string{"1:warning:superseded-pull-request-runs", "6:error:matrix-above-macos-job-limit"}},
		{"n07 jobs with needs", "on: pull_request\npermissions: {}\njobs:\n  pre:\n    runs-on: ubuntu-latest\n" + steps + "  a:\n    needs: pre\n    runs-on: macos-15\n" + steps + "  b:\n    needs: pre\n    runs-on: macos-26\n" + steps, []string{"1:warning:superseded-pull-request-runs"}},
		{"n08 matrix object with an unknown label", "on: pull_request\npermissions: {}\njobs:\n  test:\n    strategy:\n      matrix:\n        cfg:\n          - {runner: macos-99-bogus}\n    runs-on: ${{ matrix.cfg.runner }}\n" + steps, nil},
		{"n09 flat matrix with an unknown label", "on: pull_request\npermissions: {}\njobs:\n  test:\n    strategy:\n      matrix:\n        os: [macos-99-bogus]\n    runs-on: ${{ matrix.os }}\n" + steps, nil},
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
