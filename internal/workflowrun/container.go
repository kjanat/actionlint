package workflowrun

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/workflowrun/assets"
	"github.com/mattn/go-shellwords"
)

const (
	engine  = "/data/actionlint"
	crun    = engine + "/crun --root /run/actionlint-crun --cgroup-manager=disabled"
	control = "/run/actionlint-files"
)

func words(args ...string) string {
	q := make([]string, len(args))
	for i, arg := range args {
		q[i] = quote(arg)
	}
	return strings.Join(q, " ")
}

func (r *run) engine() error {
	if r.installed[engine] {
		return nil
	}
	if r.req.Assets == nil {
		return errors.New("container resolver unavailable")
	}
	if err := r.system("mkdir -p /data " + control + " /opt/actionlint; if ! mountpoint -q /data; then mount -t ext4 /dev/wdb /data 2>/dev/null || mount -t ext4 /dev/wda /data; fi; mkdir -p " + engine + " /run/actionlint-crun /sys/fs/cgroup; mountpoint -q /sys/fs/cgroup || mount -t cgroup2 none /sys/fs/cgroup; ip link set lo up"); err != nil {
		return err
	}
	b, err := r.req.Assets.CRun(r.ctx)
	if err != nil {
		return err
	}
	if err = r.put(engine+"/crun", b); err != nil {
		return err
	}
	if err = r.system("chmod 755 " + engine + "/crun"); err != nil {
		return err
	}
	r.installed[engine] = true
	return nil
}

type rootImage struct {
	*assets.Image
	root string
}

func (r *run) pull(name, user, password string) (rootImage, error) {
	if image, ok := r.pulled[name]; ok {
		return image, nil
	}
	if err := r.engine(); err != nil {
		return rootImage{}, err
	}
	image, err := r.req.Assets.Image(r.ctx, name, user, password)
	if err != nil {
		return rootImage{}, fmt.Errorf("resolve image %s: %w", name, err)
	}
	root := engine + "/images/" + image.ID
	result := rootImage{&assets.Image{ID: image.ID, Config: image.Config}, root}
	if r.installed[root] {
		r.pulled[name] = result
		return result, nil
	}
	if err = r.system("mkdir -p " + root + "/.actionlint-unpack; cp /bin/busybox " + root + "/.actionlint-unpack/busybox"); err != nil {
		return result, err
	}
	for _, desc := range image.Layers {
		blob, err := r.req.Assets.Layer(r.ctx, image, desc)
		if err != nil {
			return result, err
		}
		a, err := assets.InspectLayer(blob)
		if err != nil {
			return result, err
		}
		var cmd strings.Builder
		helper := "chroot " + root + " /.actionlint-unpack/busybox "
		for _, w := range a.Remove {
			cmd.WriteString(helper)
			if w.Opaque {
				skip := ""
				if w.Path == "." {
					skip = " ! -name .actionlint-unpack"
				}
				fmt.Fprintf(&cmd, "find %s -mindepth 1 -maxdepth 1%s -exec /.actionlint-unpack/busybox rm -rf '{}' ';' 2>/dev/null || :\n", quote("/"+w.Path), skip)
			} else {
				fmt.Fprintf(&cmd, "rm -rf %s\n", quote("/"+w.Path))
			}
		}
		if cmd.Len() > 0 {
			if err := r.system(cmd.String()); err != nil {
				return result, err
			}
		}
		if r.req.ExtractLayer != nil {
			err = r.req.ExtractLayer(r.ctx, r.session, root, a)
		} else {
			file := engine + "/layer"
			if err = r.put(file, a.Data); err == nil {
				flags := "-xpf"
				if a.Gzip {
					flags = "-xzpf"
				}
				err = r.system(helper + "tar " + flags + " - < " + file + " && rm " + file)
			}
		}
		if err != nil {
			return result, fmt.Errorf("unpack %s: %w", desc.Digest, err)
		}
		if len(a.Remove) > 0 {
			if err = r.system(helper + "find / -name '.wh.*' -exec /.actionlint-unpack/busybox rm -f '{}' ';'"); err != nil {
				return result, err
			}
		}
	}
	if err = r.system("rm -r " + root + "/.actionlint-unpack"); err != nil {
		return result, err
	}
	r.installed[root] = true
	r.pulled[name] = result
	return result, nil
}

