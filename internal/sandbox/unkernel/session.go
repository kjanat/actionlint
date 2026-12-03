package unkernel

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
)

type Session struct {
	spool      *os.File
	export     *os.File
	nextOffset int64
	spoolMu    sync.Mutex
	ctx        context.Context
	cancel     context.CancelFunc
	stdin      *consoleInput
	console    *io.PipeReader
	lines      *bufio.Scanner
	done       chan struct{}
	err        error
	mu         sync.Mutex
	once       sync.Once
}
type Step struct {
	Script, Shell, Directory string
	Env                      map[string]string
}
type Output struct {
	StdoutTruncated, StderrTruncated                  bool
	Code                                              int
	Stdout, Stderr, Environment, Outputs, Path, State string
}

func Open(ctx context.Context, bundle []byte, files map[string]File) (*Session, error) {
	return OpenJob(ctx, bundle, files, 128)
}

func OpenJob(ctx context.Context, bundle []byte, files map[string]File, memoryMiB uint32) (*Session, error) {
	dir, err := os.MkdirTemp("", "actionlint-boot-")
	if err != nil {
		return nil, err
	}
	spool, err := os.Create(filepath.Join(dir, "payload"))
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	scratch, err := os.Create(filepath.Join(dir, "scratch"))
	if err != nil {
		spool.Close()
		os.RemoveAll(dir)
		return nil, err
	}
	export, err := os.Create(filepath.Join(dir, "export"))
	if err != nil {
		spool.Close()
		scratch.Close()
		os.RemoveAll(dir)
		return nil, err
	}
	media := disks{{spool, 8 << 30, false}, {scratch, 4 << 30, true}, {export, 128 << 20, true}}
	input := &consoleInput{wake: make(chan struct{}, 1)}
	stdout, out := io.Pipe()
	ctx, cancel := context.WithCancel(ctx)
	s := &Session{export: export, spool: spool, ctx: ctx, cancel: cancel, stdin: input, console: stdout, lines: bufio.NewScanner(stdout), done: make(chan struct{})}
	s.lines.Buffer(make([]byte, 4096), 3<<20)
	// Closing both host pipe ends wakes a blocked host import or console writer.
	stopIO := context.AfterFunc(ctx, func() { input.Close(); stdout.CloseWithError(ctx.Err()) })
	go func() {
		defer close(s.done)
		defer os.RemoveAll(dir)
		defer spool.Close()
		defer scratch.Close()
		defer export.Close()
		defer input.Close()

		defer stopIO()
		s.err = runKernel(ctx, bundle, writeBootFiles(dir, files), input, out, "console=hvc0 quiet loglevel=0 rdinit=/actionlint-init", media, memoryMiB*16)
		out.CloseWithError(s.err)
	}()
	for s.lines.Scan() {
		if s.lines.Text() == "actionlint-ready" {
			if memoryMiB > 128 {
				out, err := s.Exec(ctx, Step{Directory: "/", Script: "mkdir -p /data /opt/actionlint; mount -t ext4 /dev/wdb /data; mkdir -p /data/runtime; mount --bind /data/runtime /opt/actionlint"})
				if err != nil || out.Code != 0 {
					s.Close()
					if err != nil {
						return nil, fmt.Errorf("mount job disk: %w", err)
					}
					return nil, fmt.Errorf("mount job disk: %s (exit %d)", out.Stderr, out.Code)
				}
			}
			return s, nil
		}
	}
	err = s.lines.Err()
	s.Close()
	if s.err != nil && !errors.Is(s.err, context.Canceled) {
		return nil, s.err
	}
	if err == nil {
		err = io.ErrUnexpectedEOF
	}
	return nil, fmt.Errorf("boot unkernel: %w", err)
}

func (s *Session) Close() {
	s.once.Do(func() { s.cancel(); s.stdin.Close(); s.console.Close(); <-s.done })
}

