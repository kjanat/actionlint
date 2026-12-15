package workflow_test

import (
	"fmt"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
)

// actions/runner 59540b3eb0fc69115cf94026fb3e68786b49af02 src/Runner.Worker/StepsRunner.cs builds each step's env context from the job environment and GITHUB_ENV exports, then adds that step's own env.
func TestStepLocalEnvReference(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, runsOn, workflowEnv, jobEnv, steps, config string
		want                                             []string
	}{
		{
			name: "issue reproducer",
			steps: `      - name: Build
        env:
          FILE: artifact.txt
        run: printf 'artifact\n' > "${FILE}"
      - uses: actions/upload-artifact@v7
        with:
          name: ${{ env.FILE }}
          path: ${{ env.FILE }}
          if-no-files-found: error
`,
			want: []string{"13:21 FILE 9", "14:21 FILE 9"},
		},
		{
			name: "earlier action steps",
			steps: `      - uses: docker://alpine:3
        env: { FILE: envctl-freebsd-amd64, VERSION: "${{ vars['VERSION'] }}" }
        with: { args: 'echo ${{ env.FILE }}' }
      - uses: docker://alpine:3
      - name: ${{ env.FILE }}
        if: env.file != ''
        env: { OUT: 'dist/${{ env.FILE }}' }
        run: echo "$OUT"
`,
			want: []string{"11:19 FILE 8", "13:31 FILE 8"},
		},
		{
			name: "first declaration names the line",
			steps: `      - env: { FILE: a, '${{ vars.NAME }}': b }
        run: 'true'
      - env: { file: c }
        run: 'true'
      - run: echo "${{ env['FILE'] }}"
`,
			want: []string{"11:24 FILE 7"},
		},
		{
			name:  "step env copies an earlier step value",
			steps: "      - env: { FILE: a }\n        run: 'true'\n      - env: { FILE: '${{ env.FILE }}' }\n        run: echo \"$FILE\"\n",
			want:  []string{"9:27 FILE 7"},
		},
		{
			name:  "step env from an expression reads an earlier step value",
			steps: "      - env: { FILE: a }\n        run: 'true'\n      - env: ${{ fromJSON(env.FILE) }}\n        run: 'true'\n",
			want:  []string{"9:27 FILE 7"},
		},
		{
			name:  "step env indexes github.env with spaces",
			steps: "      - env: { FILE: a, OUT: \"${{ github[ 'env' ] }}\" }\n        run: echo \"FILE=$FILE\" >> \"$OUT\"\n      - run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:  "step env indexes github with an expression",
			steps: "      - env: { FILE: a, OUT: \"${{ github[vars.KEY] }}\" }\n        run: echo \"FILE=$FILE\" >> \"$OUT\"\n      - run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:  "step env holds an invalid expression",
			steps: "      - env: { FILE: a, OUT: \"${{ github. }}\" }\n        run: echo \"FILE=$FILE\" >> \"$OUT\"\n      - run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:   "rule off",
			steps:  "      - env: { FILE: a }\n        run: 'true'\n      - run: echo \"${{ env.FILE }}\"\n",
			config: "lint: {rules: {suspicious: {step-local-env-reference: off}}}",
		},
		{
			name:  "suppressed",
			steps: "      - env: { FILE: a }\n        run: 'true'\n      - run: echo \"${{ env.FILE }}\" # ignore[step-local-env-reference]\n",
		},
		{
			name:        "workflow env declares it",
			workflowEnv: "{ FILE: a }",
			steps:       "      - env: { FILE: b }\n        run: 'true'\n      - run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:   "job env declares it",
			jobEnv: "{ FILE: a }",
			steps:  "      - env: { FILE: b }\n        run: 'true'\n      - run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:   "job env declares another spelling on Linux",
			jobEnv: "{ file: a }",
			steps:  "      - env: { FILE: b }\n        run: 'true'\n      - run: echo \"${{ env.FILE }}\"\n",
			want:   []string{"10:24 FILE 8"},
		},
		{
			name:   "job env declares another spelling on macOS",
			runsOn: "macos-latest",
			jobEnv: "{ file: a }",
			steps:  "      - env: { FILE: b }\n        run: 'true'\n      - run: echo \"${{ env.FILE }}\"\n",
			want:   []string{"10:24 FILE 8"},
		},
		{
			name:   "job env declares another spelling on Windows",
			runsOn: "windows-latest",
			jobEnv: "{ file: a }",
			steps:  "      - env: { FILE: b }\n        run: 'true'\n      - run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:   "job env declares another spelling on an unknown runner",
			runsOn: "[self-hosted, build-pool]",
			jobEnv: "{ file: a }",
			steps:  "      - env: { FILE: b }\n        run: 'true'\n      - run: echo \"${{ env.FILE }}\"\n",
			want:   []string{"10:24 FILE 8"},
		},
		{
			name:  "earlier step declares another spelling on Linux",
			steps: "      - env: { FILE: a }\n        run: 'true'\n      - run: echo \"${{ env.file }}\"\n",
		},
		{
			name:   "earlier step declares another spelling on Windows",
			runsOn: "windows-latest",
			steps:  "      - env: { FILE: a }\n        run: 'true'\n      - run: echo \"${{ env.file }}\"\n",
			want:   []string{"9:24 FILE 7"},
		},
		{
			name:   "earlier step declares another spelling on an unknown runner",
			runsOn: "[self-hosted, build-pool]",
			steps:  "      - env: { FILE: a }\n        run: 'true'\n      - run: echo \"${{ env.file }}\"\n",
			want:   []string{"9:24 FILE 7"},
		},
		{
			name:  "current step env declares another spelling on Linux",
			steps: "      - env: { FILE: a }\n        run: 'true'\n      - env: { file: b }\n        run: echo \"${{ env.FILE }}\"\n",
			want:  []string{"10:24 FILE 7"},
		},
		{
			name:   "current step env declares another spelling on Windows",
			runsOn: "windows-latest",
			steps:  "      - env: { FILE: a }\n        run: 'true'\n      - env: { file: b }\n        run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:  "current step env declares it",
			steps: "      - env: { FILE: a }\n        run: 'true'\n      - env: { FILE: b }\n        run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:  "same step",
			steps: "      - env: { FILE: a }\n        run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:  "other job",
			steps: "      - env: { FILE: a }\n        run: 'true'\n  second:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:  "script writes GITHUB_ENV",
			steps: "      - env: { FILE: a }\n        run: echo \"FILE=${FILE}\" >> \"${GITHUB_ENV}\"\n      - run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:  "later step writes GITHUB_ENV",
			steps: "      - env: { FILE: a }\n        run: 'true'\n      - run: echo \"FILE=a\" >> \"$GITHUB_ENV\"\n      - run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:  "shell writes GITHUB_ENV",
			steps: "      - env: { FILE: a }\n        shell: bash -c 'echo FILE=a >> $GITHUB_ENV; bash {0}'\n        run: 'true'\n      - run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:  "step env names github.env",
			steps: "      - env: { FILE: a, OUT: '${{ github.env }}' }\n        run: echo \"FILE=a\" >> \"$OUT\"\n      - run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:  "step env insertion names github.env",
			steps: "      - env:\n          FILE: a\n          ${{ insert }}: ${{ fromJSON(format('{{\"OUT\":\"{0}\"}}', github.env)) }}\n        run: echo \"FILE=a\" >> \"$OUT\"\n      - run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:  "earlier step env expression names github.env",
			steps: "      - env: { FILE: a }\n        run: 'true'\n      - env: \"${{ fromJSON(format('{{\\\"OUT\\\":\\\"{0}\\\"}}', github.env)) }}\"\n        run: echo \"FILE=a\" >> \"$OUT\"\n      - run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:  "action exports with exportVariable",
			steps: "      - env: { FILE: a }\n        uses: actions/github-script@v8\n        with:\n          script: core.exportVariable('FILE', process.env.FILE)\n      - run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:  "action input names the variable",
			steps: "      - env: { FILE: a }\n        run: 'true'\n      - uses: docker://alpine:3\n        with: { file: a }\n      - run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:  "docker args write GITHUB_ENV",
			steps: "      - env: { FILE: a }\n        uses: docker://alpine:3\n        with: { args: 'sh -c \"echo FILE=a >> $GITHUB_ENV\"' }\n      - run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:  "docker entrypoint writes GITHUB_ENV",
			steps: "      - env: { FILE: a }\n        uses: docker://alpine:3\n        with: { entrypoint: /export-github_env }\n      - run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:  "action inputs from an expression",
			steps: "      - env: { FILE: a }\n        uses: docker://alpine:3\n        with: ${{ fromJSON(vars.INPUTS) }}\n      - run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:  "action input insertion",
			steps: "      - env: { FILE: a }\n        uses: docker://alpine:3\n        with:\n          ${{ insert }}: ${{ fromJSON(vars.INPUTS) }}\n      - run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:        "workflow env from an expression",
			workflowEnv: "${{ fromJSON(vars.ENV) }}",
			steps:       "      - env: { FILE: a }\n        run: 'true'\n      - run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:   "job env with an expression key",
			jobEnv: "{ '${{ vars.NAME }}': a }",
			steps:  "      - env: { FILE: a }\n        run: 'true'\n      - run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:   "job env names github.env",
			jobEnv: "{ OUT: '${{ github.env }}' }",
			steps:  "      - env: { FILE: a }\n        run: echo \"FILE=a\" >> \"$OUT\"\n      - run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:  "current step env from an expression",
			steps: "      - env: { FILE: a }\n        run: 'true'\n      - env: ${{ fromJSON(vars.ENV) }}\n        run: echo \"${{ env.FILE }}\"\n",
		},
		{
			name:  "default shell writes GITHUB_ENV",
			steps: "      - env: { FILE: a }\n        run: 'true'\n      - run: echo \"${{ env.FILE }}\"\n    defaults:\n      run:\n        shell: bash -c 'echo FILE=a >> $GITHUB_ENV; bash {0}'\n",
		},
		{
			name:  "default run expression names github.env",
			steps: "      - env: { FILE: a }\n        run: 'true'\n      - run: echo \"${{ env.FILE }}\"\n    defaults:\n      run: ${{ fromJSON(format('{{\"shell\":\"{0}\"}}', github.env)) }}\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := "on: push\npermissions: {}\n"
			if tc.workflowEnv != "" {
				source += "env: " + tc.workflowEnv + "\n"
			}
			runsOn := tc.runsOn
			if runsOn == "" {
				runsOn = "ubuntu-latest"
			}
			source += "jobs:\n  build:\n    runs-on: " + runsOn + "\n"
			if tc.jobEnv != "" {
				source += "    env: " + tc.jobEnv + "\n"
			}
			source += "    steps:\n" + tc.steps
			var got []string
			for _, finding := range testutil.WorkflowDiagnostics(t, source, tc.config) {
				if finding.Rule != "step-local-env-reference" {
					continue
				}
				if finding.Severity != "warning" {
					t.Fatalf("severity=%q, want warning: %+v", finding.Severity, finding)
				}
				var name string
				var line int
				if _, err := fmt.Sscanf(finding.Message, "%q is declared only at line %d,", &name, &line); err != nil {
					t.Fatalf("message %q: %v", finding.Message, err)
				}
				got = append(got, fmt.Sprintf("%d:%d %s %d", finding.Start.Line, finding.Start.Column, name, line))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("findings=%q, want %q\n%s", got, tc.want, source)
			}
		})
	}
}

