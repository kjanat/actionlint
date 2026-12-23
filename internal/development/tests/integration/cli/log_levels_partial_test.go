package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/cli"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

func TestLogLevelKeepsPartialFindingsInTheFailureRecord(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	withFindings := strings.TrimSuffix(commandBadWorkflow, "permissions: {}\n") + "        shell: bash\n      - run: FAIL_ANALYZER\n        shell: bash\npermissions: {}\n"
	withoutFindings := strings.ReplaceAll(commandGoodWorkflow, "echo ok", "FAIL_ANALYZER")
	for name, content := range map[string]string{"with.yml": withFindings, "without.yml": withoutFindings} {
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		file     string
		level    string
		recorded bool
		findings bool
	}{
		{"with.yml", "info", true, true},
		{"with.yml", "warn", true, true},
		{"with.yml", "error", true, true},
		{"with.yml", "silent", true, true},
		{"without.yml", "info", true, false},
		{"without.yml", "warn", true, false},
		{"without.yml", "error", true, false},
		{"without.yml", "silent", false, false},
	} {
		t.Run(tc.file+"/"+tc.level, func(t *testing.T) {
			t.Setenv("ACTIONLINT_TOOL_SHELLCHECK_BIN", executable)
			t.Setenv("ACTIONLINT_TOOL_SHELLCHECK_FLAGS", `["-test.run=^TestCheckPartialAnalyzerHelper$", "--"]`)
			var stdout, stderr bytes.Buffer
			command := cli.Command{Stdout: &stdout, Stderr: &stderr}
			status := command.Main([]string{"actionlint", "check", "--no-config", "--no-tool=ruff", "--json", "--log-level=" + tc.level, tc.file})
			if status != 3 {
				t.Fatalf("status=%d stderr=%s", status, &stderr)
			}
			if (stderr.Len() != 0) != tc.recorded {
				t.Fatalf("record present=%t want %t: %s", stderr.Len() != 0, tc.recorded, &stderr)
			}
			if !tc.recorded {
				return
			}
			var result report.CheckResult
			if err := json.Unmarshal(stderr.Bytes(), &result); err != nil {
				t.Fatalf("invalid record: %v: %s", err, &stderr)
			}
			if (len(result.Diagnostics) != 0) != tc.findings {
				t.Fatalf("findings present=%t want %t: %s", len(result.Diagnostics) != 0, tc.findings, &stderr)
			}
		})
	}
}
