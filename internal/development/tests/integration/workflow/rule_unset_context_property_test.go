package workflow_test

import (
	"fmt"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
)

func TestUnsetContextPropertyWithRunnerVariables(t *testing.T) {
	t.Parallel()
	const source = `on: push
permissions: {}
jobs:
  build:
    runs-on: ubuntu-latest
    container:
      image: node:24
      env:
        OUT: ${{ github.output }}
        GITHUB_OUTPUT: ${{ github.output }}
    services:
      db:
        image: postgres
        env:
          OUT: ${{ github.output }}
          GITHUB_OUTPUT: ${{ github.output }}
    steps:
      - run: make
`
	want := []string{"9:18 empty-context-property", "15:20 empty-context-property", "16:30 empty-context-property"}
	if got := unsetContextPropertyFindings(t, source, ""); !slices.Equal(got, want) {
		t.Fatalf("findings=%q, want %q", got, want)
	}
}

func TestOwnStepEnvironmentNamesByRunner(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		runner string
		want   []string
	}{
		{"windows-latest", []string{"7:40 env-of-the-same-step", "7:66 env-of-the-same-step"}},
		{"ubuntu-latest", []string{"7:66 env-of-the-same-step"}},
		{"[self-hosted]", []string{"7:66 env-of-the-same-step"}},
	} {
		t.Run(tc.runner, func(t *testing.T) {
			t.Parallel()
			source := "on: push\npermissions: {}\njobs:\n  build:\n    runs-on: " + tc.runner + "\n    steps:\n" +
				"      - env: { FILE: a.txt, COPY: '${{ env.file }}', OTHER: '${{ env.FILE }}', Own: '${{ env.own }}' }\n        run: make\n"
			if got := unsetContextPropertyFindings(t, source, ""); !slices.Equal(got, tc.want) {
				t.Fatalf("findings=%q, want %q", got, tc.want)
			}
		})
	}
}

func unsetContextPropertyFindings(t *testing.T, source, config string) []string {
	t.Helper()
	var got []string
	for _, finding := range testutil.WorkflowDiagnostics(t, source, config) {
		if finding.Rule != "unset-context-property" {
			continue
		}
		if finding.Severity != "warning" {
			t.Fatalf("severity=%q, want warning: %+v", finding.Severity, finding)
		}
		got = append(got, fmt.Sprintf("%d:%d %s", finding.Start.Line, finding.Start.Column, finding.Code))
	}
	return got
}

func TestUnsetContextPropertyByWorkflowField(t *testing.T) {
	t.Parallel()
	const source = `on:
  workflow_call:
    inputs:
      dir:
        type: string
        default: ${{ github.workspace }}
    outputs:
      dir:
        value: ${{ github.workspace }}
run-name: ${{ github.job }}
permissions: {}
concurrency: ${{ github.job }}
env:
  DIR: ${{ github.workspace }}
  OUT: ${{ github.output }}
jobs:
  build:
    name: ${{ github.job }}
    if: github.job == 'build'
    runs-on: ${{ github.job }}
    timeout-minutes: ${{ fromJSON(github.job) }}
    continue-on-error: ${{ github.job == 'build' }}
    concurrency: ${{ github.job }}
    environment:
      name: ${{ github.job }}
      url: https://example.com/${{ github.action_ref }}
    strategy:
      matrix:
        dir: ['${{ github.workspace }}']
    env:
      DIR: ${{ github.workspace }}
      OUT: ${{ github.output }}
    defaults:
      run:
        working-directory: ${{ github.workspace }}/${{ github.action_path }}
    container:
      image: node:${{ github.env }}
      env:
        STATUS: ${{ job.status }}
        TEMP: ${{ runner.temp }}
    outputs:
      dir: ${{ github.workspace }}
      ref: ${{ github.action_ref }}
    steps:
      - run: make
  call:
    uses: ./.github/workflows/other.yml
    with:
      dir: ${{ github.workspace }}
    secrets:
      token: ${{ github.token }}
`
	want := []string{
		"6:22 empty-context-property",
		"9:20 empty-context-property",
		"10:15 empty-context-property",
		"12:18 empty-context-property",
		"15:12 empty-context-property",
		"18:15 empty-context-property",
		"19:9 empty-context-property",
		"20:18 empty-context-property",
		"21:35 empty-context-property",
		"22:28 empty-context-property",
		"23:22 empty-context-property",
		"25:17 empty-context-property",
		"26:36 context-property-of-another-step",
		"29:20 empty-context-property",
		"32:16 empty-context-property",
		"35:56 empty-context-property",
		"37:23 empty-context-property",
		"39:21 empty-context-property",
		"43:16 context-property-of-another-step",
		"49:16 empty-context-property",
		"51:18 empty-context-property",
	}
	if got := unsetContextPropertyFindings(t, source, ""); !slices.Equal(got, want) {
		t.Fatalf("findings=%q, want %q", got, want)
	}
}