type containerConfig struct {
	build                          bool
	args                           []string
	env                            map[string]string
	cwd, user                      string
	mounts                         []mount
	health                         string
	interval, timeout, startPeriod time.Duration
	retries                        int
	ports                          []string
}
type mount struct {
	Destination string   `json:"destination"`
	Type        string   `json:"type"`
	Source      string   `json:"source"`
	Options     []string `json:"options,omitempty"`
}

func bind(src, dest string, ro bool) mount {
	o := []string{"rbind", "rw"}
	if ro {
		o[1] = "ro"
	}
	return mount{dest, "bind", src, o}
}

func (r *run) start(id string, img rootImage, c containerConfig, detach bool) (string, error) {
	root := engine + "/containers/" + id
	prepare := "mkdir -p " + root + "/upper " + root + "/work " + root + "/rootfs; mount -t overlay jobroot -o lowerdir=" + img.root + ",upperdir=" + root + "/upper,workdir=" + root + "/work " + root + "/rootfs"
	if c.build {
		prepare = "mkdir -p " + root + "/rootfs; mount --bind " + img.root + " " + root + "/rootfs"
	}
	if err := r.system(prepare); err != nil {
		return "", err
	}
	mounts := []mount{{"/proc", "proc", "proc", nil}, {"/dev", "tmpfs", "tmpfs", []string{"nosuid", "mode=755"}}, {"/dev/shm", "tmpfs", "shm", []string{"nosuid", "nodev", "mode=1777"}}, bind("/workspace", "/workspace", false), bind(control, control, false), bind("/opt/actionlint", "/opt/actionlint", true), bind("/bin/busybox", "/run/actionlint/busybox", true), bind(engine+"/hosts", "/etc/hosts", true)}
	if c.build {
		mounts = append(mounts[:3:3], bind("/bin/busybox", "/run/actionlint/busybox", true))
	}
	mounts = append(mounts, c.mounts...)
	env := map[string]string{"PATH": "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"}
	for _, v := range img.Config.Env {
		k, x, ok := strings.Cut(v, "=")
		if ok {
			env[k] = x
		}
	}
	maps.Copy(env, c.env)
	envs := []string{}
	for _, k := range slices.Sorted(maps.Keys(env)) {
		envs = append(envs, k+"="+env[k])
	}
	cwd := c.cwd
	if cwd == "" {
		cwd = img.Config.WorkingDir
	}
	if cwd == "" {
		cwd = "/"
	}
	args := c.args
	if len(args) == 0 {
		args = append(slices.Clone(img.Config.Entrypoint), img.Config.Cmd...)
	}
	if len(args) == 0 {
		return "", errors.New("image has no command")
	}
	user := img.Config.User
	if c.user != "" {
		user = c.user
	}
	uid, gid, err := r.userIDs(root+"/rootfs", user)
	if err != nil {
		return "", err
	}
	caps := []string{"CAP_CHOWN", "CAP_DAC_OVERRIDE", "CAP_FOWNER", "CAP_FSETID", "CAP_KILL", "CAP_SETGID", "CAP_SETUID", "CAP_SETPCAP", "CAP_NET_BIND_SERVICE", "CAP_NET_RAW", "CAP_SYS_CHROOT", "CAP_MKNOD", "CAP_AUDIT_WRITE", "CAP_SETFCAP"}
	endpointID := id
	if c.build {
		endpointID = "build"
	}
	ep, err := r.endpoint(endpointID)
	if err != nil {
		return "", err
	}
	spec := map[string]any{"ociVersion": "1.0.2", "root": map[string]string{"path": "rootfs"}, "hostname": id, "process": map[string]any{"cwd": cwd, "args": args, "env": envs, "user": map[string]int{"uid": uid, "gid": gid}, "capabilities": map[string][]string{"bounding": caps, "effective": caps, "permitted": caps}}, "mounts": mounts, "linux": map[string]any{"namespaces": []map[string]string{{"type": "mount"}, {"type": "pid"}, {"type": "uts"}, {"type": "ipc"}, {"type": "network", "path": ep.namespace}}}}
	b, err := json.Marshal(spec)
	if err != nil {
		return "", err
	}
	if err = r.put(root+"/config.json", b); err != nil {
		return "", err
	}
	cmd := crun + " run "
	if detach {
		cmd += "-d "
	}
	return cmd + "--bundle " + quote(root) + " " + quote(id), nil
}

