package workflow_test

import (
	"fmt"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/results"
)

func TestUnencodedWorkflowCommandValueWorkflows(t *testing.T) {
	t.Parallel()
	const issueTitle = "${{ github.event.issue.title }}"
	for _, tc := range []struct {
		name, workflow, config string
		want                   []string
	}{
		{
			name:     "step environment through quoted expansion",
			workflow: "on: issues\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - env:\n          VERSION: " + issueTitle + "\n        run: |\n          echo \"::warning::Version '${VERSION}' is old\"\n",
			want:     []string{"10:37-10:47 error"},
		},
		{
			name:     "job and workflow environment",
			workflow: "on: issues\npermissions: {}\nenv:\n  TITLE: " + issueTitle + "\njobs:\n  test:\n    runs-on: ubuntu-latest\n    env:\n      BODY: ${{ github.event.issue.body }}\n    steps:\n      - run: echo \"::notice::$TITLE $BODY\"\n",
			want:     []string{"11:30-11:36 error", "11:37-11:42 error"},
		},
		{
			name:     "direct untrusted expression",
			workflow: "on: issues\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo \"::error::" + issueTitle + "\"\n",
			want:     []string{"7:29-7:60 error", "script-injection"},
		},
		{
			name:     "job default sh",
			workflow: "on: issues\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    defaults:\n      run:\n        shell: sh\n    env:\n      TITLE: " + issueTitle + "\n    steps:\n      - run: echo \"::warning::$TITLE\"\n",
			want:     []string{"12:31-12:37 error"},
		},
		{
			name:     "workflow default sh",
			workflow: "on: issues\npermissions: {}\ndefaults:\n  run:\n    shell: sh\nenv:\n  TITLE: " + issueTitle + "\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo \"::warning::$TITLE\"\n",
			want:     []string{"12:31-12:37 error"},
		},
		{
			name:     "container default sh",
			workflow: "on: issues\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    container: alpine:3\n    env:\n      TITLE: " + issueTitle + "\n    steps:\n      - run: echo \"::warning::$TITLE\"\n",
			want:     []string{"10:31-10:37 error"},
		},
		{
			name:     "configured warning",
			workflow: "on: issues\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    env:\n      TITLE: " + issueTitle + "\n    steps:\n      - run: echo \"::warning::$TITLE\"\n",
			config:   "lint: {rules: {security: {unencoded-workflow-command-value: warn}}}",
			want:     []string{"9:31-9:37 warning"},
		},
		{
			name:     "Windows default PowerShell",
			workflow: "on: issues\npermissions: {}\njobs:\n  test:\n    runs-on: windows-latest\n    env:\n      TITLE: " + issueTitle + "\n    steps:\n      - run: echo \"::warning::$TITLE\"\n",
		},
		{
			name:     "step overrides job value",
			workflow: "on: issues\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    env:\n      TITLE: " + issueTitle + "\n    steps:\n      - env:\n          TITLE: ${{ github.sha }}\n        run: echo \"::warning::$TITLE\"\n",
		},
		{
			name:     "encoded value",
			workflow: "on: issues\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - env:\n          TITLE: " + issueTitle + "\n        run: |\n          TITLE=\"${TITLE//'%'/'%25'}\"\n          TITLE=\"${TITLE//$'\\r'/'%0D'}\"\n          TITLE=\"${TITLE//$'\\n'/'%0A'}\"\n          echo \"::warning::$TITLE\"\n",
		},
		{
			name:     "deprecated command still reported",
			workflow: "on: issues\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - env:\n          TITLE: " + issueTitle + "\n        run: echo \"::set-output name=title::$TITLE\"\n",
			config:   "lint: {rules: {preset: none, security: {unencoded-workflow-command-value: on}, correctness: {deprecated-commands: on}}}",
			want:     []string{"deprecated-commands", "9:45-9:51 error"},
		},
		{
			name:     "disabled",
			workflow: "on: issues\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    env:\n      TITLE: " + issueTitle + "\n    steps:\n      - run: echo \"::warning::$TITLE\"\n",
			config:   "lint: {rules: {security: {unencoded-workflow-command-value: off}}}",
		},
		{
			name:     "suppressed",
			workflow: "on: issues\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    env:\n      TITLE: " + issueTitle + "\n    steps:\n      - run: | # ignore[unencoded-workflow-command-value]\n          echo \"::warning::$TITLE\"\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, d := range testutil.WorkflowDiagnostics(t, tc.workflow, tc.config) {
				got = append(got, describeUnencodedWorkflowCommandValue(d))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func describeUnencodedWorkflowCommandValue(d results.Diagnostic) string {
	if d.Rule != "unencoded-workflow-command-value" {
		return d.Rule
	}
	return fmt.Sprintf("%d:%d-%d:%d %s", d.Start.Line, d.Start.Column, d.End.Line, d.End.Column, d.Severity.Effective())
}
