package workflowrun

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"actionlint.kjanat.dev/v2/internal/workflowrun/assets"
	"github.com/moby/buildkit/frontend/dockerfile/parser"
	"github.com/moby/buildkit/frontend/dockerfile/shell"
)

func (r *run) guestText(script string) (string, error) {
	out, err := r.invoke(r.ctx, Command{Session: r.session, Rich: true, Directory: "/", Shell: "sh", Script: script})
	if err != nil {
		return "", err
	}
	if out.Code != 0 {
		return "", fmt.Errorf("guest: %s", out.Stderr)
	}
	return out.Stdout, nil
}

func buildPath(cwd, s string) string {
	if path.IsAbs(s) {
		return path.Clean(s)
	}
	return path.Join("/", cwd, s)
}

func (r *run) build(dir, file string) (rootImage, error) {
	var stage rootImage
	if path.IsAbs(file) || strings.HasPrefix(path.Clean(file), "../") || path.Clean(file) == ".." {
		return stage, fmt.Errorf("invalid Dockerfile path %q", file)
	}
	source, err := r.guestText("cat " + quote(path.Join(dir, file)))
	if err != nil {
		return stage, err
	}
	ast, err := parser.Parse(strings.NewReader(source))
	if err != nil {
		return stage, err
	}
	lex := shell.NewLex(ast.EscapeToken)
	type buildStage struct {
		rootImage
		args map[string]string
	}
	stages := map[string]buildStage{}
	var contextDir string
	var cmdSet bool
	var name string
	count := 0
	globals := map[string]string{}
	args := map[string]string{}
	shellCmd := []string{"/bin/sh", "-c"}
	expand := func(v string) (string, error) {
		env := []string{}
		for k, x := range args {
			env = append(env, k+"="+x)
		}
		if stage.Image != nil {
			env = append(env, stage.Config.Env...)
		}
		v, _, err := lex.ProcessWord(v, shell.EnvsFromSlice(env))
		return v, err
	}
	run := func(cmd []string, m []mount, root bool) error {
		r.containerCount++
		id := "build-" + strconv.Itoa(r.containerCount)
		env := maps.Clone(args)
		for _, pair := range stage.Config.Env {
			key, _, _ := strings.Cut(pair, "=")
			delete(env, key)
		}
		cfg := containerConfig{build: true, args: cmd, env: env, mounts: m}
		if root {
			cfg.user = "0:0"
			cfg.cwd = "/"
		}
		start, err := r.start(id, stage, cfg, false)
		if err != nil {
			return err
		}
		return r.system(start)
	}
	for _, line := range ast.AST.Children {
		op := strings.ToUpper(line.Value)
		var values []string
		for n := line.Next; n != nil; n = n.Next {
			values = append(values, n.Value)
		}
		fail := func(err error) (rootImage, error) {
			return rootImage{}, fmt.Errorf("%s:%d: %s: %w", file, line.StartLine, op, err)
		}
		if len(line.Heredocs) > 0 {
			return fail(errors.New("heredocs unsupported"))
		}
		if len(line.Flags) > 0 && op != "COPY" && op != "FROM" {
			return fail(fmt.Errorf("unsupported flags %v", line.Flags))
		}
		if op == "ARG" {
			for _, x := range values {
				k, val, ok := strings.Cut(x, "=")
				if ok {
					val, err = expand(val)
					if err != nil {
						return fail(err)
					}
				} else if inherited, exists := args[k]; exists {
					val = inherited
				} else {
					val = globals[k]
				}
				args[k] = val
				if stage.Image == nil {
					globals[k] = val
				}
			}
			continue
		}
		if op == "FROM" {
			if len(values) != 1 && (len(values) != 3 || !strings.EqualFold(values[1], "AS")) {
				return fail(errors.New("invalid FROM"))
			}
			if stage.Image != nil {
				saved := buildStage{stage, args}
				stages[strconv.Itoa(count-1)] = saved
				if name != "" {
					stages[name] = saved
				}
			}
			args = maps.Clone(globals)
			stage = rootImage{}
			image, err := expand(values[0])
			if err != nil {
				return fail(err)
			}
			for _, flag := range line.Flags {
				if flag != "--platform=linux/arm64" {
					return fail(fmt.Errorf("unsupported platform %s", flag))
				}
			}
			var parent rootImage
			args = map[string]string{}
			if image == "scratch" {
				parent = rootImage{Image: &assets.Image{}}
			} else if s, ok := stages[strings.ToLower(image)]; ok {
				parent = s.rootImage
				args = maps.Clone(s.args)
			} else {
				parent, err = r.pull(image, "", "")
				if err != nil {
					return fail(err)
				}
			}
			count++
			name = ""
			if len(values) == 3 {
				name = strings.ToLower(values[2])
			}
			r.containerCount++
			root := engine + "/builds/" + strconv.Itoa(r.containerCount)
			setup := "mkdir -p " + root
			if parent.root != "" {
				setup += "; cp -a " + quote(parent.root+"/.") + " " + root + "/"
			}
			if err = r.system(setup); err != nil {
				return fail(err)
			}
			stage = rootImage{&assets.Image{Config: parent.Config}, root}
			stage.Config.Env = slices.Clone(parent.Config.Env)
			shellCmd = []string{"/bin/sh", "-c"}
			cmdSet = false
			continue
		}
		if stage.Image == nil {
			return fail(errors.New("missing FROM"))
		}
		commands := func() []string {
			if line.Attributes["json"] {
				return values
			}
			return append(slices.Clone(shellCmd), strings.Join(values, " "))
		}
		switch op {
		case "RUN":
			if err = run(commands(), nil, false); err != nil {
				return fail(err)
			}
		case "SHELL":
			if !line.Attributes["json"] || len(values) == 0 {
				return fail(errors.New("expected nonempty JSON command"))
			}
			shellCmd = values
		case "ENTRYPOINT":
			stage.Config.Entrypoint = commands()
			if !cmdSet {
				stage.Config.Cmd = nil
			}
		case "CMD":
			cmdSet = true
			stage.Config.Cmd = commands()
		case "WORKDIR":
			val, e := expand(strings.Join(values, " "))
			if e != nil {
				return fail(e)
			}
			stage.Config.WorkingDir = buildPath(stage.Config.WorkingDir, val)
			if e = run([]string{"/run/actionlint/busybox", "mkdir", "-p", stage.Config.WorkingDir}, nil, true); e != nil {
				return fail(e)
			}
		case "USER":
			stage.Config.User, err = expand(strings.Join(values, " "))
			if err != nil {
				return fail(err)
			}
		case "ENV":
			nextEnv := slices.Clone(stage.Config.Env)
			for i := 0; i+2 < len(values); i += 3 {
				k := values[i]
				v, e := expand(values[i+1])
				if e != nil {
					return fail(e)
				}
				nextEnv = slices.DeleteFunc(nextEnv, func(x string) bool { return strings.HasPrefix(x, k+"=") })
				nextEnv = append(nextEnv, k+"="+v)
			}
			stage.Config.Env = nextEnv
		case "COPY":
			if len(values) < 2 {
				return fail(errors.New("expected source and destination"))
			}
			src := dir
			mode, owner := "", ""
			for _, f := range line.Flags {
				k, v, ok := strings.Cut(f, "=")
				if !ok {
					return fail(fmt.Errorf("invalid flag %s", f))
				}
				switch k {
				case "--from":
					if prior, ok := stages[strings.ToLower(v)]; ok {
						src = prior.root
					} else {
						prior, err := r.pull(v, "", "")
						if err != nil {
							return fail(err)
						}
						src = prior.root
					}
				case "--chmod":
					mode = v
				case "--chown":
					owner = v
				default:
					return fail(fmt.Errorf("unsupported flag %s", k))
				}
			}
			// BuildKit applies the context ignore rules before files become visible.
			if src == dir {
				if contextDir == "" {
					contextDir, err = r.buildContext(dir, file)
					if err != nil {
						return fail(err)
					}
				}
				src = contextDir
			}
			dest, e := expand(values[len(values)-1])
			if e != nil {
				return fail(e)
			}
			isDir := len(values) > 2 || strings.HasSuffix(dest, "/") || dest == "."
			dest = buildPath(stage.Config.WorkingDir, dest)
			for _, f := range values[:len(values)-1] {
				f, e = expand(f)
				if e != nil {
					return fail(e)
				}
				if strings.Contains(f, "://") {
					return fail(errors.New("remote ADD source unsupported"))
				}
				clean := path.Clean("/" + f)
				srcPath := "/run/actionlint/context" + clean
				copyCmd := `bb=/run/actionlint/busybox; src=$1; dest=$2
if [ -d "$src" ]; then "$bb" mkdir -p "$dest"; "$bb" cp -a "$src/." "$dest/"
else
if [ "$3" = true ]; then "$bb" mkdir -p "$dest"; else "$bb" mkdir -p "$("$bb" dirname "$dest")"; fi
"$bb" cp -a "$src" "$dest"
[ ! -d "$dest" ] || dest="$dest/${src##*/}"
fi
if [ -n "$4" ]; then "$bb" chmod -R "$4" "$dest"; fi
if [ -n "$5" ]; then "$bb" chown -R "$5" "$dest"; fi`
				if e = run([]string{"/run/actionlint/busybox", "sh", "-ec", copyCmd, "copy", srcPath, dest, strconv.FormatBool(isDir), mode, owner}, []mount{bind(src, "/run/actionlint/context", true)}, true); e != nil {
					return fail(e)
				}
			}
		case "LABEL", "MAINTAINER", "EXPOSE", "STOPSIGNAL": // These declarations do not alter an action's command or root filesystem.
		default:
			return fail(errors.New("unsupported Dockerfile instruction"))
		}
	}
	if stage.Image == nil {
		return stage, errors.New("empty Dockerfile")
	}
	return stage, nil
}