func (r *run) userIDs(root, user string) (int, int, error) {
	if user == "" {
		return 0, 0, nil
	}
	// Resolve named users in the image, without executing image binaries.
	args := words(root, user)
	cmd := "root=$1; u=${2%%:*}; g=${2#*:}; entry=$(awk -F: -v u=\"$u\" '$1==u||$3==u{print $3\":\"$4;exit}' \"$root/etc/passwd\" 2>/dev/null || :); case $u in *[!0-9]*) [ -n \"$entry\" ] || exit 1; u=${entry%:*};; esac; if [ \"$g\" = \"$2\" ]; then g=${entry#*:}; g=${g:-0}; else case $g in *[!0-9]*) g=$(awk -F: -v g=\"$g\" '$1==g{print $3;exit}' \"$root/etc/group\");; esac; fi; echo \"$u $g\""
	out, err := r.invoke(r.ctx, Command{Session: r.session, Rich: true, Directory: "/", Shell: "sh", Script: "sh -ec " + quote(cmd) + " lookup " + args})
	if err != nil {
		return 0, 0, err
	}
	var u, g int
	if _, err = fmt.Sscan(out.Stdout, &u, &g); out.Code != 0 || err != nil || u < 0 || g < 0 {
		return 0, 0, fmt.Errorf("unknown container user %q", user)
	}
	return u, g, nil
}

func (r *run) bootstrapHosts(services []string) error {
	if err := r.engine(); err != nil {
		return err
	}
	var hosts strings.Builder
	hosts.WriteString("127.0.0.1 localhost\n")
	for _, name := range services {
		ep, err := r.endpoint("service-" + name)
		if err != nil {
			return err
		}
		fmt.Fprintf(&hosts, "%s %s\n", ep.address, name)
	}
	return r.system("printf '%s' " + quote(hosts.String()) + " > " + engine + "/hosts; cat " + engine + "/hosts >> /etc/hosts")
}

func (r *run) containers(job *definition.Job, v variables) error {
	if job.Container == nil && job.Services == nil {
		return nil
	}
	var names []string
	images := map[string]string{}
	if job.Services != nil {
		if job.Services.Expression != nil {
			return errors.New("computed services mapping unavailable")
		}
		for _, id := range slices.Sorted(maps.Keys(job.Services.Value)) {
			d := job.Services.Value[id].Container
			name, err := containerImage("service-"+id, d, v)
			if err != nil {
				return err
			}
			if name != "" {
				names = append(names, id)
				images[id] = name
			}
		}
	}
	if len(names) == 0 && job.Container == nil {
		return nil
	}
	if err := r.bootstrapHosts(names); err != nil {
		return err
	}
	for _, id := range names {
		if err := r.declaredContainer("service-"+id, job.Services.Value[id].Container, images[id], false, v); err != nil {
			return err
		}
	}
	if job.Container != nil {
		name, err := containerImage("job", job.Container, v)
		if err != nil {
			return err
		}
		if err := r.declaredContainer("job", job.Container, name, true, v); err != nil {
			return err
		}
		r.jobContainer = "job"
	}
	return nil
}

func containerImage(id string, d *definition.Container, v variables) (string, error) {
	if d == nil || d.Image == nil || d.Expression != nil {
		return "", fmt.Errorf("missing container image for %s", id)
	}
	return v.text(d.Image.Value)
}

