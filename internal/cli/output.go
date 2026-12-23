package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/integrations/network"
	"actionlint.kjanat.dev/v2/internal/output"
	"actionlint.kjanat.dev/v2/internal/results/report"

	"actionlint.kjanat.dev/v2/internal/cli/exitcode"
)

type commandResultWriter struct {
	io.Writer
	err error
}

func (w *commandResultWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if err == nil && n < len(p) {
		err = io.ErrShortWrite
	}
	if w.err == nil {
		w.err = err
	}
	return n, err
}

func resolveTemplate(r renderOptions) (renderOptions, error) {
	if r.TemplateFile != "" {
		data, err := os.ReadFile(r.TemplateFile)
		if err != nil {
			return r, fmt.Errorf("could not read template file %q: %w", r.TemplateFile, err)
		}
		r.Template = string(data)
		if r.Template == "" {
			return r, fmt.Errorf("template file %q is empty", r.TemplateFile)
		}
	}
	return r, nil
}

// commandJSONLogWriter emits complete JSON log records and interleaves no
// contents. Debug output can arrive in fragments and from concurrent file checks.
type commandJSONLogWriter struct {
	mu      sync.Mutex
	pending string
	out     io.Writer
}

func (w *commandJSONLogWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pending += string(p)
	for {
		line, rest, ok := strings.Cut(w.pending, "\n")
		if !ok {
			break
		}
		w.pending = rest
		if err := output.WriteJSONRecord(w.out, struct {
			Log string `json:"log"`
		}{line}); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func (a *commandApp) reportError(err error) int {
	if _, required := errors.AsType[*checking.RequiredPolicyError](err); !required && a.inv.Operation != operationConfigInit && network.OnlyOffline(err) {
		if a.inv.Check.LogLevel.PermitsFatalErrorMessages() {
			a.writeWarning("Could not complete this command: " + err.Error() + ". Run actionlint cache warm while online, then retry.")
		}
		return 0
	}
	status := exitcode.ExitFailure
	_, isUsageError := errors.AsType[exitcode.UsageError](err)
	if isUsageError {
		status = exitcode.ExitInvalidCommandOption
	}
	failure, partial := errors.AsType[*checkAnalysisError](err)
	jsonFindingsRecord := partial && len(failure.result.Diagnostics) != 0 && (a.errorJSON || a.jsonOutput()) && a.inv.Operation == "check"
	if !isUsageError && !jsonFindingsRecord && !a.inv.Check.LogLevel.PermitsFatalErrorMessages() {
		return status
	}
	if a.errorJSON || a.jsonOutput() {
		if a.inv.Operation == "check" {
			result := exitcode.NewCheckResult(status)
			if partial {
				findings := report.FromAnalysis(*failure.result)
				findings.Status, findings.Completed, findings.ExitCode = result.Status, result.Completed, result.ExitCode
				result = findings
			}
			result.Error = err.Error()
			_ = output.WriteJSONRecord(a.streams.Stderr, result)
			return status
		}
		_ = output.WriteJSONRecord(a.streams.Stderr, struct {
			Error    string `json:"error"`
			ExitCode int    `json:"exit_code"`
		}{err.Error(), status})
	} else {
		_, _ = fmt.Fprintln(a.streams.Stderr, err)
	}
	return status
}
