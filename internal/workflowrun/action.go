package workflowrun

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"strings"

	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
)

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
func jobNeedsTools(job *definition.Job) bool {
	if job.Container != nil || job.Services != nil {
		return true
	}
	for _, s := range job.Steps {
		if _, ok := s.Exec.(*definition.ExecAction); ok {
			return true
		}
	}
	return false
}

func (r *run) system(script string) error {
	out, err := r.invoke(r.ctx, Command{Session: r.session, Rich: r.rich, Directory: "/", Shell: "sh", Script: script})
	if err != nil {
		return err
	}
	if out.Code != 0 {
		return fmt.Errorf("prepare guest: %s (exit %d)", strings.TrimSpace(out.Stderr), out.Code)
	}
	return nil
}

func (r *run) put(name string, b []byte) error {
	if r.req.Put == nil {
		return errors.New("guest file transfer unavailable")
	}
	return r.req.Put(r.ctx, r.session, name, b)
}

func (r *run) action(name string) (string, string, error) {
	if strings.HasPrefix(name, "./") {
		s, ok := r.actions[name]
		if !ok {
			return "", "", fmt.Errorf("unknown local action %q", name)
		}
		return s, path.Join("/workspace", name), nil
	}
	if r.req.Assets == nil {
		return "", "", fmt.Errorf("action resolver unavailable for %s", name)
	}
	a, err := r.req.Assets.Action(r.ctx, name)
	if err != nil {
		return "", "", err
	}
	if !r.installed[a.RepositoryRoot] {
		f := "/tmp/actionlint-repository.tar"
		if err = r.put(f, a.Archive); err != nil {
			return "", "", err
		}
		if err = r.system("mkdir -p " + quote(a.RepositoryRoot) + " && tar -xf " + quote(f) + " -C " + quote(a.RepositoryRoot)); err != nil {
			return "", "", err
		}
		r.installed[a.RepositoryRoot] = true
	}
	if r.actionRoots == nil {
		r.actionRoots = map[string]string{}
	}
	r.actionRoots[a.Directory] = a.RepositoryRoot
	return a.Manifest, a.Directory, nil
}

const guestBase = "/opt/actionlint/debian"

func (r *run) base() error {
	if r.installed[guestBase] {
		return nil
	}
	if r.req.Assets == nil {
		return errors.New("guest assets unavailable")
	}
	const img = "/opt/actionlint/debian.erofs"
	var err error
	if r.req.PutRuntime != nil {
		err = r.req.PutRuntime(r.ctx, r.session, "debian.erofs", img)
	} else {
		var b []byte
		b, err = r.req.Assets.Debian(r.ctx)
		if err == nil {
			err = r.put(img, b)
		}
	}
	if err != nil {
		return err
	}
	if err = r.system("mkdir -p " + guestBase + "; mount -t erofs -o ro,loop " + img + " " + guestBase); err != nil {
		return err
	}
	r.installed[guestBase] = true
	return nil
}

func (r *run) node(using string) (string, error) {
	node := "/opt/actionlint/" + using + "/bin/node"
	if r.installed[node] {
		return node, nil
	}
	if err := r.base(); err != nil {
		return "", err
	}
	var err error
	if r.req.PutRuntime != nil {
		err = r.req.PutRuntime(r.ctx, r.session, using+".tgz", node)
	} else {
		var b []byte
		b, err = r.req.Assets.Node(r.ctx, using)
		if err == nil {
			err = r.put(node, b)
		}
	}
	if err != nil {
		return "", err
	}
	// The official ARM64 Node distribution uses Debian's glibc interpreter.
	if err = r.system("mkdir -p /lib /opt/actionlint/tools /tmp/actionlint-runner /root; ln -sf " + guestBase + "/usr/bin/tar /opt/actionlint/tools/tar; ln -sf " + guestBase + "/usr/lib/aarch64-linux-gnu/ld-linux-aarch64.so.1 /lib/ld-linux-aarch64.so.1; chmod 755 " + node); err != nil {
		return "", err
	}
	r.installed[node] = true
	return node, nil
}

func (r *run) javascript(meta actionmeta.Runs, step *definition.Step, label, dir string, inputs, vars variables) (Result, error) {
	node, err := r.node(meta.Using)
	if err != nil {
		return Result{}, err
	}

	env := map[string]string{}
	if err = applyEnv(env, step.Env, vars); err != nil {
		return Result{}, err
	}
	for k, v := range inputs {
		if name, ok := strings.CutPrefix(k, "inputs."); ok {
			env["INPUT_"+strings.ToUpper(strings.ReplaceAll(name, " ", "_"))] = fmt.Sprint(v)
		}
	}
	env["GITHUB_ACTION_PATH"] = dir
	if r.results != nil {
		env["RUNNER_TEMP"] = "/tmp/actionlint-runner"
		env["HOME"] = "/root"
		env["GITHUB_REF"] = r.req.Ref
		env["GITHUB_REPOSITORY"] = "local/workspace"
		env["GITHUB_RUN_ID"] = "1"
	}
	state := map[string]string{}
	exec := func(entry, id string) (Result, error) {
		root := r.actionRoots[dir]
		if root == "" {
			root = "/workspace"
		}
		target := path.Join(dir, entry)
		if entry == "" || path.IsAbs(entry) || !strings.HasPrefix(target, root+"/") {
			return Result{}, fmt.Errorf("invalid JavaScript entry %q", entry)
		}
		e := maps.Clone(r.env)
		maps.Copy(e, env)
		if r.results != nil {
			base := e["PATH"]
			if base == "" {
				base = "/usr/local/bin:/usr/bin:/bin:/sbin:/usr/sbin"
			}
			e["PATH"] = "/opt/actionlint/tools:" + base
		}
		for k, v := range state {
			e["STATE_"+k] = v
		}
		e["LD_LIBRARY_PATH"] = guestBase + "/usr/lib/aarch64-linux-gnu"
		argv := []string{guestBase + "/usr/lib/aarch64-linux-gnu/ld-linux-aarch64.so.1", node, target}
		res, err := r.execute(r.ctx, Command{ID: id, Directory: "/workspace", Shell: "sh", Argv: argv, Script: "exec " + words(argv...), Env: e})
		maps.Copy(state, res.State)
		return res, err
	}
	if meta.Post != "" {
		r.posts = append(r.posts, func() error {
			ok, err := r.hookAllowed(meta.PostIf, vars)
			if err != nil || !ok {
				return err
			}
			id := label + "/post"
			res, err := exec(meta.Post, id)
			if err == nil {
				r.record(step, id, "steps."+label, res, vars)
			}
			return err
		})
	}
	if meta.Pre != "" {
		ok, err := r.hookAllowed(meta.PreIf, vars)
		if err != nil {
			return Result{}, err
		}
		if ok {
			res, err := exec(meta.Pre, label+"/pre")
			if err != nil || res.Code != 0 {
				return res, err
			}
			r.record(step, label+"/pre", "steps."+label, res, vars)
		}
	}
	return exec(meta.Main, label)
}

func (r *run) hookAllowed(expr string, vars variables) (bool, error) {
	if expr == "" {
		return true, nil
	}
	return condition(&definition.String{Value: expr}, r.report.Code != 0, vars)
}
