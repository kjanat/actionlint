package scripts_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
)

type workflowCommandValueReference struct {
	Name     string `json:"name"`
	Shell    string `json:"shell"`
	BASHOPTS string `json:"bashopts"`
	Script   string `json:"script"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
}

func workflowCommandValueReferences(t *testing.T) []workflowCommandValueReference {
	t.Helper()
	data, err := os.ReadFile("testdata/workflow-command-value/reference.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var cases []workflowCommandValueReference
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		var fixture workflowCommandValueReference
		if err := json.Unmarshal(scanner.Bytes(), &fixture); err != nil {
			t.Fatal(err)
		}
		cases = append(cases, fixture)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if len(cases) != 43 {
		t.Fatalf("got %d reference cases, want 43", len(cases))
	}
	return cases
}

func injectedWorkflowCommand(output string) bool {
	for line := range strings.SplitSeq(output, "\n") {
		if strings.HasPrefix(line, "::error::") {
			return true
		}
	}
	return false
}

func TestWorkflowCommandValueReferenceRecorded(t *testing.T) {
	t.Parallel()
	config, err := checking.ConfigurationRules().ParseConfig([]byte("lint: {rules: {preset: none, security: {unencoded-workflow-command-value: on}}}"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range workflowCommandValueReferences(t) {
		t.Run(tc.Name, func(t *testing.T) {
			t.Parallel()
			var step strings.Builder
			step.WriteString("      - run: |\n")
			for line := range strings.SplitSeq(tc.Script, "\n") {
				step.WriteString("          " + line + "\n")
			}
			if tc.Shell != "" {
				step.WriteString("        shell: " + tc.Shell + "\n")
			}
			if tc.BASHOPTS != "" {
				step.WriteString("        env:\n          BASHOPTS: " + tc.BASHOPTS + "\n")
			}
			workflow := "on: issues\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    env:\n      JSON: ${{ toJSON(github.event.issue.title) }}\n      TITLE: ${{ github.event.issue.title }}\n    steps:\n" + step.String()
			result, err := checking.Analyze(t.Context(), checking.Options{}, []workspace.InputFile{{Path: "reference.yml", Content: []byte(workflow), Config: config}})
			if err != nil {
				t.Fatal(err)
			}
			reported := len(result.Diagnostics) != 0
			if injected := injectedWorkflowCommand(tc.Stdout) || injectedWorkflowCommand(tc.Stderr); reported != injected {
				t.Fatalf("reported=%v, Bash printed a separate ::error:: line=%v; findings=%+v workflow:\n%s", reported, injected, result.Diagnostics, workflow)
			}
		})
	}
}

func TestWorkflowCommandValueReferenceLive(t *testing.T) {
	t.Parallel()
	bash := os.Getenv("ACTIONLINT_BASH_REFERENCE")
	if bash == "" {
		t.Skip("set ACTIONLINT_BASH_REFERENCE to a Bash executable for live replay")
	}
	for _, tc := range workflowCommandValueReferences(t) {
		t.Run(tc.Name, func(t *testing.T) {
			t.Parallel()
			script := filepath.Join(t.TempDir(), "script.sh")
			if err := os.WriteFile(script, []byte(tc.Script+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			line := tc.Shell
			switch line {
			case "":
				line = "bash -e {0}"
			case "bash":
				line = "bash --noprofile --norc -eo pipefail {0}"
			}
			var args []string
			for _, word := range strings.Fields(line)[1:] {
				if word == "{0}" {
					word = script
				}
				args = append(args, word)
			}
			command := exec.CommandContext(t.Context(), bash, args...)
			command.Env = []string{"PATH=" + os.Getenv("PATH"), "CI=true", `JSON="x\n::error::forged"`, "TITLE=x\n::error::forged"}
			if tc.BASHOPTS != "" {
				command.Env = append(command.Env, "BASHOPTS="+tc.BASHOPTS)
			}
			var stdout, stderr bytes.Buffer
			command.Stdout, command.Stderr = &stdout, &stderr
			if err := command.Run(); err != nil {
				t.Fatal(fmt.Errorf("%w: %s", err, stderr.String()))
			}
			if stdout.String() != tc.Stdout || stderr.String() != tc.Stderr {
				t.Fatalf("stdout=%q stderr=%q; want stdout=%q stderr=%q", stdout.String(), stderr.String(), tc.Stdout, tc.Stderr)
			}
		})
	}
}
