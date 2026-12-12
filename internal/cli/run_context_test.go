package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/assembly"
	"actionlint.kjanat.dev/v2/internal/base/sha256hex"
	"actionlint.kjanat.dev/v2/internal/integrations/dependencycache"
	"actionlint.kjanat.dev/v2/internal/integrations/gitcommand"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

func TestWriteRunContextRendersEveryFact(t *testing.T) {
	t.Parallel()
	head := strings.Repeat("a", 40)
	run := assembly.RunContext{
		Repositories: []assembly.RepositoryState{
			{Kind: assembly.ReadRepository, Root: "/repo", Worktree: gitcommand.Worktree{Head: head, Changes: []string{".github/workflows/ci.yml", "README.md"}}, ChangedFiles: []string{".github/workflows/ci.yml"}},
			{Kind: assembly.UnreadableRepository, Root: "/broken", ReadError: "git not found"},
			{Kind: assembly.NoRepository},
		},
		Files: []report.LintedFile{{Path: ".github/workflows/ci.yml", Digest: strings.Repeat("b", 64)}},
		Configurations: []assembly.ConfigurationState{
			{
				Project: "/repo", File: ".github/actionlint.yaml",
				Files:     []report.LintedFile{{Path: ".github/actionlint.yaml", Digest: strings.Repeat("c", 64)}, {Path: "https://example.com/base.yaml"}},
				Overrides: []string{"input config"},
				Settings:  []assembly.ChangedSetting{{Pointer: "/lint/rules/security/unpinned-reference/level", Value: `"off"`, Origin: ".github/actionlint.yaml:4"}},
			},
			{Project: "/other"},
		},
		Ignores: []assembly.IgnoreEntry{
			{Source: assembly.IgnoreSelectorFlag, Value: "unpinned-reference"},
			{Source: assembly.IgnoreRegexFlag, Value: "^SC2086"},
			{Source: assembly.IgnoreConfig, Value: "rule=shellcheck file=ci.yml", Location: ".github/actionlint.yaml:7"},
			{Source: assembly.IgnoreInline, Value: "script-injection", Location: ".github/workflows/ci.yml:9"},
		},
		Providers: []report.ProviderStatus{
			{Kind: report.PluginProvider, Name: "github.com/kjanat/actionlint-plugin-shellcheck", Version: "v0.3.1", Digest: strings.Repeat("d", 64), OnDemand: true},
			{Kind: report.ToolProvider, Name: "ruff", Inactive: "disabled in configuration"},
			{Kind: report.ToolProvider, Name: "shellcheck"},
		},
		Network: assembly.NetworkState{
			GitHubToken: "GH_TOKEN", CacheDirectory: "/cache/actionlint", Requests: 3, Failures: 1,
			FailedRequests:    []assembly.FailedRequestCount{{Host: "api.github.com", RequestKind: "rest", Purpose: "action-metadata", Cause: "HTTP 502", Count: 1}},
			MetadataCacheHits: 12, MetadataCacheMisses: 2, ResolverCacheHits: 4, MetadataAvailable: 12,
			MetadataUnavailable: []assembly.ReasonCount{{Reason: "cache-miss", Count: 2}},
		},
		Flags:    assembly.ResultFlags{Strict: true, Experimental: new(true)},
		RulesRun: 41,
		Rules:    []assembly.RuleOutcome{{Rule: "inline-suppression", AddedDuringSuppressionEvaluation: 1, Reported: 1}, {Rule: "script-injection", Collected: 1, Reported: 1}, {Rule: "unpinned-reference", Collected: 2, Reported: 0}},
	}
	var out bytes.Buffer
	if err := writeRunContext(&out, run); err != nil {
		t.Fatal(err)
	}
	want := `verbose: repository: /repo at HEAD aaaaaaaaaaaa (dirty, 2 changed paths)
verbose:   uncommitted linted file: .github/workflows/ci.yml
verbose: repository: /broken (unreadable: git not found)
verbose: repository: none
verbose: file: .github/workflows/ci.yml sha256:bbbbbbbbbbbb
verbose: config: .github/actionlint.yaml for project /repo
verbose:   config file: .github/actionlint.yaml sha256:cccccccccccc
verbose:   config file: https://example.com/base.yaml (not hashed)
verbose:   config overrides: input config
verbose:   setting: /lint/rules/security/unpinned-reference/level = "off" (.github/actionlint.yaml:4)
verbose: config: none, defaults for project /other
verbose: ignore: --ignore unpinned-reference
verbose: ignore: --ignore-regex ^SC2086
verbose: ignore: config rule=shellcheck file=ci.yml (.github/actionlint.yaml:7)
verbose: ignore: inline script-injection (.github/workflows/ci.yml:9)
verbose: plugin: github.com/kjanat/actionlint-plugin-shellcheck v0.3.1 sha256:dddddddddddd on demand active
verbose: tool: ruff inactive (disabled in configuration)
verbose: tool: shellcheck active
verbose: network: online
verbose: GitHub token: from GH_TOKEN
verbose: cache: /cache/actionlint
verbose: network requests: 3
verbose: failed network requests: 1
verbose:   1 HTTP 502 from api.github.com (rest, action-metadata)
verbose: metadata cache hits: 12
verbose: metadata cache misses: 2
verbose: resolver cache hits: 4
verbose: remote metadata: 12 available, 2 unavailable (cache-miss 2)
verbose: strict: true
verbose: experimental: true
verbose: no-ignore: false
verbose: rules run: 41
verbose: rule inline-suppression: 0 collected, 1 added during suppression evaluation, 1 reported
verbose: rule script-injection: 1 collected, 1 reported
verbose: rule unpinned-reference: 2 collected, 0 reported
`
	if got := out.String(); got != want {
		t.Fatalf("run context:\n%s\nwant:\n%s", got, want)
	}
}