func (r *run) declaredContainer(id string, d *definition.Container, name string, job bool, v variables) error {
	var err error
	var username, password string
	if cred := d.Credentials; cred != nil {
		if cred.Username == nil || cred.Password == nil {
			return errors.New("missing registry credentials")
		}
		username, err = v.text(cred.Username.Value)
		if err != nil {
			return err
		}
		password, err = v.text(cred.Password.Value)
		if err != nil {
			return err
		}
	}
	img, err := r.pull(name, username, password)
	if err != nil {
		return err
	}
	cfg := containerConfig{env: map[string]string{}}
	if err = applyEnv(cfg.env, d.Env, v); err != nil {
		return err
	}
	if d.Options != nil {
		options, e := v.text(d.Options.Value)
		if e != nil {
			return e
		}
		if err = cfg.options(options); err != nil {
			return err
		}
	}
	if d.PortsExpression != nil || d.VolumesExpression != nil {
		return errors.New("computed container ports or volumes unavailable")
	}
	for _, p := range d.Ports {
		port, e := v.text(p.Value)
		if e != nil {
			return e
		}
		cfg.ports = append(cfg.ports, port)
	}
	for _, m := range d.Volumes {
		vol, e := v.text(m.Value)
		if e != nil {
			return e
		}
		src, dest, ok := strings.Cut(vol, ":")
		if !ok {
			dest = src
			src = engine + "/volumes/" + id + path.Clean("/"+dest)
		}
		dest, mode, _ := strings.Cut(dest, ":")
		if !path.IsAbs(dest) {
			return fmt.Errorf("invalid container volume %q", vol)
		}
		if !path.IsAbs(src) {
			src = path.Join(engine, "volumes", src)
		}
		if e = r.system("mkdir -p " + quote(src)); e != nil {
			return e
		}
		cfg.mounts = append(cfg.mounts, bind(src, dest, mode == "ro"))
	}
	if job {
		cfg.args = []string{"/run/actionlint/busybox", "sleep", "2147483647"}
		cfg.cwd = "/workspace"
	} else {
		if d.Entrypoint != nil {
			ep, e := v.text(d.Entrypoint.Value)
			if e != nil {
				return e
			}
			cfg.args = []string{ep}
		} else {
			cfg.args = slices.Clone(img.Config.Entrypoint)
		}
		if d.Command != nil {
			cmd, e := v.text(d.Command.Value)
			if e != nil {
				return e
			}
			a, e := shellwords.Parse(cmd)
			if e != nil {
				return e
			}
			cfg.args = append(cfg.args, a...)
		} else {
			cfg.args = append(cfg.args, img.Config.Cmd...)
		}
	}
	cmd, err := r.start(id, img, cfg, true)
	if err != nil {
		return err
	}
	if err = r.system(cmd + " >" + engine + "/" + id + ".log 2>&1 || { cat " + engine + "/" + id + ".log >&2; exit 1; }"); err != nil {
		return err
	}
	for _, s := range cfg.ports {
		if err = r.publishPort(id, s, v); err != nil {
			return err
		}
	}
	if cfg.health != "" {
		if cfg.interval == 0 {
			cfg.interval = 2 * time.Second
		}
		if cfg.timeout == 0 {
			cfg.timeout = 30 * time.Second
		}
		if cfg.retries == 0 {
			cfg.retries = 30
		}
		sec := func(d time.Duration) string { return strconv.FormatFloat(d.Seconds(), 'f', 3, 64) }
		probe := "timeout " + strconv.FormatInt(max(1, int64(cfg.timeout.Round(time.Second)/time.Second)), 10) + " " + crun + " exec " + quote(id) + " sh -c " + quote(cfg.health)
		wait := ""
		if cfg.startPeriod > 0 {
			wait = "sleep " + sec(cfg.startPeriod) + "; "
		}
		return r.system(wait + "for n in $(seq 1 " + strconv.Itoa(cfg.retries) + "); do " + probe + " && exit 0; sleep " + sec(cfg.interval) + "; done; cat " + engine + "/" + id + ".log >&2; exit 1")
	}
	return nil
}

func (c *containerConfig) options(opts string) error {
	a, err := shellwords.Parse(opts)
	if err != nil {
		return err
	}
	for i := 0; i < len(a); i++ {
		key, v, ok := strings.Cut(a[i], "=")
		if !ok {
			if i+1 == len(a) {
				return fmt.Errorf("missing value for option %s", key)
			}
			i++
			v = a[i]
		}
		switch key {
		case "--health-cmd":
			c.health = v
		case "--user", "-u":
			c.user = v
		case "--workdir", "-w":
			c.cwd = v
		case "--env", "-e":
			k, val, _ := strings.Cut(v, "=")
			c.env[k] = val
		case "--publish", "-p":
			c.ports = append(c.ports, v)
		case "--health-interval", "--health-timeout", "--health-start-period":
			n, e := time.ParseDuration(v)
			if e != nil || n < 0 {
				return fmt.Errorf("invalid %s %q", key, v)
			}
			switch key {
			case "--health-interval":
				c.interval = n
			case "--health-timeout":
				c.timeout = n
			default:
				c.startPeriod = n
			}
		case "--health-retries":
			n, e := strconv.Atoi(v)
			if e != nil || n <= 0 {
				return fmt.Errorf("invalid health retries %q", v)
			}
			c.retries = n
		default:
			return fmt.Errorf("unsupported container option %s", key)
		}
	}
	return nil
}

