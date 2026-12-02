package workflowrun

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/workflowrun/assets"
)

func TestDockerfileStageEnvironmentAndCommand(t *testing.T) {
	t.Parallel()
	dockerfile := `FROM scratch AS base
ARG BASE=prod
ARG FLAVOUR=$BASE
ARG MODE=debug
ENV MODE=release
ENV A=old
ENV A=new B=$A
CMD ["inherited"]
FROM base AS child
RUN ["env"]
CMD ["hello"]
ENTRYPOINT ["/bin/echo"]
`
	var env map[string]string
	r := run{
		ctx: t.Context(),
		invoke: func(_ context.Context, c Command) (Result, error) {
			if c.Script == "cat '/workspace/Dockerfile'" {
				return Result{Stdout: dockerfile}, nil
			}
			return Result{}, nil
		},
		req: Request{Put: func(_ context.Context, _, name string, b []byte) error {
			if !strings.HasSuffix(name, "/config.json") {
				return nil
			}
			var spec struct{ Process struct{ Env []string } }
			if err := json.Unmarshal(b, &spec); err != nil {
				return err
			}
			env = map[string]string{}
			for _, item := range spec.Process.Env {
				k, v, _ := strings.Cut(item, "=")
				env[k] = v
			}
			return nil
		}},
	}
	img, err := r.build("/workspace", "Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	delete(env, "PATH")
	if !maps.Equal(env, map[string]string{"BASE": "prod", "FLAVOUR": "prod", "MODE": "release", "A": "new", "B": "old"}) {
		t.Errorf("RUN environment %v", env)
	}
	if !slices.Equal(img.Config.Entrypoint, []string{"/bin/echo"}) || !slices.Equal(img.Config.Cmd, []string{"hello"}) {
		t.Errorf("entrypoint %v, cmd %v", img.Config.Entrypoint, img.Config.Cmd)
	}
}

func TestDockerActionHookConditions(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		exit int
		want []string
	}{
		{"successful main", 0, []string{"main"}},
		{"failed main", 1, []string{"main", "post"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var commands []string
			r := run{
				ctx:       t.Context(),
				req:       Request{Put: func(context.Context, string, string, []byte) error { return nil }},
				env:       map[string]string{},
				installed: map[string]bool{engine: true},
				pulled:    map[string]rootImage{"docker://test": {Image: &assets.Image{}, root: "/image"}},
				invoke: func(_ context.Context, c Command) (Result, error) {
					if len(c.Argv) > 0 {
						commands = append(commands, c.Argv[0])
						if c.Argv[0] == "main" {
							return Result{Code: tt.exit}, nil
						}
					}
					return Result{}, nil
				},
			}
			hooks := actionmeta.Runs{Image: "docker://test", Entrypoint: "main", PreEntrypoint: "pre", PostEntrypoint: "post", PreIf: "failure()", PostIf: "failure()"}
			step := &definition.Step{}
			vars := variables{}
			res, err := r.dockerAction(hooks, step, "test", "/workspace", nil, vars, &definition.ExecAction{})
			if err != nil {
				t.Fatal(err)
			}
			r.record(step, "test", "steps.test", res, vars)
			for _, post := range r.posts {
				if err := post(); err != nil {
					t.Fatal(err)
				}
			}
			if !slices.Equal(commands, tt.want) {
				t.Errorf("entrypoints %v, want %v", commands, tt.want)
			}
		})
	}
}