func TestWriteRunContextDescribesEmptyRun(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	if err := writeRunContext(&out, assembly.RunContext{Network: assembly.NetworkState{Offline: true}}); err != nil {
		t.Fatal(err)
	}
	want := `verbose: config: none, defaults
verbose: ignore: none
verbose: network: offline
verbose: GitHub token: none
verbose: cache: none
verbose: network requests: 0
verbose: failed network requests: 0
verbose: metadata cache hits: 0
verbose: metadata cache misses: 0
verbose: resolver cache hits: 0
verbose: remote metadata: 0 available
verbose: strict: false
verbose: experimental: unset
verbose: no-ignore: false
verbose: rules run: 0
`
	if got := out.String(); got != want {
		t.Fatalf("run context:\n%s\nwant:\n%s", got, want)
	}
}

func TestCheckVerboseCountsFindingsAddedDuringSuppressionEvaluation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	workflow := []byte(`name: Test
on: push
permissions: {}
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo "${{ github.event.head_commit.message }}" # actionlint:ignore script-injection -- reviewed
      - run: echo ok # ignore[script-injection]: reviewed
      - run: echo ok # actionlint:ignore expression -- reviewed
      - name: configured
        run: echo "${{ github.event.head_commit.message }}"
`)
	path := filepath.Join(dir, "workflow.yml")
	if err := os.WriteFile(path, workflow, 0o600); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "actionlint.yaml")
	if err := os.WriteFile(config, []byte(`lint:
  rules:
    conventions:
      forbidden-suppression:
        level: on
        options: {rules: [script-injection], report: all}
ignores:
  - rule: script-injection
    step: configured
`), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	command := Command{Stdout: &out, Stderr: &stderr, Acquisition: dependencycache.Acquisition{UserCacheDir: t.TempDir()}}
	args := []string{"actionlint", "check", "--verbose", "--offline", "--config", config, "--no-tool=shellcheck", "--no-tool=ruff", path}
	if status := command.MainContext(t.Context(), args); status != 1 {
		t.Fatalf("status=%d stdout=%s stderr=%s", status, &out, &stderr)
	}
	log := stderr.String()
	for _, want := range []string{
		"verbose: rule forbidden-suppression: 0 collected, 2 added during suppression evaluation, 2 reported\n",
		"verbose: rule inline-suppression: 0 collected, 1 added during suppression evaluation, 1 reported\n",
		"verbose: rule script-injection: 2 collected, 2 reported\n",
		"verbose: rule unused-suppression: 0 collected, 1 added during suppression evaluation, 1 reported\n",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("verbose log lacks %q:\n%s", want, log)
		}
	}
	for _, name := range []string{"forbidden-suppression", "inline-suppression", "unused-suppression"} {
		if !regexp.MustCompile(`(?m)^verbose: rules at \S+ from \S+ \(stable\): .*\b` + name + `\b`).MatchString(log) {
			t.Errorf("no rules at line names %s:\n%s", name, log)
		}
	}
}

