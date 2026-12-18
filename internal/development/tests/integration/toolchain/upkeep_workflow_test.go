package toolchain_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/languages/yaml/codec"
)

func TestUpkeepGoToolchain(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is required for the Ubuntu upkeep workflow")
	}
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", ".github/workflows/upkeep.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Jobs map[string]struct {
			Permissions map[string]string
			Steps       []struct {
				Env  map[string]string
				Run  string
				Uses string
			}
		}
	}
	root, err := codec.ParseYAML(data)
	if err != nil {
		t.Fatal(err)
	}
	session, cursor, err := codec.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if err := cursor.Decode(&workflow); err != nil {
		t.Fatal(err)
	}
	job := workflow.Jobs["go-toolchain"]
	if len(job.Steps) != 1 || job.Steps[0].Uses != "" || job.Steps[0].Run == "" {
		t.Fatal("toolchain retries must use a single run step without a checkout")
	}
	if len(job.Permissions) != 2 || job.Permissions["actions"] != "write" || job.Permissions["pull-requests"] != "read" {
		t.Fatalf("unexpected toolchain retry permissions: %v", job.Permissions)
	}

	const sha = "0123456789abcdef0123456789abcdef01234567"
	const pull = "679\t" + sha
	const invalidPull = "::error::The Renovate PR lookup must return exactly one PR number and head SHA.\n"
	const invalidRun = "::error::The Autofix lookup returned an invalid run ID.\n"
	const stubs = `gh() {
  case "$1 $2 $3 $4" in
    "api --method GET repos/kjanat/actionlint/pulls")
      [[ "$6" == state=open && "$8" == head=kjanat:renovate/go-toolchain ]] || return 1
      printf '%s\n' "$TEST_PULL"
      ;;
    "api --method GET repos/kjanat/actionlint/actions/workflows/autofix.yml/runs")
      [[ "$6" == event=pull_request && "$8" == branch=renovate/go-toolchain &&
         "${10}" == head_sha=` + sha + ` && "${12}" == per_page=1 ]] || return 1
      printf 'lookup\n' >&2
      printf '%s\n' "$TEST_RUN"
      ;;
    "api --method POST repos/kjanat/actionlint/actions/runs/12345/rerun")
      printf 'rerun\n'
      ;;
    *) printf 'unexpected GitHub API call: %s\n' "$*" >&2; return 1 ;;
  esac
}
`
	step := job.Steps[0]
	for _, test := range []struct {
		name      string
		pull      string
		run       string
		output    string
		wantError bool
	}{
		{name: "no open Renovate PR"},
		{name: "multiple PR records", pull: pull + "\n" + pull, output: invalidPull, wantError: true},
		{name: "invalid PR number", pull: "invalid\t" + sha, output: invalidPull, wantError: true},
		{name: "invalid head SHA", pull: "679\tinvalid", output: invalidPull, wantError: true},
		{name: "no completed Autofix run", pull: pull, output: "lookup\n"},
		{name: "invalid run ID", pull: pull, run: "invalid", output: "lookup\n" + invalidRun, wantError: true},
		{name: "rerun current Autofix", pull: pull, run: "12345", output: "lookup\nrerun\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			cmd := exec.CommandContext(t.Context(), "bash", "-euo", "pipefail", "-c", stubs+step.Run)
			cmd.Dir = t.TempDir()
			cmd.Env = append(cmd.Environ(),
				"GITHUB_REPOSITORY=kjanat/actionlint",
				"GITHUB_REPOSITORY_OWNER=kjanat",
				"GO_TOOLCHAIN_BRANCH="+step.Env["GO_TOOLCHAIN_BRANCH"],
				"TEST_PULL="+test.pull,
				"TEST_RUN="+test.run,
			)
			output, err := cmd.CombinedOutput()
			if (err != nil) != test.wantError {
				t.Fatalf("unexpected workflow exit: %v\n%s", err, output)
			}
			if got := strings.ReplaceAll(string(output), "\r\n", "\n"); got != test.output {
				t.Fatalf("workflow output = %q, want %q", got, test.output)
			}
		})
	}
}
