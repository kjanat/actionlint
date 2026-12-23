package checking

import (
	"fmt"
	"io"
	"sync"
)

type analysisLogger struct {
	logOut           io.Writer
	verbose          bool
	debugOutput      bool
	suppressWarnings bool
}

type analysisLogWriter struct {
	mu  sync.Mutex
	out io.Writer
}

func (w *analysisLogWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.out.Write(p)
}

func (l *analysisLogger) log(args ...any) {
	if l.verbose {
		_, _ = io.WriteString(l.logOut, "verbose: "+fmt.Sprintln(args...))
	}
}

func (l *analysisLogger) debug(format string, args ...any) {
	if l.debugOutput {
		_, _ = fmt.Fprintf(l.logOut, "[Linter] "+format+"\n", args...)
	}
}

func (l *analysisLogger) debugWriter() io.Writer {
	if !l.debugOutput {
		return nil
	}
	return l.logOut
}

func (l *analysisLogger) warn(err error) {
	if l.logOut != nil && !l.suppressWarnings {
		_, _ = fmt.Fprintln(l.logOut, "warning:", err)
	}
}
