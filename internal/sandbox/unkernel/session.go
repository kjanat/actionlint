package unkernel

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
)

type Session struct {
	ctx     context.Context
	cancel  context.CancelFunc
	stdin   *os.File
	console *io.PipeReader
	lines   *bufio.Scanner
	done    chan struct{}
	err     error
	mu      sync.Mutex
	once    sync.Once
}
type Step struct {
	Script, Shell, Directory string
	Env                      map[string]string
}
type Output struct {
	Code                                 int
	Stdout, Stderr, Environment, Outputs string
}

func Open(ctx context.Context, bundle []byte, files map[string]File) (*Session, error) {
	dir, err := os.MkdirTemp("", "actionlint-boot-")
	if err != nil {
		return nil, err
	}
	r, w, err := os.Pipe()
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	stdout, out := io.Pipe()
	ctx, cancel := context.WithCancel(ctx)
	s := &Session{ctx: ctx, cancel: cancel, stdin: w, console: stdout, lines: bufio.NewScanner(stdout), done: make(chan struct{})}
	s.lines.Buffer(make([]byte, 4096), 3<<20)
	// Closing both host pipe ends wakes a blocked host import or console writer.
	stopIO := context.AfterFunc(ctx, func() { w.Close(); r.Close(); stdout.CloseWithError(ctx.Err()) })
	go func() {
		defer close(s.done)
		defer os.RemoveAll(dir)
		defer w.Close()
		defer r.Close()
		defer stopIO()
		s.err = runKernel(ctx, bundle, writeBootFiles(dir, files), r, out, "console=hvc0 quiet loglevel=0 rdinit=/actionlint-init")
		out.CloseWithError(s.err)
	}()
	for s.lines.Scan() {
		if s.lines.Text() == "actionlint-ready" {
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
	command.WriteString("exec env ")
	for _, key := range slices.Sorted(maps.Keys(step.Env)) {
		if key == "" || strings.ContainsAny(key, "=\x00") {
			return Output{}, fmt.Errorf("invalid env key %q", key)
		}
		command.WriteString(quote(key+"="+step.Env[key]) + " ")
	}
	command.WriteString("GITHUB_ENV=/tmp/al-env GITHUB_OUTPUT=/tmp/al-output GITHUB_WORKSPACE=/workspace ")
	switch shell {
	case "sh":
		command.WriteString("/bin/sh -e -c ")
	case "bash":
		command.WriteString("bash --noprofile --norc -eo pipefail -c ")
	default:
		return Output{}, fmt.Errorf("unsupported shell %q", shell)
	}
	command.WriteString(quote(step.Script))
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
		return Output{}, fmt.Errorf("invalid guest exit status")
	}
	result := Output{Code: code}
	for _, dst := range []*string{&result.Stdout, &result.Stderr, &result.Environment, &result.Outputs} {
		line, err = s.line()
		if err != nil {
			return Output{}, err
		}
		raw, err := base64.StdEncoding.DecodeString(line)
		if err != nil {
			return Output{}, fmt.Errorf("invalid guest stream: %w", err)
		}
		*dst = string(raw)
	}
	return result, nil
}