func TestCheckVerboseExplainsRunContext(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	workflow := []byte(`name: Test
on: push
permissions: {}
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      # actionlint:ignore-next-line script-injection
      - run: echo "${{ github.event.head_commit.message }}"
`)
	path := filepath.Join(dir, "workflow.yml")
	if err := os.WriteFile(path, workflow, 0o600); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "actionlint.yaml")
	if err := os.WriteFile(config, []byte("lint:\n  rules:\n    security:\n      unpinned-reference: error\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	command := Command{Stdout: &out, Stderr: &stderr, Acquisition: dependencycache.Acquisition{UserCacheDir: t.TempDir()}}
	args := []string{"actionlint", "check", "--verbose", "--offline", "--config", config, "--no-tool=shellcheck", "--no-tool=ruff", "--ignore", "unpinned-reference", path}
	if status := command.MainContext(t.Context(), args); status != 0 {
		t.Fatalf("status=%d stdout=%s stderr=%s", status, &out, &stderr)
	}
	log := stderr.String()
	for _, want := range []string{
		"verbose: file: " + path + " sha256:" + sha256hex.Digest(workflow)[:12] + "\n",
		"verbose:   config file: " + config + " sha256:",
		"verbose:   setting: /lint/rules/security/unpinned-reference/level = \"error\" (" + config + ":4)\n",
		"verbose: ignore: --ignore unpinned-reference\n",
		"verbose: ignore: inline script-injection (" + path + ":9)\n",
		"verbose: tool: ruff inactive (disabled by --no-tool or disable-tools)\n",
		"verbose: tool: shellcheck inactive (disabled by --no-tool or disable-tools)\n",
		"verbose: network: offline\nverbose: GitHub token: none\nverbose: cache: ",
		"verbose: remote metadata: 0 available, 1 unavailable (offline 1)\n",
		"verbose: strict: false\nverbose: experimental: unset (effective false)\nverbose: no-ignore: false\nverbose: rules run: ",
		"verbose: rules at error from lint.rules.security.unpinned-reference (stable): unpinned-reference\n",
		"verbose: rule script-injection: 1 collected, 0 reported\n",
		"verbose: rule unpinned-reference: 1 collected, 0 reported\n",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("verbose log lacks %q:\n%s", want, log)
		}
	}
}

func TestWriteRunContextGroupsRuleSelections(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	run := assembly.RunContext{
		Flags:    assembly.ResultFlags{Experimental: new(true)},
		RulesRun: 4,
		RuleSelections: []assembly.RuleSelectionGroup{
			{Maturity: "stable", Level: "on", Source: "--strict", Rules: []string{"expression", "script-injection"}},
			{Maturity: "stable", Level: "error", Source: "lint.rules.security.unpinned-reference", Rules: []string{"unpinned-reference"}},
			{Maturity: "nursery", Level: "warn", Source: "--experimental=true", Rules: []string{"errexit-status"}},
		},
		Rules: []assembly.RuleOutcome{{Rule: "script-injection", Collected: 1, Reported: 1}},
	}
	if err := writeRunContext(&out, run); err != nil {
		t.Fatal(err)
	}
	want := `verbose: strict: false
verbose: experimental: true
verbose: no-ignore: false
verbose: rules run: 4
verbose: rules at on from --strict (stable): expression, script-injection
verbose: rules at error from lint.rules.security.unpinned-reference (stable): unpinned-reference
verbose: rules at warn from --experimental=true (nursery): errexit-status
verbose: rule script-injection: 1 collected, 1 reported
`
	if !strings.HasSuffix(out.String(), want) {
		t.Fatalf("run context lacks the rule selection lines:\n%s\nwant suffix:\n%s", &out, want)
	}
}

