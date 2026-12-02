package workflowrun

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"actionlint.kjanat.dev/v2/internal/workflowrun/assets"
)

func TestStepEnvironmentWhenRenderingScripts(t *testing.T) {
	t.Parallel()
	source := `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    env: {MODE: job}
    steps:
      - env: {MODE: step}
        run: echo ${{ env.MODE }}
      - run: echo ${{ env.MODE }}
`
	report, err := Run(t.Context(), source, Request{}, func(_ context.Context, c Command) (Result, error) {
		return Result{Stdout: c.Script + " " + c.Env["MODE"]}, nil
	})
	if err != nil || len(report.Steps) != 2 || report.Steps[0].Stdout != "echo step step" || report.Steps[1].Stdout != "echo job job" {
		t.Fatalf("steps %+v, error %v", report.Steps, err)
	}
}

func TestSkippedStepOutput(t *testing.T) {
	t.Parallel()
	source := `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - id: build
        if: false
        run: not-run
      - if: steps.build.outputs.ready == 'true'
        run: not-run
      - run: echo [${{ steps.build.outputs.ready }}]
`
	report, err := Run(t.Context(), source, Request{}, func(_ context.Context, c Command) (Result, error) {
		return Result{Stdout: c.Script}, nil
	})
	if err != nil || len(report.Steps) != 3 || report.Steps[0].Status != "skipped" || report.Steps[1].Status != "skipped" || report.Steps[2].Stdout != "echo []" {
		t.Fatalf("steps %+v, error %v", report.Steps, err)
	}
}

func TestCompositeStatusAfterJobFailure(t *testing.T) {
	t.Parallel()
	source := `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - id: fail
        run: exit 7
      - id: cleanup
        if: always()
        uses: ./cleanup
      - id: check
        if: failure() && steps.cleanup.conclusion == 'success'
        run: check
`
	action := `name: cleanup
description: cleanup
runs:
  using: composite
  steps:
    - id: child
      shell: sh
      run: cleanup
`
	var executed []string
	report, err := Run(t.Context(), source, Request{Actions: map[string]string{"./cleanup": action}}, func(_ context.Context, c Command) (Result, error) {
		executed = append(executed, c.ID)
		if c.ID == "fail" {
			return Result{Code: 7}, nil
		}
		return Result{}, nil
	})
	if err != nil || report.Code != 7 || !slices.Equal(executed, []string{"fail", "cleanup/child", "check"}) {
		t.Fatalf("executed %v, report %+v, error %v", executed, report, err)
	}
}

func TestNodeActionPhaseEnvironmentAndDeadline(t *testing.T) {
	t.Parallel()
	source := `on: push
jobs:
  test:
    runs-on: ubuntu-latest
    timeout-minutes: 3
    env: {PHASE: before}
    steps:
      - id: build
        uses: ./build
        timeout-minutes: 1
        env: {OVERRIDE: step}
      - id: finish
        run: cleanup
`
	action := `name: build
description: build
runs:
  using: node24
  pre: pre.js
  main: main.js
  post: post.js
`
	req := Request{Actions: map[string]string{"./build": action}, Assets: &assets.Store{}, PutRuntime: func(ctx context.Context, _, _, _ string) error {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 3*time.Minute {
			return errors.New("missing job deadline during runtime setup")
		}
		return nil
	}}
	var phases []string
	report, err := Run(t.Context(), source, req, func(ctx context.Context, c Command) (Result, error) {
		switch c.ID {
		case "build/pre":
			phases = append(phases, c.ID)
			return Result{Environment: map[string]string{"PHASE": "pre", "OVERRIDE": "job"}}, nil
		case "build", "build/post":
			phases = append(phases, c.ID)
			want := map[string]string{"build": "pre", "build/post": "after"}[c.ID]
			if c.Env["PHASE"] != want || c.Env["OVERRIDE"] != "step" {
				return Result{}, fmt.Errorf("%s got PHASE=%q OVERRIDE=%q", c.ID, c.Env["PHASE"], c.Env["OVERRIDE"])
			}
			if c.ID == "build" {
				deadline, ok := ctx.Deadline()
				if remaining := time.Until(deadline); !ok || remaining <= 0 || remaining > time.Minute {
					return Result{}, fmt.Errorf("main deadline %v, present %v", remaining, ok)
				}
			}
		case "finish":
			return Result{Environment: map[string]string{"PHASE": "after"}}, nil
		}
		return Result{}, nil
	})
	if err != nil || report.Code != 0 || !slices.Equal(phases, []string{"build/pre", "build", "build/post"}) {
		t.Fatalf("action phases %v, report %+v, error %v", phases, report, err)
	}
}
