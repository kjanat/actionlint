package component

import (
	"context"
	"maps"
	"strings"
	"sync"
	"testing"
)

func TestHostLogSharesOutputBudget(t *testing.T) {
	t.Parallel()
	var lines []string
	w := &lineWriter{log: func(line string) { lines = append(lines, line) }}
	h := hostLogger{output: w}
	if _, err := w.Write([]byte(strings.Repeat("x", maxPluginOutput-4))); err != nil {
		t.Fatal(err)
	}
	if err := h.Log(context.Background(), "last"); err != nil {
		t.Fatal(err)
	}
	if err := h.Log(context.Background(), "overflow"); err == nil {
		t.Fatal("host log bypassed shared budget")
	}
	if _, err := w.Write([]byte("x")); err == nil {
		t.Fatal("stdio ignored host log overflow")
	}
	for _, line := range lines {
		if len(line) > maxPluginLine {
			t.Fatal("unbounded host log line")
		}
	}
}

func TestStdoutStderrAndHostLogWriteWholeLinesConcurrently(t *testing.T) {
	t.Parallel()
	const linesPerWriter = 200
	var lines []string
	w := &lineWriter{log: func(line string) { lines = append(lines, line) }}
	h := hostLogger{output: w}
	var writers sync.WaitGroup
	for _, stream := range []string{"stdout", "stderr"} {
		writers.Go(func() {
			for range linesPerWriter {
				if _, err := w.Write([]byte(stream + "\n")); err != nil {
					t.Error(err)
				}
			}
		})
	}
	writers.Go(func() {
		for range linesPerWriter {
			if err := h.Log(context.Background(), "host"); err != nil {
				t.Error(err)
			}
		}
	})
	writers.Wait()
	if err := w.flushPendingLineAndReportWriteError(); err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	for _, line := range lines {
		count[line]++
	}
	want := map[string]int{"stdout": linesPerWriter, "stderr": linesPerWriter, "host": linesPerWriter}
	if !maps.Equal(count, want) {
		t.Fatalf("lines %v; want %v", count, want)
	}
}

func TestOutputBounds(t *testing.T) {
	t.Parallel()
	var lines []string
	w := &lineWriter{log: func(line string) { lines = append(lines, line) }}
	chunk := strings.Repeat("x", maxPluginLine)
	for range maxPluginOutput / len(chunk) {
		if n, err := w.Write([]byte(chunk)); err != nil || n != len(chunk) {
			t.Fatalf("write=%d, %v", n, err)
		}
		if cap(w.pending) > maxPluginLine {
			t.Fatalf("pending buffer holds %d bytes", cap(w.pending))
		}
	}
	if _, err := w.Write([]byte("overflow")); err == nil {
		t.Fatal("output budget ignored")
	}
	if _, err := w.Write([]byte("\n")); err == nil {
		t.Fatal("output error was not sticky")
	}
	for _, line := range lines {
		if len(line) > maxPluginLine {
			t.Fatal("unbounded log entry")
		}
	}
}