func TestUnsetContextPropertyByStepField(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, job, steps, config string
		want                     []string
	}{
		{
			name:  "script",
			steps: "      - run: echo ${{ github.workspace }} ${{ github.output }} ${{ github.action_ref }}\n        working-directory: ${{ github.action_path }}\n",
			want:  []string{"7:68 empty-context-property", "8:32 empty-context-property"},
		},
		{
			name:  "env and condition",
			steps: "      - if: github.action_ref == ''\n        env:\n          OUT: ${{ github.output }}\n          DIR: ${{ github.workspace }}\n        run: make\n",
			want:  []string{"7:13 context-property-of-another-step", "9:20 context-property-of-another-step"},
		},
		{
			name:  "variable that the runner overwrites",
			steps: "      - env:\n          GITHUB_OUTPUT: ${{ github.output }}\n          GITHUB_ACTION_PATH: ${{ github.action_path }}\n        run: make\n",
			want:  []string{"9:35 empty-context-property"},
		},
		{
			name:  "timeout and failure handling",
			steps: "      - run: make\n        timeout-minutes: ${{ fromJSON(github.output) }}\n        continue-on-error: ${{ github.action_ref == '' }}\n",
			want:  []string{"8:39 context-property-of-another-step", "9:32 empty-context-property"},
		},
		{
			name:  "name without later contexts",
			steps: "      - name: Build in ${{ github.workspace }} for ${{ matrix.os || inputs.os }}\n        run: make\n",
			want:  []string{"7:28 empty-context-property"},
		},
		{
			name:  "name with env",
			steps: "      - name: Build in ${{ github.workspace }} for ${{ env.OS }}\n        run: make\n",
		},
		{
			name:  "name with hashFiles",
			steps: "      - name: Build ${{ github.workspace }} ${{ hashFiles('go.sum') }}\n        run: make\n",
		},
		{
			name:  "inputs of a repository action",
			steps: "      - uses: actions/checkout@v7\n        with:\n          ref: ${{ github.action_ref }}\n          path: ${{ github.action_path }}\n",
			want:  []string{"10:21 empty-context-property"},
		},
		{
			name:  "inputs of an action from this repository",
			steps: "      - uses: $/action\n        with:\n          ref: ${{ github.action_ref }}\n",
		},
		{
			name:  "inputs of a workspace action",
			steps: "      - uses: ./action\n        with:\n          ref: ${{ github.action_ref }}\n",
			want:  []string{"9:20 empty-context-property"},
		},
		{
			name:  "inputs of a container action",
			steps: "      - uses: docker://alpine:3\n        with:\n          args: ${{ github.action_ref }}\n",
			want:  []string{"9:21 empty-context-property"},
		},
		{
			name:  "container and services without a declaration",
			steps: "      - run: echo ${{ job.container.id }} ${{ job.container.network }} ${{ job.services.db.id }}\n",
			want:  []string{"7:23 empty-context-property", "7:47 empty-context-property", "7:76 empty-context-property"},
		},
		{
			name:  "container",
			job:   "    container: node:24\n",
			steps: "      - run: echo ${{ job.container.id }} ${{ job.container.network }}\n",
		},
		{
			name:  "services",
			job:   "    services: { DB: { image: postgres } }\n",
			steps: "      - run: echo ${{ job.container.network }} ${{ job.services.db.id }} ${{ job.services.web.id }}\n",
			want:  []string{"8:78 empty-context-property"},
		},
		{
			name:  "services from an expression",
			job:   "    services: ${{ fromJSON(vars.SERVICES) }}\n",
			steps: "      - run: echo ${{ job.services.web.id }}\n",
		},
		{
			name:  "services without an image",
			job:   "    container: { image: 'docker://' }\n    services: { db: { image: '' } }\n",
			steps: "      - run: echo ${{ job.container.id }} ${{ job.container.network }} ${{ job.services.db.id }}\n",
			want:  []string{"9:23 empty-context-property", "9:47 empty-context-property", "9:76 empty-context-property"},
		},
		{
			name:  "empty container",
			job:   "    container: ''\n",
			steps: "      - run: echo ${{ job.container.id }}\n",
			want:  []string{"8:23 empty-context-property"},
		},
		{
			name:  "one service with an image",
			job:   "    services: { db: { image: '' }, web: { image: nginx } }\n",
			steps: "      - run: echo ${{ job.container.network }} ${{ job.services.db.id }} ${{ job.services.web.id }}\n",
			want:  []string{"8:52 empty-context-property"},
		},
		{
			name:  "images from an expression",
			job:   "    container: { image: '${{ matrix.image }}' }\n    services: { db: { image: '${{ matrix.image }}' } }\n",
			steps: "      - run: echo ${{ job.container.id }} ${{ job.services.db.id }}\n",
		},
		{
			name:  "env of the same step",
			steps: "      - env:\n          A: a\n          B: ${{ env.A }}\n          C: ${{ env.C || 'c' }}\n        if: env.A == 'a'\n        run: echo \"$B\" ${{ env.A }}\n",
			want:  []string{"9:18 env-of-the-same-step"},
		},
		{
			name:  "env of the job and the step",
			job:   "    env: { A: job }\n",
			steps: "      - env: { A: a, B: '${{ env.A }}' }\n        run: echo \"$B\"\n",
		},
		{
			name:  "env from an earlier export",
			steps: "      - run: echo A=1 >> \"$GITHUB_ENV\"\n      - env: { A: a, B: '${{ env.A }}' }\n        run: echo \"$B\"\n",
		},
		{
			name:  "env that an input of an earlier action names",
			steps: "      - uses: example/export@v1\n        with: { A: a }\n      - env: { A: a, B: '${{ env.A }}' }\n        run: echo \"$B\"\n",
		},
		{
			name:  "suppressed",
			steps: "      - run: echo ${{ github.action_path }} # ignore[unset-context-property]\n",
		},
		{
			name:   "rule off",
			steps:  "      - run: echo ${{ github.action_path }}\n",
			config: "lint: {rules: {suspicious: {unset-context-property: off}}}",
		},
		{
			name:   "sibling rule off",
			steps:  "      - env: { A: a }\n        run: make\n      - env: { B: b, C: '${{ env.B }}${{ env.A }}' }\n        run: make\n",
			config: "lint: {rules: {suspicious: {step-local-env-reference: off}}}",
			want:   []string{"9:30 env-of-the-same-step"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			job := tc.job
			source := "on: push\npermissions: {}\njobs:\n  build:\n    runs-on: ubuntu-latest\n" + job + "    steps:\n" + tc.steps
			if got := unsetContextPropertyFindings(t, source, tc.config); !slices.Equal(got, tc.want) {
				t.Fatalf("findings=%q, want %q\n%s", got, tc.want, source)
			}
		})
	}
}