func (r *run) publishPort(id, s string, v variables) error {
	ports, proto, hasProto := strings.Cut(s, "/")
	if hasProto && proto != "tcp" {
		return fmt.Errorf("unsupported port protocol %q", proto)
	}
	host, guest, fixed := strings.Cut(ports, ":")
	port := 0
	if fixed {
		n, err := strconv.Atoi(host)
		if err != nil || n < 1 || n > 65535 {
			return fmt.Errorf("invalid port %q", s)
		}
		if r.ports[n] {
			return fmt.Errorf("host port %d is already published", n)
		}
		port = n
	} else {
		guest = host
	}
	q, err := strconv.Atoi(guest)
	if err != nil || q < 1 || q > 65535 {
		return fmt.Errorf("invalid port %q", s)
	}
	// Match the listener's own socket against /proc/net/tcp. Passing port zero
	// lets the kernel select and reserve the port in one operation.
	script := `relay=$(mktemp ` + engine + `/forward.XXXXXXXX)
printf '%s\n' '#!/bin/sh' ` + quote("exec /bin/nc "+r.network[id].address+" "+strconv.Itoa(q)) + ` >"$relay"
chmod +x "$relay"
nc -lk -s 127.0.0.1 -p ` + strconv.Itoa(port) + ` -e "$relay" </dev/null >/dev/null 2>&1 &
pid=$!
trap 'kill "$pid" 2>/dev/null || :; rm -f "$relay"' EXIT
for i in $(seq 1 100); do
	kill -0 "$pid" 2>/dev/null || exit 1
	for fd in /proc/$pid/fd/*; do
		socket=$(readlink "$fd") || continue
		case "$socket" in socket:*);; *) continue;; esac
		inode=${socket#*:}; inode=${inode#?}; inode=${inode%?}
		addr=$(awk -v ino="$inode" '$4 == "0A" && $10 == ino {print $2; exit}' /proc/net/tcp)
		if [ -n "$addr" ]; then
			printf '%d\n' "0x${addr##*:}"
			trap - EXIT
			exit 0
		fi
	done
	sleep .01
done
exit 1`
	actual, err := r.guestText(script)
	if err != nil {
		return fmt.Errorf("bind service port %s: %w", s, err)
	}
	bound, err := strconv.Atoi(strings.TrimSpace(actual))
	if err != nil || bound < 1 || bound > 65535 || (fixed && port != bound) {
		return fmt.Errorf("unexpected bound port %q for %s", actual, s)
	}
	if r.ports == nil {
		r.ports = map[int]bool{}
	}
	r.ports[bound] = true
	key := "job.services." + strings.TrimPrefix(id, "service-") + ".ports"
	mapping, _ := v[key].(map[string]any)
	if mapping == nil {
		mapping = map[string]any{}
		v[key] = mapping
	}
	mapping[strconv.Itoa(q)] = float64(bound)
	return nil
}

func (r *run) inContainer(cmd Command) Command {
	args := make([]string, 0, 3+2*len(cmd.Env))
	args = append(args, "exec", "--cwd", cmd.Directory)
	for _, k := range slices.Sorted(maps.Keys(cmd.Env)) {
		args = append(args, "--env", k+"="+cmd.Env[k])
	}
	var script strings.Builder
	script.WriteString(crun + " ")
	script.WriteString(words(args...))
	for _, k := range []string{"GITHUB_ENV", "GITHUB_OUTPUT", "GITHUB_PATH", "GITHUB_STATE", "GITHUB_WORKSPACE"} {
		fmt.Fprintf(&script, " --env \"%[1]s=$%[1]s\"", k)
	}
	shell := []string{cmd.Shell, "-ec"}
	if cmd.Shell == "bash" {
		shell = []string{"bash", "--noprofile", "--norc", "-eo", "pipefail", "-c"}
	}
	argv := cmd.Argv
	if len(argv) == 0 {
		shell = append(shell, cmd.Script)
		argv = shell
	}
	cmd.Script = "exec " + script.String() + " " + words(r.jobContainer) + " " + words(argv...)
	cmd.Directory = "/"
	cmd.Shell = "sh"
	return cmd
}

