package workflow_test

import "testing"

const jobAfterTriggers = `permissions: {}
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo
`

func TestRepeatedTriggerValuesAreReported(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, triggers string
		want           []string
	}{
		{"activity types", `on:
  issues:
    types: [opened, edited, reopened, reopened]
  pull_request_target:
    types: [opened, edited, reopened, synchronize, reopened, ready_for_review]
`, []string{
			`test.yaml:3:39: activity type "reopened" is listed more than once for "issues" event. previously listed at line:3,col:29 [events]`,
			`test.yaml:5:52: activity type "reopened" is listed more than once for "pull_request_target" event. previously listed at line:5,col:29 [events]`,
		}},
		{"three times", "on: {issues: {types: [opened, opened, opened]}}\n", []string{
			`test.yaml:1:31: activity type "opened" is listed more than once for "issues" event. previously listed at line:1,col:23 [events]`,
			`test.yaml:1:39: activity type "opened" is listed more than once for "issues" event. previously listed at line:1,col:23 [events]`,
		}},
		{"custom activity types", "on: {repository_dispatch: {types: [deploy, deploy]}}\n", []string{
			`test.yaml:1:44: activity type "deploy" is listed more than once for "repository_dispatch" event. previously listed at line:1,col:36 [events]`,
		}},
		{"image versions", "on: {image_version: {types: [ready, ready], names: [a, a], versions: ['1.*', '1.*']}}\n", []string{
			`test.yaml:1:37: activity type "ready" is listed more than once for "image_version" event. previously listed at line:1,col:30 [events]`,
			`test.yaml:1:56: pattern "a" is listed more than once in "names" filter of "image_version" event. previously listed at line:1,col:53 [events]`,
			`test.yaml:1:78: pattern "1.*" is listed more than once in "versions" filter of "image_version" event. previously listed at line:1,col:71 [events]`,
		}},
		{"events in any case", "on: [push, workflow_dispatch, PUSH]\n", []string{
			`test.yaml:1:31: event "push" is listed more than once in "on" section. previously listed at line:1,col:6 [events]`,
		}},
		{"every event kind", "on: [schedule, schedule, repository_dispatch, repository_dispatch, workflow_call, workflow_call, workflow_dispatch, workflow_dispatch, image_version, image_version]\n", []string{
			`test.yaml:1:16: event "schedule" is listed more than once in "on" section. previously listed at line:1,col:6 [events]`,
			`test.yaml:1:47: event "repository_dispatch" is listed more than once in "on" section. previously listed at line:1,col:26 [events]`,
			`test.yaml:1:83: event "workflow_call" is listed more than once in "on" section. previously listed at line:1,col:68 [events]`,
			`test.yaml:1:117: event "workflow_dispatch" is listed more than once in "on" section. previously listed at line:1,col:98 [events]`,
			`test.yaml:1:151: event "image_version" is listed more than once in "on" section. previously listed at line:1,col:136 [events]`,
		}},
		{"filters", `on:
  push:
    branches: [master, master]
    tags: [v1, v1]
    paths: ['src/**', "src/**"]
  pull_request:
    branches-ignore: [dev, dev]
    paths-ignore: [docs, docs]
`, []string{
			`test.yaml:3:24: pattern "master" is listed more than once in "branches" filter of "push" event. previously listed at line:3,col:16 [events]`,
			`test.yaml:4:16: pattern "v1" is listed more than once in "tags" filter of "push" event. previously listed at line:4,col:12 [events]`,
			`test.yaml:5:23: pattern "src/**" is listed more than once in "paths" filter of "push" event. previously listed at line:5,col:13 [events]`,
			`test.yaml:7:28: pattern "dev" is listed more than once in "branches-ignore" filter of "pull_request" event. previously listed at line:7,col:23 [events]`,
			`test.yaml:8:26: pattern "docs" is listed more than once in "paths-ignore" filter of "pull_request" event. previously listed at line:8,col:20 [events]`,
		}},
		{"ignored tags", "on: {push: {tags-ignore: [v1, v1]}}\n", []string{
			`test.yaml:1:31: pattern "v1" is listed more than once in "tags-ignore" filter of "push" event. previously listed at line:1,col:27 [events]`,
		}},
		{"workflows", "on: {workflow_run: {workflows: [Build, Build]}}\n", []string{
			`test.yaml:1:40: pattern "Build" is listed more than once in "workflows" filter of "workflow_run" event. previously listed at line:1,col:33 [events]`,
		}},
		{"repeated exclusion", "on: {push: {branches: ['**', '!dev', '!dev']}}\n", []string{
			`test.yaml:1:38: pattern "!dev" is listed more than once in "branches" filter of "push" event. previously listed at line:1,col:30 [events]`,
		}},
		{"schedules", `on:
  schedule:
    - cron: '0 5 * * *'
    - cron: '0 5 * * *'
    - cron: '0 6 * * *'
      timezone: Europe/Amsterdam
    - cron: '0 6 * * *'
      timezone: Europe/Amsterdam
`, []string{
			`test.yaml:4:13: cron "0 5 * * *" is listed more than once in "schedule" section. previously listed at line:3,col:13 [events]`,
			`test.yaml:7:13: cron "0 6 * * *" is listed more than once in "schedule" section. previously listed at line:5,col:13 [events]`,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			requireWorkflowFindings(t, tc.triggers+jobAfterTriggers, tc.want...)
		})
	}
}

// "A matching positive pattern after a negative match will include the Git ref again."
//
// https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#onpushbranchestagsbranches-ignoretags-ignore
func TestTriggerValuesThatChangeTheResultAreAccepted(t *testing.T) {
	t.Parallel()
	for _, triggers := range []string{
		"on: {push: {branches: ['feature/**', '!feature/a*', 'feature/**']}}\n",
		"on: {push: {paths: ['!docs/**', '**', '!docs/**']}}\n",
		"on: {push: {branches: [master], tags: [master], paths: [master]}, pull_request: {branches: [master]}}\n",
		"on: {issues: {types: [opened]}, pull_request: {types: [opened]}}\n",
		"on: {push: {branches: [master, Master]}}\n",
		"on: {schedule: [{cron: '0 5 * * *'}, {cron: '0 5 * * *', timezone: Europe/Amsterdam}]}\n",
		"on: {workflow_run: {workflows: [Build, \"${{ '!Build' }}\", Build]}}\n",
	} {
		t.Run(triggers, func(t *testing.T) {
			t.Parallel()
			requireWorkflowFindings(t, triggers+jobAfterTriggers)
		})
	}
}
