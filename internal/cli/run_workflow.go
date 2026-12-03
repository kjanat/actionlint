package cli

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"actionlint.kjanat.dev/v2/internal/cli/exitcode"
	"actionlint.kjanat.dev/v2/internal/integrations/gitcommand"
	"actionlint.kjanat.dev/v2/internal/sandbox/unkernel"
	"actionlint.kjanat.dev/v2/internal/workflowrun"
	"actionlint.kjanat.dev/v2/internal/workflowrun/assets"
	"actionlint.kjanat.dev/v2/internal/workflowrun/results"
)

type workflowRequest struct {
	Path, Job, Kernel string
	Offline, JSON     bool
	Timeout           time.Duration
}

func workspaceFiles(ctx context.Context) (map[string]unkernel.File, error) {
	cmd := gitcommand.Command(ctx, "git", ".", "rev-parse", "--show-toplevel")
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
	cmd = gitcommand.Command(ctx, "git", dir, "ls-files", "--cached", "--others", "--exclude-standard", "--deduplicate", "-z")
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
			return nil, errors.New("workspace exceeds the 32 MiB or 32768 file limit")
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
			return nil, errors.New("workspace exceeds 32 MiB")
		}
		files[name] = unkernel.File{Data: data, Mode: info.Mode()}
	}
	return files, nil
}

func (r workflowRequest) run(ctx context.Context, streams Command) (int, error) {
	if r.Timeout <= 0 {
		return 0, exitcode.UsageError{Cause: errors.New("--timeout must be positive")}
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
	for name := range files {
		if path.Base(name) == "Dockerfile" {
			key := "./" + path.Dir(name)
			if _, ok := actions[key]; !ok {
				actions[key] = assets.DockerfileAction
			}
		}
	}
	cache, err := streams.Acquisition.Directory()
	if err != nil {
		return 0, err
	}
	guestCtx, stopGuest := context.WithCancel(ctx)
	defer stopGuest()
	sessions := map[string]*unkernel.Session{}
	cancels := map[string]context.CancelFunc{}
	var mu, outputMu sync.Mutex
	var bundle []byte
	open := func(stepCtx context.Context, id string, rich bool) (*unkernel.Session, error) {
		mu.Lock()
		defer mu.Unlock()
		if vm := sessions[id]; vm != nil {
			return vm, nil
		}
		if err := stepCtx.Err(); err != nil {
			return nil, err
		}
		if bundle == nil {
			b, err := unkernel.Bundle(stepCtx, r.Kernel, cache, r.Offline, streams.Acquisition.Connections)
			if err != nil {
				return nil, err
			}
			bundle = b
		}
		memory := uint32(128)
		if rich {
			memory = 384
		}
		life, cancel := context.WithCancel(guestCtx)
		stop := context.AfterFunc(stepCtx, cancel)
		vm, err := unkernel.OpenJob(life, bundle, files, memory)
		stop()
		if err != nil {
			cancel()
			return nil, err
		}
		sessions[id] = vm
		cancels[id] = cancel
		return vm, nil
	}
	end := func(id string) {
		mu.Lock()
		vm := sessions[id]
		if cancel := cancels[id]; cancel != nil {
			cancel()
			delete(cancels, id)
		}
		delete(sessions, id)
		mu.Unlock()
		if vm != nil {
			vm.Close()
		}
	}
	root, err := gitcommand.Query(ctx, "git", ".", nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return 0, err
	}
	branch, err := gitcommand.Query(ctx, "git", ".", nil, "symbolic-ref", "-q", "HEAD")
	ref := strings.TrimSpace(string(branch.Stdout))
	if err != nil {
		head, _ := gitcommand.Query(ctx, "git", ".", nil, "rev-parse", "--verify", "HEAD")
		ref = strings.TrimSpace(string(head.Stdout))
		if ref == "" {
			ref = "refs/heads/main"
		}
	}
	scope := fmt.Sprintf("%x", sha256.Sum256(append(root.Stdout, []byte(ref)...)))
	service := results.New(results.DiskCache(filepath.Join(cache, "workflow-caches", scope)))
	req := workflowrun.Request{Results: service, Ref: ref, Job: r.Job, Actions: actions, Assets: &assets.Store{Dir: cache, Offline: r.Offline}, End: end}
	req.Get = func(ctx context.Context, id, name string, size int) ([]byte, error) {
		vm, err := open(ctx, id, true)
		if err != nil {
			return nil, err
		}
		return vm.Get(ctx, name, size)
	}
	req.Put = func(ctx context.Context, id, name string, data []byte) error {
		vm, err := open(ctx, id, true)
		if err != nil {
			return err
		}
		return vm.Put(ctx, name, data)
	}
	req.ExtractLayer = func(ctx context.Context, id, root string, layer assets.LayerArchive) error {
		vm, err := open(ctx, id, true)
		if err != nil {
			return err
		}
		var reader io.Reader = bytes.NewReader(layer.Data)
		if layer.Gzip {
			gz, err := gzip.NewReader(reader)
			if err != nil {
				return err
			}
			defer gz.Close()
			reader = gz
		}
		return vm.Unpack(ctx, root, reader)
	}
	report, err := workflowrun.Run(ctx, string(source), req, func(stepCtx context.Context, cmd workflowrun.Command) (workflowrun.Result, error) {
		session, err := open(stepCtx, cmd.Session, cmd.Rich)
		if err != nil {
			return workflowrun.Result{}, err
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
		if !r.JSON && cmd.ID != "" {
			outputMu.Lock()
			defer outputMu.Unlock()
			fmt.Fprintf(streams.Stderr, "[%s] exit %d\n", cmd.ID, out.Code)
			fmt.Fprint(streams.Stdout, out.Stdout)
			fmt.Fprint(streams.Stderr, out.Stderr)
		}
		state, err := workflowrun.Records(out.State)
		if err != nil {
			return workflowrun.Result{}, err
		}
		return workflowrun.Result{Path: out.Path, State: state, Code: out.Code, Stdout: out.Stdout, Stderr: out.Stderr, StdoutTruncated: out.StdoutTruncated, StderrTruncated: out.StderrTruncated, Outputs: outputs, Environment: env}, nil
	})
	if err != nil {
		return 0, err
	}
	var artifactDir string
	report.Artifacts, err = service.Publish(func(a results.Artifact, data []byte) (string, error) {
		if artifactDir == "" {
			parent := filepath.Join(cache, "workflow-artifacts")
			if err := os.MkdirAll(parent, 0o700); err != nil {
				return "", err
			}
			dir, err := os.MkdirTemp(parent, "run-")
			if err != nil {
				return "", err
			}
			artifactDir = dir
		}
		// Prefix the filename with its service ID to avoid collisions on case-insensitive filesystems.
		safe := strings.Map(func(r rune) rune {
			if strings.ContainsRune(`<>:"/\|?*`, r) {
				return '_'
			}
			return r
		}, a.Filename)
		filename := a.ID + "-" + strings.TrimRight(safe, " .")
		if len(filename) > 250 {
			filename = a.ID
			if a.ContentType == "application/zip" {
				filename += ".zip"
			}
		}
		destination := filepath.Join(artifactDir, filename)
		return destination, os.WriteFile(destination, data, 0o600)
	})
	if err != nil {
		return 0, err
	}
	if !r.JSON {
		for _, a := range report.Artifacts {
			fmt.Fprintf(streams.Stderr, "Artifact %s: %s\n", a.Name, a.Location)
		}
	}
	if r.JSON {
		if err = json.NewEncoder(streams.Stdout).Encode(report); err != nil {
			return 0, err
		}
	}
	return report.Code, nil
}
