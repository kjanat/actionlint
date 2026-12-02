//go:build js && wasm

// Command actionlint-lsp-wasm hosts the shared language server in a browser worker.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"sync/atomic"
	"syscall/js"
	"time"

	"actionlint.kjanat.dev/v2/internal/assembly"
	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/checking/scriptanalysis/backends"
	"actionlint.kjanat.dev/v2/internal/checking/scriptanalysis/registry"
	"actionlint.kjanat.dev/v2/internal/lsp"
	"actionlint.kjanat.dev/v2/internal/plugins/pluginselection"
	"actionlint.kjanat.dev/v2/internal/workflowrun"
	"actionlint.kjanat.dev/v2/internal/workflowrun/assets"
	"actionlint.kjanat.dev/v2/internal/workflowrun/results"
)

var requestSequence atomic.Uint64

func hostRequest(ctx context.Context, method string, params any, binary ...[]byte) (js.Value, error) {
	if err := ctx.Err(); err != nil {
		return js.Undefined(), err
	}
	encoded, err := json.Marshal(params)
	if err != nil {
		return js.Undefined(), err
	}
	id := strconv.FormatUint(requestSequence.Add(1), 10)
	type response struct {
		value js.Value
		err   error
	}
	responses := make(chan response, 1)
	resolve := js.FuncOf(func(_ js.Value, args []js.Value) any { responses <- response{value: args[0]}; return nil })
	reject := js.FuncOf(func(_ js.Value, args []js.Value) any {
		responses <- response{err: errors.New(js.Global().Get("String").Invoke(args[0]).String())}
		return nil
	})
	defer resolve.Release()
	defer reject.Release()
	payload := js.Undefined()
	if len(binary) > 0 {
		payload = js.Global().Get("Uint8Array").New(len(binary[0]))
		js.CopyBytesToJS(payload, binary[0])
	}
	js.Global().Call("actionlintHostRequest", id, method, string(encoded), payload).Call("then", resolve, reject)
	select {
	case result := <-responses:
		return result.value, result.err
	case <-ctx.Done():
		// The bridge rejects its promise when cancelled. Wait for that callback
		// before releasing the Go functions the JavaScript promise can call.
		js.Global().Call("actionlintCancelHostRequest", id)
		<-responses
		return js.Undefined(), ctx.Err()
	}
}

