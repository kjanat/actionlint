package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/results/report"
)

func TestObjectStringComparisonSeverity(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, settings, severity string
		strict                   bool
	}{
		{"recommended", "", "error", false},
		{"on", "lint: {rules: {preset: none, suspicious: {object-string-comparison: on}}}\n", "error", false},
		{"warn", "lint: {rules: {preset: none, suspicious: {object-string-comparison: warn}}}\n", "warning", false},
		{"off", "lint: {rules: {suspicious: {object-string-comparison: off}}}\n", "", false},
		{"strict", "", "error", true},
	} {
		for _, kind := range []string{"workflow", "composite"} {
			t.Run(tc.name+"/"+kind, func(t *testing.T) {
				t.Parallel()
				root := t.TempDir()
				config := filepath.Join(root, "actionlint.yaml")
				if err := os.WriteFile(config, []byte("plugins: []\n"+tc.settings), 0o600); err != nil {
					t.Fatal(err)
				}
				const expression = `github.event == 'push'`
				name := "workflow.yml"
				source := "name: Object and string comparison\non: push\npermissions: read-all\njobs:\n  check:\n    runs-on: ubuntu-latest\n    timeout-minutes: 5\n    permissions: read-all\n    steps:\n      - run: echo checked\n        if: ${{ " + expression + " }}\n"
				if kind == "composite" {
					name = "action.yml"
					source = "name: Object and string comparison\ndescription: Compare the event payload with a string\nruns:\n  using: composite\n  steps:\n    - shell: bash\n      run: echo checked\n      if: ${{ " + expression + " }}\n"
				}
				path := filepath.Join(root, name)
				if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
					t.Fatal(err)
				}
				args := []string{"actionlint", "check", "--config", config, "--output-format=json", "--summary=false", path}
				if tc.strict {
					args = append(args, "--strict")
				}
				var out, log bytes.Buffer
				command := Command{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &log}
				status := command.MainContext(t.Context(), args)
				if status > 1 {
					t.Fatalf("status=%d stderr=%s output=%s", status, log.String(), out.String())
				}
				var report report.CheckResult
				if err := json.Unmarshal(out.Bytes(), &report); err != nil {
					t.Fatal(err)
				}
				found := 0
				for _, finding := range report.Diagnostics {
					if finding.Rule != "object-string-comparison" {
						continue
					}
					found++
					if string(finding.Severity) != tc.severity {
						t.Errorf("severity=%s, want %s", finding.Severity, tc.severity)
					}
					line := []rune(strings.Split(source, "\n")[finding.Start.Line-1])
					if finding.Start.Line != finding.End.Line || string(line[finding.Start.Column-1:finding.End.Column-1]) != expression {
						t.Errorf("incorrect range: %+v", finding)
					}
				}
				want := 1
				if tc.severity == "" {
					want = 0
				}
				if found != want {
					t.Fatalf("found=%d, want %d; diagnostics=%+v", found, want, report.Diagnostics)
				}
				if tc.severity == "error" && status != 1 {
					t.Errorf("error finding exited %d, want 1", status)
				}
			})
		}
	}
}
