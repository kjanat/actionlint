package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/results/edits"
)

const workflowAfterTriggers = "permissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo\n"

func TestFixRepeatedTriggerValues(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, triggers, fixed string }{
		{
			"end and middle of a flow list",
			"on:\n  issues:\n    types: [opened, edited, reopened, reopened]\n  pull_request_target:\n    types: [opened, edited, reopened, synchronize, reopened, ready_for_review]\n",
			"on:\n  issues:\n    types: [opened, edited, reopened]\n  pull_request_target:\n    types: [opened, edited, reopened, synchronize, ready_for_review]\n",
		},
		{"three times in a flow list", "on: {issues: {types: [opened, opened, opened]}}\n", "on: {issues: {types: [opened]}}\n"},
		{"comment after a flow list", "on: [push, push] # both\n", "on: [push] # both\n"},
		{"event in another case", "on: [push, PUSH, workflow_dispatch]\n", "on: [push, workflow_dispatch]\n"},
		{"quoted patterns", "on: {push: {paths: ['é/**', \"é/**\", 'src/**']}}\n", "on: {push: {paths: ['é/**', 'src/**']}}\n"},
		{"apostrophe in both quoting styles", "on: {push: {paths: [\"'\", '''']}}\n", "on: {push: {paths: [\"'\"]}}\n"},
		{"apostrophe at the end of a pattern", "on: {push: {paths: ['a''', 'a''', b]}}\n", "on: {push: {paths: ['a''', b]}}\n"},
		{
			"flow list on several lines",
			"on:\n  issues:\n    types: [\n      opened,\n      reopened,\n      reopened,\n    ]\n",
			"on:\n  issues:\n    types: [\n      opened,\n      reopened,\n    ]\n",
		},
		{
			"three times in a block list",
			"on:\n  push:\n    branches:\n      - master\n      - master\n      - master\n      - dev\n",
			"on:\n  push:\n    branches:\n      - master\n      - dev\n",
		},
		{
			"comment on the kept block entry",
			"on:\n  push:\n    branches:\n      - master # default\n\n      -   master  \n    tags: [v1]\n",
			"on:\n  push:\n    branches:\n      - master # default\n    tags: [v1]\n",
		},
		{
			"options of a choice input",
			"on:\n  workflow_dispatch:\n    inputs:\n      level:\n        type: choice\n        options: [low, high, low]\n",
			"on:\n  workflow_dispatch:\n    inputs:\n      level:\n        type: choice\n        options: [low, high]\n",
		},
	} {
		for _, ending := range []string{"\n", "\r\n"} {
			t.Run(tc.name+strings.ReplaceAll(ending, "\r", "\\r"), func(t *testing.T) {
				t.Parallel()
				path := filepath.Join(t.TempDir(), "workflow.yml")
				before := strings.ReplaceAll(tc.triggers+workflowAfterTriggers, "\n", ending)
				if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
					t.Fatal(err)
				}
				args := []string{"fix", "--norc", path}
				if got := testRunCommand("", append(args, "--quiet")...); got.Status != 0 {
					t.Fatalf("fix: %+v", got)
				}
				written, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if want := strings.ReplaceAll(tc.fixed+workflowAfterTriggers, "\n", ending); string(written) != want {
					t.Fatalf("fixed source:\n%q\nwant:\n%q", written, want)
				}
				if plan, got := previewFix(t, args...); got.Status != 0 || len(plan.Changes) != 0 {
					t.Fatalf("second application changed the source: %+v; plan=%+v", got, plan)
				}
			})
		}
	}
}

func TestFixRepeatedCronNeedsReview(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "workflow.yml")
	before := "on:\n  schedule:\n    - cron: '0 5 * * *'\n    - cron: '0 5 * * *'\n" + workflowAfterTriggers
	after := "on:\n  schedule:\n    - cron: '0 5 * * *'\n" + workflowAfterTriggers
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, got := previewFix(t, "fix", "--norc", path)
	if len(plan.Changes) != 0 || len(plan.Skipped) != 1 || plan.Skipped[0].Reason != edits.SkipReviewRequired {
		t.Fatalf("incorrect preview: %+v; plan=%+v", got, plan)
	}
	plan, got = previewFix(t, "fix", "--norc", "--include-suggested", path)
	if len(plan.Changes) != 1 || plan.Changes[0].After != after {
		t.Fatalf("incorrect preview with suggested fixes: %+v; plan=%+v", got, plan)
	}
}

func TestRepeatedTriggerValuesWithoutAFix(t *testing.T) {
	t.Parallel()
	for name, triggers := range map[string]string{
		"comment on the repeated block entry":    "on:\n  push:\n    branches:\n      - master\n      - master # default\n",
		"comment above the repeated block entry": "on:\n  push:\n    branches:\n      - master\n      # default\n      - master\n",
		"comment between flow entries":           "on:\n  push:\n    branches: [\n      master, # default\n      master\n    ]\n",
		"comment on the repeated flow entry":     "on:\n  push:\n    branches: [\n      master,\n      master # default\n    ]\n",
		"alias of the first entry":               "on: {push: {branches: [&default master, *default]}}\n",
		"anchor on the repeated entry":           "on: {push: {branches: [master, &default master]}, pull_request: {branches: [*default]}}\n",
		"escaped quotation mark":                 "on: {push: {paths: ['\"', \"\\\"\"]}}\n",
		"escaped entry":                          "on: {push: {branches: [master, \"m\\u0061ster\"]}}\n",
		"cron with a time zone":                  "on:\n  schedule:\n    - cron: '0 5 * * *'\n      timezone: Europe/Amsterdam\n    - cron: '0 5 * * *'\n      timezone: Europe/Amsterdam\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "workflow.yml")
			if err := os.WriteFile(path, []byte(triggers+workflowAfterTriggers), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := testRunCommand("", "check", "--norc", path); !strings.Contains(got.Stdout+got.Stderr, "duplicate-trigger-value") {
				t.Fatalf("missing finding: %+v", got)
			}
			plan, got := previewFix(t, "fix", "--norc", "--include-suggested", path)
			if len(plan.Changes) != 0 || len(plan.Skipped) != 0 {
				t.Fatalf("offered a fix: %+v; plan=%+v", got, plan)
			}
		})
	}
}