func quote(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'" }
func (s *Session) line() (string, error) {
	if !s.lines.Scan() {
		if err := s.lines.Err(); err != nil {
			return "", err
		}
		return "", io.ErrUnexpectedEOF
	}
	return s.lines.Text(), nil
}

// Exec runs one step in this job's guest filesystem. Cancellation ends the job.
func (s *Session) Exec(ctx context.Context, step Step) (Output, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if err := s.ctx.Err(); err != nil {
		return Output{}, err
	}
	stop := context.AfterFunc(ctx, s.cancel)
	defer stop()
	shell := step.Shell
	if shell == "" {
		shell = "sh"
	}
	var command strings.Builder
	fmt.Fprintf(&command, "cd %s || exit 1\n", quote(step.Directory))
	const scriptArgLimit = 32 << 10
	if len(step.Script) > scriptArgLimit {
		delimiter := "ACTIONLINT_SCRIPT"
		for strings.Contains(step.Script, delimiter) {
			delimiter = "ACTIONLINT_" + rand.Text()
		}
		fmt.Fprintf(&command, "cat > \"$1/script\" <<'%s'\n%s\n%s\ntruncate -s %d \"$1/script\" || exit 1\n", delimiter, step.Script, delimiter, len(step.Script))
	}
	command.WriteString("exec env ")
	for _, key := range slices.Sorted(maps.Keys(step.Env)) {
		if key == "" || strings.ContainsAny(key, "=\x00") {
			return Output{}, fmt.Errorf("invalid env key %q", key)
		}
		command.WriteString(quote(key + "=" + step.Env[key]))
		command.WriteByte(' ')
	}
	command.WriteString("GITHUB_ENV=/run/actionlint-files/env GITHUB_OUTPUT=/run/actionlint-files/output GITHUB_PATH=/run/actionlint-files/path GITHUB_STATE=/run/actionlint-files/state GITHUB_WORKSPACE=/workspace ")
	switch shell {
	case "sh":
		command.WriteString("/bin/sh -e ")
	case "bash":
		command.WriteString("bash --noprofile --norc -eo pipefail ")
	default:
		return Output{}, fmt.Errorf("unsupported shell %q", shell)
	}
	if len(step.Script) > scriptArgLimit {
		command.WriteString(`"$1/script"`)
	} else {
		command.WriteString("-c ")
		command.WriteString(quote(step.Script))
	}
	if command.Len() > 1<<20 {
		return Output{}, errors.New("step exceeds 1 MiB")
	}
	data := base64.StdEncoding.EncodeToString([]byte(command.String()))
	for len(data) > 0 {
		n := min(512, len(data))
		if _, err := fmt.Fprintf(s.stdin, "data %s\n", data[:n]); err != nil {
			return Output{}, err
		}

		line, err := s.line()
		if err != nil {
			return Output{}, err
		}
		if line != "actionlint-ack" {
			return Output{}, fmt.Errorf("unexpected guest acknowledgement: %.100q", line)
		}
		data = data[n:]
	}
	if _, err := io.WriteString(s.stdin, "exec\n"); err != nil {
		return Output{}, err
	}

	line, err := s.line()
	if err != nil {
		return Output{}, err
	}
	status, ok := strings.CutPrefix(line, "actionlint-result ")
	if !ok {
		return Output{}, fmt.Errorf("invalid guest result: %.100q", line)
	}
	code, err := strconv.Atoi(status)
	if err != nil || code < 0 || code > 255 {
		return Output{}, errors.New("invalid guest exit status")
	}
	result := Output{Code: code}
	var overflow error
	for i, dst := range []*string{&result.Stdout, &result.Stderr, &result.Environment, &result.Outputs, &result.Path, &result.State} {
		line, err = s.line()
		if err != nil {
			return Output{}, err
		}
		payload, truncated := strings.CutPrefix(line, "!")
		raw, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			return Output{}, fmt.Errorf("invalid guest stream: %w", err)
		}
		*dst = string(raw)
		if truncated {
			if i < 2 {
				if i == 0 {
					result.StdoutTruncated = true
				} else {
					result.StderrTruncated = true
				}
				*dst += "\n[actionlint: log truncated at 1 MiB]\n"
			} else {
				name := [...]string{"GITHUB_ENV", "GITHUB_OUTPUT", "GITHUB_PATH", "GITHUB_STATE"}[i-2]
				overflow = fmt.Errorf("%s exceeds 1 MiB", name)
			}
		}
	}
	return result, overflow
}

