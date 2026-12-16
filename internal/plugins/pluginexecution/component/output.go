package component

import (
	"bytes"
	"context"
	"fmt"
	"sync"
)

type hostLogger struct {
	output *lineWriter
}

func (h hostLogger) Log(_ context.Context, message string) error {
	return h.output.writeHostLogMessage(message)
}

// lineWriter belongs to one invocation. The output budget of a lineWriter is never reset.
type lineWriter struct {
	// wacogo drains guest stdout and guest stderr on one goroutine each, and both goroutines write here.
	mutex   sync.Mutex
	log     func(string)
	pending []byte
	written int
	err     error
}

const (
	maxPluginOutput = 1 << 20
	maxPluginLine   = 64 << 10
)

func (w *lineWriter) Write(data []byte) (int, error) {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	return w.writeWhileHoldingMutex(data)
}

func (w *lineWriter) writeHostLogMessage(message string) error {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	// Preserve log-call boundaries without joining a partial stdio line.
	w.flushWhileHoldingMutex()
	_, err := w.writeWhileHoldingMutex([]byte(message))
	w.flushWhileHoldingMutex()
	return err
}

func (w *lineWriter) flushPendingLineAndReportWriteError() error {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	w.flushWhileHoldingMutex()
	return w.err
}

func (w *lineWriter) writeWhileHoldingMutex(data []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	if len(data) > maxPluginOutput-w.written {
		w.err = fmt.Errorf("plugin output exceeds %d bytes per call", maxPluginOutput)
		return 0, w.err
	}
	w.written += len(data)
	n := len(data)
	for len(data) > 0 {
		count := min(len(data), maxPluginLine-len(w.pending))
		if index := bytes.IndexByte(data[:count], '\n'); index >= 0 {
			w.pending = append(w.pending, data[:index]...)
			w.flushWhileHoldingMutex()
			data = data[index+1:]
			continue
		}
		w.pending = append(w.pending, data[:count]...)
		data = data[count:]
		if len(w.pending) == maxPluginLine {
			w.flushWhileHoldingMutex()
		}
	}
	return n, nil
}

func (w *lineWriter) flushWhileHoldingMutex() {
	if len(w.pending) != 0 && w.log != nil {
		w.log(string(w.pending))
	}
	w.pending = nil
}
