package workflowrun

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"actionlint.kjanat.dev/v2/internal/workflowrun/results"
)

const (
	relayDir = "/tmp/al-results"
	stepDir  = "/run/actionlint-files/result-step"
)

var requestDirectory = regexp.MustCompile(`^req\.[a-zA-Z0-9]{6,16}$`)

func (r *run) openResults() error {
	if r.req.Results == nil {
		return nil
	}
	r.results = r.req.Results.Job()
	disk := ""
	if r.rich {
		disk = "mkdir -p /data/actionlint-results; mount --bind /data/actionlint-results " + relayDir + "; "
	}
	return r.system("mkdir -p " + relayDir + "; " + disk + "ip link set lo up; printf '%s' " + quote(results.HTTPRelay) + " > " + relayDir + "/http; chmod +x " + relayDir + "/http; nc -lk -p 49280 -e " + relayDir + "/http </dev/null >/dev/null 2>&1 &")
}

func (r *run) resultsOrigin() string {
	if r.network != nil {
		return results.BridgeOrigin
	}
	return results.Origin
}

func (r *run) resultsCommand(ctx context.Context, cmd Command) (Result, error) {
	// The original command and command files survive the short control calls made
	// while a client is waiting for a Results response.
	watch := `while :; do for f in /tmp/al-results/req.*/ready; do if [ -f "$f" ]; then d=${f%/ready}; echo "${d##*/}"; exit 0; fi; done; [ ! -f ` + stepDir + `/done ] || exit 0; sleep .03; done`
	start := "rm -rf " + stepDir + "; mkdir -p " + stepDir + "; for f in env output path state; do : >" + stepDir + "/$f; done\n(\nexport GITHUB_ENV=" + stepDir + "/env GITHUB_OUTPUT=" + stepDir + "/output GITHUB_PATH=" + stepDir + "/path GITHUB_STATE=" + stepDir + "/state\n"
	argv := []string{cmd.Shell, "-ec", cmd.Script}
	if cmd.Shell == "bash" {
		argv = []string{"bash", "--noprofile", "--norc", "-eo", "pipefail", "-c", cmd.Script}
	}
	start += "(" + words(argv...) + ") >" + stepDir + "/stdout 2>" + stepDir + "/stderr && rc=0 || rc=$?; echo $rc >" + stepDir + "/code; touch " + stepDir + "/done\n) </dev/null >/dev/null 2>&1 &\n" + watch
	control := Command{Session: r.session, Rich: r.rich, Shell: "sh", Directory: cmd.Directory, Env: cmd.Env, Script: start}
	for {
		msg, err := r.invoke(ctx, control)
		if err != nil {
			return Result{}, err
		}
		if msg.Code != 0 {
			return Result{}, fmt.Errorf("guest Results relay: %s", msg.Stderr)
		}
		id := strings.TrimSpace(msg.Stdout)
		if id == "" {
			break
		}
		if !requestDirectory.MatchString(id) {
			return Result{}, errors.New("invalid guest Results request ID")
		}
		if err := r.serveResult(ctx, relayDir+"/"+id); err != nil {
			return Result{}, err
		}
		control = Command{Session: r.session, Rich: r.rich, Directory: "/", Shell: "sh", Script: watch}
	}
	cmd.Env = nil
	cmd.Shell = "sh"
	cmd.Directory = "/"
	cmd.Script = "cat " + stepDir + "/env > \"$GITHUB_ENV\"; cat " + stepDir + "/output > \"$GITHUB_OUTPUT\"; cat " + stepDir + "/path > \"$GITHUB_PATH\"; cat " + stepDir + "/state > \"$GITHUB_STATE\"; cat " + stepDir + "/stdout; cat " + stepDir + "/stderr >&2; exit \"$(cat " + stepDir + "/code)\""
	return r.invoke(ctx, cmd)
}

func (r *run) serveResult(ctx context.Context, dir string) (err error) {
	defer func() {
		if err == nil {
			return
		}
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		// The handler is still waiting even if the upload was already committed.
		_, _ = r.invoke(cleanup, Command{
			Session: r.session, Rich: r.rich, Shell: "sh", Directory: "/",
			Script: "rm -f " + dir + "/ready; touch " + dir + "/failed",
		})
	}()
	read := func(script string) (string, error) {
		v, err := r.invoke(ctx, Command{Session: r.session, Rich: r.rich, Shell: "sh", Directory: "/", Script: script})
		if err == nil && v.Code != 0 {
			err = errors.New("cannot read guest Results request: " + v.Stderr)
		}
		return v.Stdout, err
	}
	raw, err := read("rm " + dir + "/ready && cat " + dir + "/request && wc -c < " + dir + "/body")
	if err != nil {
		return err
	}
	fields := strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
	if len(fields) != 5 {
		return errors.New("invalid guest Results request")
	}
	size, err := strconv.Atoi(strings.TrimSpace(fields[4]))
	limit := results.MaxRPC
	if strings.HasPrefix(fields[1], "/blob/") {
		limit = results.MaxBlob
	}
	if err != nil || size < 0 || size > limit {
		return errors.New("invalid guest Results body size")
	}
	var data []byte
	if size > 0 {
		if r.req.Get == nil {
			return errors.New("guest Results transfer unavailable")
		}
		data, err = r.req.Get(ctx, r.session, dir+"/body", size)
		if err != nil {
			return err
		}
	}
	out := r.results.Handle(ctx, r.resultsOrigin(), results.Request{Method: fields[0], URL: fields[1], Authorization: fields[2], Range: fields[3]}, data)
	headers := maps.Clone(out.Headers)
	if headers["Content-Length"] == "" {
		headers["Content-Length"] = strconv.Itoa(len(out.Data))
	}
	var h strings.Builder
	fmt.Fprintf(&h, "HTTP/1.1 %d %s\r\nConnection: close\r\n", out.Status, http.StatusText(out.Status))
	for k, v := range headers {
		fmt.Fprintf(&h, "%s: %s\r\n", k, v)
	}
	h.WriteString("\r\n")
	if len(out.Data) > 0 {
		if err := r.put(dir+"/reply", out.Data); err != nil {
			return err
		}
	}
	_, err = read("touch " + dir + "/reply; printf '%s' " + quote(h.String()) + " > " + dir + "/headers; touch " + dir + "/sent")
	return err
}