func TestStepLocalEnvReferenceFollowsRunnerSystems(t *testing.T) {
	t.Parallel()
	linux := []string{"10:24 FILE 8"}
	windows := []string{"11:24 Mixed 8"}
	both := []string{"10:24 FILE 8", "11:24 Mixed 8"}
	for _, tc := range []struct {
		name, runsOn, strategy string
		want                   []string
	}{
		{name: "ubuntu", runsOn: "ubuntu-latest", want: linux},
		{name: "macos", runsOn: "macos-latest", want: linux},
		{name: "self-hosted linux", runsOn: "[self-hosted, linux]", want: linux},
		{name: "linux matrix", runsOn: "${{ matrix.os }}", strategy: "[ubuntu-latest, ubuntu-24.04]", want: linux},
		{name: "windows", runsOn: "windows-latest", want: windows},
		{name: "self-hosted windows", runsOn: "[self-hosted, Windows, X64]", want: windows},
		{name: "windows matrix", runsOn: "${{ matrix.os }}", strategy: "[windows-latest, windows-2025]", want: windows},
		{name: "mixed matrix", runsOn: "${{ matrix.os }}", strategy: "[ubuntu-latest, windows-latest]", want: both},
		{name: "expression", runsOn: "${{ vars.RUNNER }}", want: both},
		{name: "self-hosted", runsOn: "self-hosted", want: both},
		{name: "runner group", runsOn: "{group: my-group}", want: both},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := "on: push\npermissions: {}\njobs:\n  build:\n    runs-on: " + tc.runsOn + "\n    env: { file: a }\n    steps:\n" +
				"      - env: { FILE: b, Mixed: m }\n        run: 'true'\n" +
				"      - run: echo \"${{ env.FILE }}\"\n      - run: echo \"${{ env.mixed }}\"\n"
			if tc.strategy != "" {
				source += "    strategy:\n      matrix:\n        os: " + tc.strategy + "\n"
			}
			got := []string{}
			for _, finding := range testutil.WorkflowDiagnostics(t, source, "") {
				if finding.Rule != "step-local-env-reference" {
					continue
				}
				var name string
				var line int
				if _, err := fmt.Sscanf(finding.Message, "%q is declared only at line %d,", &name, &line); err != nil {
					t.Fatalf("message %q: %v", finding.Message, err)
				}
				got = append(got, fmt.Sprintf("%d:%d %s %d", finding.Start.Line, finding.Start.Column, name, line))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("findings=%q, want %q\n%s", got, tc.want, source)
			}
		})
	}
}