// Put transfers an artifact through a private block device, keeping large
// binary payloads off the framed console used for step results.
func (s *Session) Put(ctx context.Context, name string, data []byte) error {
	s.spoolMu.Lock()
	defer s.spoolMu.Unlock()
	const block = 65536
	off := s.nextOffset
	if off+int64(len(data)) > 8<<30 {
		return errors.New("job artifact transfer exceeds 8 GiB")
	}
	if _, err := s.spool.WriteAt(data, off); err != nil {
		return err
	}
	count := (len(data) + block - 1) / block
	s.nextOffset += int64(count) * block
	script := fmt.Sprintf("mkdir -p %s; blockdev --flushbufs /dev/wda; dd if=/dev/wda of=%s bs=%d skip=%d count=%d 2>/dev/null; truncate -s %d %s", quote(filepath.ToSlash(filepath.Dir(name))), quote(name), block, off/block, count, len(data), quote(name))
	out, err := s.Exec(ctx, Step{Directory: "/", Script: script})
	if err != nil {
		return err
	}
	if out.Code != 0 {
		return fmt.Errorf("stage guest artifact: %s", out.Stderr)
	}
	return nil
}

// Unpack streams a verified tar through the read-only input disk. Expanding
// compression on the host avoids an extra guest disk copy and emulated gzip.
func (s *Session) Unpack(ctx context.Context, root string, src io.Reader) error {
	s.spoolMu.Lock()
	defer s.spoolMu.Unlock()
	const block = 65536
	start := s.nextOffset
	limit := min(int64(1<<30), (8<<30)-start)
	if limit <= 0 {
		return errors.New("guest image input disk full")
	}
	n, err := io.Copy(io.NewOffsetWriter(s.spool, start), io.LimitReader(src, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return fmt.Errorf("uncompressed image layer exceeds %d bytes", limit)
	}
	blocks := (n + block - 1) / block
	s.nextOffset += blocks * block
	script := fmt.Sprintf("blockdev --flushbufs /dev/wda; dd if=/dev/wda bs=%d skip=%d count=%d 2>/dev/null | chroot %s /.actionlint-unpack/busybox tar -xpf -", block, start/block, blocks, quote(root))
	out, err := s.Exec(ctx, Step{Directory: "/", Script: script})
	if err != nil {
		return err
	}
	if out.Code != 0 {
		return fmt.Errorf("extract guest image: %s", out.Stderr)
	}
	return nil
}

// Get copies a bounded guest file back through this VM's private transfer disk.
func (s *Session) Get(ctx context.Context, name string, size int) ([]byte, error) {
	if size < 0 || size > 128<<20 {
		return nil, errors.New("invalid guest transfer size")
	}
	s.spoolMu.Lock()
	defer s.spoolMu.Unlock()
	if err := s.export.Truncate(0); err != nil {
		return nil, err
	}
	cmd := fmt.Sprintf("dd if=%s of=/dev/wdc bs=65536 count=%d conv=fsync 2>/dev/null", quote(name), (size+65535)/65536)
	out, err := s.Exec(ctx, Step{Directory: "/", Script: cmd})
	if err != nil {
		return nil, err
	}
	if out.Code != 0 {
		return nil, fmt.Errorf("read guest file: exit %d", out.Code)
	}
	b := make([]byte, size)
	_, err = s.export.ReadAt(b, 0)
	return b, err
}