func TestWriteRunContextShowsEffectiveExperimental(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	run := assembly.RunContext{Flags: assembly.ResultFlags{EffectiveExperimental: []report.ExperimentalSetting{{}, {Configured: true}, {Value: true, Configured: true}}}}
	if err := writeRunContext(&out, run); err != nil {
		t.Fatal(err)
	}
	want := "verbose: strict: false\nverbose: experimental: unset (effective false, false from lint.experimental, true from lint.experimental)\nverbose: no-ignore: false\nverbose: rules run: 0\n"
	if !strings.Contains(out.String(), want) {
		t.Fatalf("run context lacks %q:\n%s", want, &out)
	}
}

func TestCheckVerboseExplainsRuleSelection(t *testing.T) {
	t.Parallel()
	action := `name: Probe
description: Probe
inputs:
  extraArgs:
    description: Extra formatter arguments
    default: ''
runs:
  using: composite
  steps:
    - shell: bash
      run: npx -y formatter ${{ inputs.extraArgs }}
`
	for _, tc := range []struct {
		flags  []string
		reason string
		want   []string
	}{
		{nil, "default", []string{
			"verbose: strict: false\nverbose: experimental: unset (effective false)\nverbose: no-ignore: false\nverbose: rules run: ",
			"verbose: rules at off from default (nursery): errexit-status, workflow-command-syntax\n",
		}},
		{[]string{"--strict", "--experimental"}, "--strict", []string{
			"verbose: strict: true\nverbose: experimental: true\nverbose: no-ignore: false\nverbose: rules run: ",
			"verbose: rules at error from --strict (stable): invalid-output-file, local-action-pre-hook, runtime-lifecycle\n",
			"verbose: rules at warn from --experimental=true (nursery): errexit-status, workflow-command-syntax\n",
		}},
	} {
		var out, stderr bytes.Buffer
		command := Command{Stdin: strings.NewReader(action), Stdout: &out, Stderr: &stderr, Acquisition: dependencycache.Acquisition{UserCacheDir: t.TempDir()}}
		args := append([]string{"actionlint", "check", "-v", "--no-config", "--no-tools", "--offline", "--stdin-filename", "action.yml"}, tc.flags...)
		if status := command.MainContext(t.Context(), append(args, "-")); status != 1 {
			t.Fatalf("%v: status=%d stdout=%s stderr=%s", tc.flags, status, &out, &stderr)
		}
		log := stderr.String()
		selected := regexp.MustCompile(`(?m)^verbose: rules at on from ` + regexp.QuoteMeta(tc.reason) + ` \(stable\): .*\bscript-interpolation\b`)
		if !selected.MatchString(log) {
			t.Errorf("%v: no %s line selects script-interpolation:\n%s", tc.flags, tc.reason, log)
		}
		for _, want := range tc.want {
			if !strings.Contains(log, want) {
				t.Errorf("%v: verbose log lacks %q:\n%s", tc.flags, want, log)
			}
		}
	}
}

func TestCheckVerboseReadsExperimentalFromOverrides(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "workflow.yml")
	if err := os.WriteFile(path, []byte("on: push\npermissions: {}\njobs:\n  check:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "actionlint.yaml")
	if err := os.WriteFile(config, []byte("overrides:\n  - includes: ['**']\n    lint: {experimental: true}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	command := Command{Stdout: &out, Stderr: &stderr, Acquisition: dependencycache.Acquisition{UserCacheDir: t.TempDir()}}
	args := []string{"actionlint", "check", "-v", "--offline", "--config", config, "--no-tools", path}
	if status := command.MainContext(t.Context(), args); status != 0 {
		t.Fatalf("status=%d stdout=%s stderr=%s", status, &out, &stderr)
	}
	for _, want := range []string{
		"verbose: strict: false\nverbose: experimental: unset (effective true from lint.experimental)\nverbose: no-ignore: false\nverbose: rules run: ",
		"verbose: rules at warn from lint.experimental=true (nursery): errexit-status",
	} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("verbose log lacks %q:\n%s", want, &stderr)
		}
	}
}
