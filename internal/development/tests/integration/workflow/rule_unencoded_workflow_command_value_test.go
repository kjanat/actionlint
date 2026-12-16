package workflow_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/results"
)

const onlyUnencodedWorkflowCommandValue = "lint: {rules: {preset: none, security: {unencoded-workflow-command-value: on}}}"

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
			name:     "serialized value with escaping echo",
			workflow: "on: issues\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    env:\n      TITLE: ${{ toJSON(github.event.issue.title) }}\n    steps:\n      - run: echo -e \"::warning::$TITLE\"\n",
			want:     []string{"9:34-9:40 error"},
		},
		{
			name:     "serialized value with xpg_echo",
			workflow: "on: issues\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - env:\n          JSON: ${{ toJSON(github.event.issue.title) }}\n        run: |\n          shopt -s xpg_echo\n          echo \"::notice::${JSON}\"\n",
			want:     []string{"11:27-11:34 error"},
		},
		{
			name:     "xpg_echo on the step shell line",
			workflow: "on: issues\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - shell: bash -O xpg_echo {0}\n        env:\n          JSON: ${{ toJSON(github.event.issue.title) }}\n        run: echo \"::notice::${JSON}\"\n",
			config:   onlyUnencodedWorkflowCommandValue,
			want:     []string{"10:30-10:37 error"},
		},
		{
			name:     "xpg_echo on the job default shell line",
			workflow: "on: issues\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    defaults:\n      run:\n        shell: bash -O xpg_echo {0}\n    steps:\n      - env:\n          JSON: ${{ toJSON(github.event.issue.title) }}\n        run: echo \"::notice::${JSON}\"\n",
			config:   onlyUnencodedWorkflowCommandValue,
			want:     []string{"12:30-12:37 error"},
		},
		{
			name:     "xpg_echo on the workflow default shell line",
			workflow: "on: issues\npermissions: {}\ndefaults:\n  run:\n    shell: bash -O xpg_echo {0}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - env:\n          JSON: ${{ toJSON(github.event.issue.title) }}\n        run: echo \"::notice::${JSON}\"\n",
			config:   onlyUnencodedWorkflowCommandValue,
			want:     []string{"12:30-12:37 error"},
		},
		{
			name:     "xpg_echo switched off on the shell line",
			workflow: "on: issues\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - shell: bash -O xpg_echo +O xpg_echo {0}\n        env:\n          JSON: ${{ toJSON(github.event.issue.title) }}\n        run: echo \"::notice::${JSON}\"\n",
			config:   onlyUnencodedWorkflowCommandValue,
		},
		{
			name:     "other shell option on the shell line",
			workflow: "on: issues\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - shell: bash -O extglob {0}\n        env:\n          JSON: ${{ toJSON(github.event.issue.title) }}\n        run: echo \"::notice::${JSON}\"\n",
			config:   onlyUnencodedWorkflowCommandValue,
		},
		{
			name:     "BASHOPTS in the step environment",
			workflow: "on: issues\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    env:\n      JSON: ${{ toJSON(github.event.issue.title) }}\n    steps:\n      - env:\n          BASHOPTS: extglob:xpg_echo\n        run: echo \"::notice::${JSON}\"\n",
			config:   onlyUnencodedWorkflowCommandValue,
			want:     []string{"11:30-11:37 error"},
		},
		{
			name:     "BASHOPTS in the workflow environment",
			workflow: "on: issues\npermissions: {}\nenv:\n  BASHOPTS: xpg_echo\njobs:\n  test:\n    runs-on: ubuntu-latest\n    env:\n      JSON: ${{ toJSON(github.event.issue.title) }}\n    steps:\n      - run: echo \"::notice::${JSON}\"\n",
			config:   onlyUnencodedWorkflowCommandValue,
			want:     []string{"11:30-11:37 error"},
		},
		{
			name:     "BASHOPTS applied after +O on the shell line",
			workflow: "on: issues\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    env:\n      JSON: ${{ toJSON(github.event.issue.title) }}\n    steps:\n      - shell: bash +O xpg_echo {0}\n        env:\n          BASHOPTS: xpg_echo\n        run: echo \"::notice::${JSON}\"\n",
			config:   onlyUnencodedWorkflowCommandValue,
			want:     []string{"12:30-12:37 error"},
		},
		{
			name:     "BASHOPTS from an expression",
			workflow: "on: issues\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    env:\n      JSON: ${{ toJSON(github.event.issue.title) }}\n    steps:\n      - env:\n          BASHOPTS: ${{ vars.OPTIONS }}\n        run: echo \"::notice::${JSON}\"\n",
			config:   onlyUnencodedWorkflowCommandValue,
		},
		{
			name:     "BASHOPTS without xpg_echo",
			workflow: "on: issues\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    env:\n      JSON: ${{ toJSON(github.event.issue.title) }}\n    steps:\n      - env:\n          BASHOPTS: extglob\n        run: echo \"::notice::${JSON}\"\n",
			config:   onlyUnencodedWorkflowCommandValue,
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

func TestUnencodedWorkflowCommandValueReviewFixtures(t *testing.T) {
	t.Parallel()
	positions := []string{"12:27 ${TITLE}", "15:35 ${TITLE}", "19:30 ${TITLE}"}
	for name, want := range map[string][]string{
		"probes.yml": {
			"13:29 ${{ github.event.issue.title }}", "16:31 ${TITLE}", "18:30 $JOB_TITLE", "20:30 $WF_TITLE", "23:29 ${TITLE}",
			"26:30 ${TITLE:-none}", "29:30 ${TITLE:0:200}", "32:30 ${TITLE^^}", "35:30 ${TITLE%:*}", "39:27 ${TITLE}",
			"45:27 ${TITLE}", "48:31 ${TITLE}", "53:17 ${TITLE}", "58:27 ${TITLE}", "97:30 $TITLE", "100:35 ${TITLE}",
			"103:30 ${TITLE}", "106:32 ${TITLE}", "118:30 $JOB_TITLE", "126:31 ${TITLE}", "133:27 ${TITLE}",
		},
		"escaped-quote.yml":    {"10:37 ${TITLE}", "14:37 ${TITLE}", "17:32 ${TITLE}", "20:36 ${TITLE}"},
		"partial-encoding.yml": {"10:30 ${TITLE//$'\\n'/%0A}"},
		"positions.yml":        positions,
		"positions-crlf.yml":   positions,
		"xpg.yml": {
			"13:27 ${JSON}", "22:27 ${JSON}", "35:27 ${JSON}", "39:27 ${JSON}", "43:27 ${JSON}", "46:30 ${JSON}",
			"49:30 ${JSON}", "54:27 ${JSON}", "66:30 ${JSON}", "74:27 ${JSON}", "89:30 ${JSON}",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			content, err := os.ReadFile(filepath.Join("internal", "development", "tests", "integration", "workflow", "testdata", "unencoded-workflow-command-value", name))
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(string(content), "\n")
			var got []string
			for _, d := range testutil.WorkflowDiagnostics(t, string(content), "lint: {rules: {preset: none, security: {unencoded-workflow-command-value: on}}}") {
				if d.Rule != "unencoded-workflow-command-value" || d.Start.Line != d.End.Line {
					t.Fatalf("unexpected diagnostic: %+v", d)
				}
				got = append(got, fmt.Sprintf("%d:%d %s", d.Start.Line, d.Start.Column, lines[d.Start.Line-1][d.Start.Column-1:d.End.Column-1]))
			}
			if !slices.Equal(got, want) {
				t.Fatalf("got %q, want %q", got, want)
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