func serve(ctx context.Context, in io.Reader, out io.Writer) error {
	var workspace, namespace lsp.WorkspaceURIs
	var tools []string
	var platform, gitBaseURL string
	return lsp.ServeWithOptions(ctx, in, out, lsp.Options{
		RunJob: func(ctx context.Context, doc lsp.Document, params json.RawMessage) (any, error) {
			var req workflowrun.Request
			if err := json.Unmarshal(params, &req); err != nil {
				return nil, err
			}
			store := &assets.Store{GitBaseURL: gitBaseURL, ActionCache: browserActions{}, FixedURL: func(name string) string { return js.Global().Get("actionlintGuestAssets").Get(name).String() }}
			store.LocalImage = func(ctx context.Context, name string) ([]byte, error) {
				v, err := hostRequest(ctx, "actionlint/localImage", name)
				if err != nil || v.IsNull() || v.IsUndefined() {
					return nil, err
				}
				n := v.Get("byteLength").Int()
				if n < 0 || n > 512<<20 {
					return nil, errors.New("oversized OCI image archive")
				}
				b := make([]byte, n)
				js.CopyBytesToGo(b, v)
				return b, nil
			}
			service := results.New(browserCache{scope: workspace.URI(workspace.Directory())})
			req.Results = service
			req.Ref = "refs/heads/main"
			req.Assets = store
			req.PutRuntime = func(ctx context.Context, id, asset, name string) error {
				integrity, err := assets.RuntimeIntegrity(asset)
				if err != nil {
					return err
				}
				_, err = hostRequest(ctx, "actionlint/putRuntime", map[string]string{"Session": id, "Asset": asset, "Name": name, "Integrity": integrity})
				return err
			}
			req.Get = func(ctx context.Context, id, name string, size int) ([]byte, error) {
				v, err := hostRequest(ctx, "actionlint/getFile", map[string]any{"Session": id, "Name": name, "Size": size})
				if err != nil {
					return nil, err
				}
				if v.Get("byteLength").Int() != size {
					return nil, errors.New("incomplete guest file transfer")
				}
				b := make([]byte, size)
				js.CopyBytesToGo(b, v)
				return b, nil
			}
			req.Put = func(ctx context.Context, id, name string, data []byte) error {
				_, err := hostRequest(ctx, "actionlint/putFile", map[string]string{"Session": id, "Name": name}, data)
				return err
			}
			req.End = func(id string) {
				closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer cancel()
				_, _ = hostRequest(closing, "actionlint/endGuest", map[string]string{"Session": id})
			}
			report, err := workflowrun.Run(ctx, doc.Text, req, func(stepCtx context.Context, cmd workflowrun.Command) (workflowrun.Result, error) {
				var res workflowrun.Result
				value, err := hostRequest(stepCtx, "actionlint/execStep", cmd)
				if err != nil {
					return res, err
				}
				if value.Type() != js.TypeString {
					return res, errors.New("expected a JSON step result")
				}
				var raw struct {
					Code                                              int
					Stdout, Stderr, Environment, Outputs, State, Path string
					StdoutTruncated, StderrTruncated                  bool
				}
				if err := json.Unmarshal([]byte(value.String()), &raw); err != nil {
					return res, err
				}
				res.Code, res.Stdout, res.Stderr = raw.Code, raw.Stdout, raw.Stderr
				res.StdoutTruncated, res.StderrTruncated = raw.StdoutTruncated, raw.StderrTruncated
				res.Environment, err = workflowrun.Records(raw.Environment)
				if err != nil {
					return res, err
				}
				res.Path = raw.Path
				res.State, err = workflowrun.Records(raw.State)
				if err != nil {
					return res, err
				}
				res.Outputs, err = workflowrun.Records(raw.Outputs)
				return res, err
			})
			if err != nil {
				return nil, err
			}
			report.Artifacts, err = service.Publish(func(a results.Artifact, data []byte) (string, error) {
				url, err := hostRequest(ctx, "actionlint/publishArtifact", a.ContentType, data)
				if err != nil {
					return "", err
				}
				return url.String(), nil
			})
			return report, err
		},
		Initialize: func(raw json.RawMessage) error {
			var params struct {
				RootURI          string `json:"rootUri"`
				WorkspaceFolders []struct {
					URI string `json:"uri"`
				} `json:"workspaceFolders"`
				Options struct {
					Tools      []string `json:"tools"`
					Platform   string   `json:"platform"`
					GitBaseURL string   `json:"gitBaseURL"`
				} `json:"initializationOptions"`
			}
			if err := json.Unmarshal(raw, &params); err != nil {
				return err
			}
			root := params.RootURI
			if root == "" && len(params.WorkspaceFolders) > 0 {
				root = params.WorkspaceFolders[0].URI
			}
			if root == "" {
				root = "file:///workspace"
			}
			var err error
			workspace, namespace, err = workspacePaths(root)
			if err != nil {
				return err
			}
			for _, name := range params.Options.Tools {
				if !slices.Contains(registry.IDs(), name) {
					return fmt.Errorf("no bundled tool provider is named %q", name)
				}
			}
			tools = slices.Clone(params.Options.Tools)
			platform = params.Options.Platform
			gitBaseURL = params.Options.GitBaseURL
			return nil
		},
		PathFromURI: workspace.Path,
		URIFromPath: workspace.URI,
		Complete:    lsp.CompleteDocument,
		Discover: func(ctx context.Context, paths []string, noIgnore bool) ([]string, error) {
			return (hostFilesystem{ctx: ctx, workspace: workspace, namespace: namespace, platform: platform}).discover(ctx, paths, noIgnore)
		},
		Analyze: func(ctx context.Context, documents map[string]lsp.Document) (analysis lsp.Analysis, err error) {
			selections := registry.ToolSelections{}
			for _, name := range tools {
				selections[name] = toolSelection(ctx, name)
			}
			options := checking.Options{WorkingDir: workspace.Directory(), SkipProjectConfig: true, Tools: registry.Registrations(selections), ReadFile: (hostFilesystem{ctx: ctx, workspace: workspace, platform: platform}).ReadFile}
			session, err := assembly.Open(ctx, options, pluginselection.Sources{})
			if err != nil {
				return lsp.Analysis{}, err
			}
			defer func() { err = errors.Join(err, session.Close(ctx)) }()
			return lsp.AnalyzeEditorDocuments(ctx, session.Options, documents)
		},
	})
}

func toolSelection(ctx context.Context, name string) backends.ToolSelection {
	return backends.ToolSelection{Runner: func(args []string, script string) ([]byte, error) {
		value, err := hostRequest(ctx, "actionlint/runTool", struct {
			Name  string   `json:"name"`
			Args  []string `json:"args"`
			Stdin string   `json:"stdin"`
		}{name, args, script})
		if err != nil {
			return nil, err
		}
		if value.Type() != js.TypeString {
			return nil, errors.New("tool response must be text")
		}
		return []byte(value.String()), nil
	}}
}

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	in, input := io.Pipe()
	output, out := io.Pipe()
	defer in.Close()
	defer out.Close()
	queue := make(chan string, 128)
	receive := js.FuncOf(func(_ js.Value, args []js.Value) any {
		select {
		case queue <- args[0].String():
			return true
		default:
			return false
		}
	})
	defer receive.Release()
	js.Global().Set("actionlintReceiveMessage", receive)
	go func() {
		defer input.Close()
		for {
			select {
			case <-ctx.Done():
				return
			case text := <-queue:
				if _, err := fmt.Fprintf(input, "Content-Length: %d\r\n\r\n%s", len(text), text); err != nil {
					return
				}
			}
		}
	}()
	go func() {
		reader := bufio.NewReader(output)
		for {
			message, err := lsp.ReadFramedPayload(reader)
			if err != nil {
				return
			}
			js.Global().Call("actionlintSendMessage", string(message))
		}
	}()
	js.Global().Call("actionlintReady")
	if err := serve(ctx, in, out); err != nil && !errors.Is(err, context.Canceled) {
		js.Global().Call("actionlintServerError", err.Error())
	}
}