func (r *run) dockerAction(meta actionmeta.Runs, step *definition.Step, label, dir string, inner, v variables, e *definition.ExecAction) (Result, error) {
	if !r.installed[engine] {
		if err := r.bootstrapHosts(nil); err != nil {
			return Result{}, err
		}
	}
	var img rootImage
	var err error
	if strings.HasPrefix(meta.Image, "docker://") {
		img, err = r.pull(meta.Image, "", "")
	} else {
		img, err = r.build(dir, meta.Image)
	}
	if err != nil {
		return Result{}, err
	}
	args := []string{}
	for _, val := range meta.Args {
		x, err := inner.text(fmt.Sprint(val))
		if err != nil {
			return Result{}, err
		}
		args = append(args, x)
	}
	if e.Args != nil {
		x, err := v.text(e.Args.Value)
		if err != nil {
			return Result{}, err
		}
		args, err = shellwords.Parse(x)
		if err != nil {
			return Result{}, err
		}
	}
	entry := meta.Entrypoint
	if e.Entrypoint != nil {
		entry, err = v.text(e.Entrypoint.Value)
		if err != nil {
			return Result{}, err
		}
	}
	env := maps.Clone(r.env)
	if err = applyEnv(env, step.Env, v); err != nil {
		return Result{}, err
	}
	for k, x := range meta.Env {
		env[k], err = inner.text(fmt.Sprint(x))
		if err != nil {
			return Result{}, err
		}
	}
	for k, x := range inner {
		if n, ok := strings.CutPrefix(k, "inputs."); ok {
			env["INPUT_"+strings.ToUpper(strings.ReplaceAll(n, " ", "_"))] = fmt.Sprint(x)
		}
	}
	env["GITHUB_ACTION_PATH"] = dir
	r.containerCount++
	id := "action-" + strconv.Itoa(r.containerCount)
	launch, err := r.start(id, img, containerConfig{args: []string{"/run/actionlint/busybox", "sleep", "2147483647"}, cwd: "/workspace"}, true)
	if err != nil {
		return Result{}, err
	}
	if err = r.system(launch); err != nil {
		return Result{}, err
	}
	invoke := func(ep string) (Result, error) {
		command := slices.Clone(img.Config.Entrypoint)
		if ep != "" {
			command = []string{ep}
		}
		if len(args) > 0 {
			command = append(command, args...)
		} else {
			command = append(command, img.Config.Cmd...)
		}
		if len(command) == 0 {
			return Result{}, errors.New("empty action command")
		}
		old := r.jobContainer
		r.jobContainer = id
		defer func() { r.jobContainer = old }()
		return r.execute(r.ctx, Command{ID: label, Env: env, Directory: "/workspace", Shell: "sh", Argv: command, Script: "exec " + words(command...)})
	}
	if meta.PostEntrypoint != "" {
		r.posts = append(r.posts, func() error {
			ok, err := r.hookAllowed(meta.PostIf, v)
			if err != nil || !ok {
				return err
			}
			res, err := invoke(meta.PostEntrypoint)
			if err == nil {
				r.record(step, label+"/post", "steps."+label, res, v)
			}
			return err
		})
	}
	if meta.PreEntrypoint != "" {
		ok, err := r.hookAllowed(meta.PreIf, v)
		if err != nil {
			return Result{}, err
		}
		if ok {
			res, err := invoke(meta.PreEntrypoint)
			if err != nil || res.Code != 0 {
				return res, err
			}
			r.record(step, label+"/pre", "steps."+label, res, v)
			for k, x := range res.State {
				env["STATE_"+k] = x
			}
		}
	}
	res, err := invoke(entry)
	for k, x := range res.State {
		env["STATE_"+k] = x
	}
	return res, err
}
