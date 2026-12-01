package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"actionlint.kjanat.dev/v2/internal/sandbox/unkernel"
	"actionlint.kjanat.dev/v2/internal/workflowrun"
)

type workflowRequest struct {
	Path, Job, Kernel string
	Offline, JSON     bool
	Timeout           time.Duration
}

func workspaceFiles(ctx context.Context) (map[string]unkernel.File, error) {
	cmd := exec.CommandContext(ctx, "git", "-c", "core.fsmonitor=false", "rev-parse", "--show-toplevel")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("resolve Git workspace: %w", err)
	}
	dir := strings.TrimSuffix(strings.TrimSuffix(string(out), "\n"), "\r")
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	cmd = exec.CommandContext(ctx, "git", "-c", "core.fsmonitor=false", "ls-files", "--cached", "--others", "--exclude-standard", "--deduplicate", "-z")
	cmd.Dir = dir
	out, err = cmd.Output()
	if err != nil {
		return nil, err
	}
	files := map[string]unkernel.File{}
	size := int64(0)
	for item := range bytes.SplitSeq(out, []byte{0}) {
		if len(item) == 0 {
			continue
		}
		name := string(item)
		if !fs.ValidPath(name) {
			return nil, fmt.Errorf("invalid workspace path %q", name)
		}
		fpath, err := filepath.Localize(name)
		if err != nil {
			return nil, err
		}
		info, err := root.Lstat(fpath)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		if len(files) >= 32768 || size+info.Size() > 32<<20 {
			return nil, fmt.Errorf("workspace exceeds the 32 MiB or 32768 file limit")
		}
		f, err := root.Open(fpath)
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(f, (32<<20)-size+1))
		f.Close()
		if err != nil {
			return nil, err
		}
		size += int64(len(data))
		if size > 32<<20 {
			return nil, fmt.Errorf("workspace exceeds 32 MiB")
		}
		files[name] = unkernel.File{Data: data, Mode: info.Mode()}
	}
	return files, nil
}

func (r workflowRequest) run(ctx context.Context, streams Command) (int, error) {
	if r.Timeout <= 0 {
		return 0, fmt.Errorf("--timeout must be positive")
	}
	ctx, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()
	source, err := os.ReadFile(r.Path)
	if err != nil {
		return 0, err
	}
	files, err := workspaceFiles(ctx)
	if err != nil {
		return 0, err
	}
	actions := map[string]string{}
	for name, file := range files {
		if base := path.Base(name); base == "action.yml" || base == "action.yaml" {
			key := "./" + path.Dir(name)
			if _, exists := actions[key]; !exists || base == "action.yml" {
				actions[key] = string(file.Data)
			}
		}
	}
	var session *unkernel.Session
	guestCtx, stopGuest := context.WithCancel(ctx)
	defer stopGuest()
	defer func() {
		if session != nil {
			session.Close()
		}
	}()
	report, err := workflowrun.Run(ctx, string(source), workflowrun.Request{Job: r.Job, Actions: actions}, func(stepCtx context.Context, cmd workflowrun.Command) (workflowrun.Result, error) {
		if session == nil {
			cache, err := streams.Acquisition.Directory()
			if err != nil {
				return workflowrun.Result{}, err
			}
			b, err := unkernel.Bundle(stepCtx, r.Kernel, cache, r.Offline, streams.Acquisition.Connections)
			if err != nil {
				return workflowrun.Result{}, err
			}
			stopBootTimeout := context.AfterFunc(stepCtx, stopGuest)
			session, err = unkernel.Open(guestCtx, b, files)
			stopBootTimeout()
			if err != nil {
				return workflowrun.Result{}, err
			}
		}
		out, err := session.Exec(stepCtx, unkernel.Step{Script: cmd.Script, Directory: cmd.Directory, Env: cmd.Env, Shell: cmd.Shell})
		if err != nil {
			return workflowrun.Result{}, err
		}
		env, err := workflowrun.Records(out.Environment)
		if err != nil {
			return workflowrun.Result{}, err
		}
		outputs, err := workflowrun.Records(out.Outputs)
		if err != nil {
			return workflowrun.Result{}, err
		}
		if !r.JSON {
			fmt.Fprintf(streams.Stderr, "[%s] exit %d\n", cmd.ID, out.Code)
			fmt.Fprint(streams.Stdout, out.Stdout)
			fmt.Fprint(streams.Stderr, out.Stderr)
		}
		return workflowrun.Result{Code: out.Code, Stdout: out.Stdout, Stderr: out.Stderr, Outputs: outputs, Environment: env}, nil
	})
	if err != nil {
		return 0, err
	}
	if r.JSON {
		if err = json.NewEncoder(streams.Stdout).Encode(report); err != nil {
			return 0, err
		}
	}
	return report.Code, nil
}
