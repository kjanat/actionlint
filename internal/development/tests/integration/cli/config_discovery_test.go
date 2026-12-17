package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigDiscoveryStartsAtEachInput(t *testing.T) {
	configured := commandTestRepo(t)
	if err := os.WriteFile(filepath.Join(configured, ".github", "actionlint.yaml"), []byte("lint: {rules: {correctness: {expression-reference: off}}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	unconfigured := commandTestRepo(t)
	relativeWorkflow, err := filepath.Rel(unconfigured, filepath.Join(configured, ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		directory  string
		stdin      string
		args       []string
		wantStatus int
	}{
		{"repository from current directory", configured, "", nil, 0},
		{"repository from subdirectory", filepath.Join(configured, ".github", "workflows"), "", nil, 0},
		{"relative path from subdirectory", filepath.Join(configured, ".github"), "", []string{filepath.Join("workflows", "ci.yml")}, 0},
		{"relative path into another repository", unconfigured, "", []string{relativeWorkflow}, 0},
		{"current repository without configuration", unconfigured, "", []string{filepath.Join(".github", "workflows", "ci.yml")}, 1},
		{"stdin without filename", configured, commandBadWorkflow, []string{"-"}, 1},
		{"stdin with existing filename", configured, commandBadWorkflow, []string{"--stdin-filename", filepath.Join(".github", "workflows", "ci.yml"), "-"}, 0},
		{"stdin with missing filename", configured, commandBadWorkflow, []string{"--stdin-filename", filepath.Join(".github", "workflows", "new.yml"), "-"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(tc.directory)
			got := testRunCommand(tc.stdin, append([]string{"check", "--json"}, tc.args...)...)
			if got.Status != tc.wantStatus || got.Stderr != "" {
				t.Fatalf("status=%d stdout=%s stderr=%s, want status %d", got.Status, got.Stdout, got.Stderr, tc.wantStatus)
			}
		})
	}
}

func TestConfigEnvironmentVariablesConflict(t *testing.T) {
	t.Chdir(commandTestRepo(t))
	t.Setenv("ACTIONLINT_CONFIG", filepath.Join(".github", "actionlint.yaml"))
	t.Setenv("ACTIONLINT_NO_CONFIG", "true")
	got := testRunCommand("", "check", "--json")
	if got.Status != 2 || !strings.Contains(got.Stderr, "--config cannot be combined with --no-config") {
		t.Fatalf("status=%d stderr=%s, want status 2 with a configuration conflict", got.Status, got.Stderr)
	}
}

func TestConfigDiscoveryLinkedConfigPluginDeclarations(t *testing.T) {
	for _, tc := range []struct {
		plugins    string
		wantStatus int
		wantStderr string
	}{
		{"[]", 0, ""},
		{"null", 0, ""},
		{"[publisher/plugin@v1.0.0]", 3, "symlink refused"},
	} {
		t.Run(tc.plugins, func(t *testing.T) {
			repository := commandTestRepo(t)
			target := filepath.Join(t.TempDir(), "shared.yaml")
			if err := os.WriteFile(target, []byte("plugins: "+tc.plugins+"\nlint: {rules: {correctness: {expression-reference: off}}}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(repository, ".github", "actionlint.yaml")); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			t.Chdir(repository)
			got := testRunCommand("", "check", "--json")
			if got.Status != tc.wantStatus || !strings.Contains(got.Stderr, tc.wantStderr) {
				t.Fatalf("status=%d stdout=%s stderr=%s, want status %d with %q", got.Status, got.Stdout, got.Stderr, tc.wantStatus, tc.wantStderr)
			}
		})
	}
}

func writeRepositoryConfig(t *testing.T, repository, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repository, ".github", "actionlint.yaml"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestConfigDiscoveryLegacyConfigFlagReadsRepositoryFile(t *testing.T) {
	explicit := filepath.Join(t.TempDir(), "explicit.yaml")
	if err := os.WriteFile(explicit, []byte("lint: {rules: {correctness: {expression-reference: off}}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	workflow := filepath.Join(".github", "workflows", "ci.yml")
	for _, tc := range []struct {
		name       string
		repository string
		args       []string
		wantStatus int
		wantStderr string
	}{
		{"legacy form with an invalid repository file", "lint: [\n", []string{"--config", explicit, workflow}, 3, "could not parse config file"},
		{"check with an invalid repository file", "lint: [\n", []string{"check", "--config", explicit, workflow}, 0, ""},
		{"legacy form with a valid repository file", "repository: {variables: {X: null}}\n", []string{"--config", explicit, workflow}, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repository := commandTestRepo(t)
			writeRepositoryConfig(t, repository, tc.repository)
			t.Chdir(repository)
			got := testRunCommand("", tc.args...)
			if got.Status != tc.wantStatus || !strings.Contains(got.Stderr, tc.wantStderr) {
				t.Fatalf("status=%d stdout=%s stderr=%s, want status %d with %q", got.Status, got.Stdout, got.Stderr, tc.wantStatus, tc.wantStderr)
			}
		})
	}
}

func TestConfigDiscoveryStdinReadsOutputSettingsFromCurrentRepository(t *testing.T) {
	repository := commandTestRepo(t)
	writeRepositoryConfig(t, repository, "lint: [\n")
	t.Chdir(repository)
	got := testRunCommand(commandBadWorkflow, "check", "-")
	if got.Status != 3 || !strings.Contains(got.Stderr, "could not parse config file") {
		t.Fatalf("status=%d stderr=%s, want status 3 for the current repository file", got.Status, got.Stderr)
	}
	got = testRunCommand(commandBadWorkflow, "check", "--no-config", "-")
	if got.Status != 1 {
		t.Fatalf("status=%d stderr=%s, want status 1 without configuration", got.Status, got.Stderr)
	}
}

func TestConfigDiscoveryUnknownKeys(t *testing.T) {
	for _, tc := range []struct {
		config     string
		wantStatus int
		wantOutput string
	}{
		{"unexpected: 1\n", 0, `unknown configuration key "unexpected"`},
		{"repository: {unexpected: 1}\n", 3, `unknown repository key "unexpected"`},
		{"tools: {shellcheck: {unexpected: true}}\n", 3, `unknown key "unexpected" in tools.shellcheck`},
		{"network: {unexpected: 1}\n", 3, "/network/unexpected: unknown key"},
		{"network: {metadata-mirrors: {allow-unknown-repositories: true}, unexpected: 1}\n", 3, "/network/unexpected: unknown key"},
		{"self-hosted-runner: {labels: [gpu], unexpected: 1}\n", 0, `unknown configuration key "self-hosted-runner.unexpected"; ignored`},
		{"paths: {\".github/workflows/*.yml\": {unexpected: 1}}\n", 0, `unknown configuration key "paths[.github/workflows/*.yml].unexpected"; ignored`},
	} {
		t.Run(strings.TrimSpace(tc.config), func(t *testing.T) {
			repository := commandTestRepo(t)
			writeRepositoryConfig(t, repository, tc.config)
			t.Chdir(repository)
			got := testRunCommand("", "config", "validate")
			if got.Status != tc.wantStatus || !strings.Contains(got.Stdout+got.Stderr, tc.wantOutput) {
				t.Fatalf("status=%d stdout=%s stderr=%s, want status %d with %q", got.Status, got.Stdout, got.Stderr, tc.wantStatus, tc.wantOutput)
			}
		})
	}
}

func TestConfigDiscoveryLinkedGitHubDirectory(t *testing.T) {
	repo := commandTestRepo(t)
	writeRepositoryConfig(t, repo, "extends: [../base.yaml]\n")
	if err := os.WriteFile(filepath.Join(repo, "base.yaml"), []byte("lint: {rules: {correctness: {expression-reference: off}}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(repo, ".github")
	shared := filepath.Join(t.TempDir(), "shared")
	if err := os.Rename(dir, shared); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(shared, dir); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	t.Chdir(repo)
	got := testRunCommand("", "check", "--no-tools")
	if got.Status != 0 {
		t.Fatalf("status=%d stdout=%s stderr=%s", got.Status, got.Stdout, got.Stderr)
	}
}

func TestConfigDiscoveryDirectoryAtCandidateName(t *testing.T) {
	repo := commandTestRepo(t)
	if err := os.Mkdir(filepath.Join(repo, ".github", "actionlint.yaml"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repo)
	got := testRunCommand("", "check", "--no-tools")
	if got.Status != 3 || !strings.Contains(got.Stderr, "actionlint.yaml") || !strings.Contains(got.Stderr, "regular file") || strings.Contains(got.Stderr, "plugin config") {
		t.Fatalf("status=%d stderr=%s", got.Status, got.Stderr)
	}
}
