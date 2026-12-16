package managed

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/files"
	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/scriptanalysis"
	"actionlint.kjanat.dev/v2/internal/checking/scriptanalysis/contract"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/model/calls/invocation"
	"actionlint.kjanat.dev/v2/internal/model/checkinputs"
	"actionlint.kjanat.dev/v2/internal/model/scripts"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/model/workflows/execution"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/finding"
)

var (
	sourceAccessWorkflow    = sourcetext.Reference{Document: "workflow", Revision: "r", Node: "document"}
	sourceAccessAction      = sourcetext.Reference{Document: "action", Revision: "r", Node: "document"}
	sourceAccessWorkflowRun = sourcetext.Reference{Document: "workflow", Revision: "r", Node: "run"}
	sourceAccessActionRun   = sourcetext.Reference{Document: "action", Revision: "r", Node: "run"}
)

func sourceAccessGraph(t *testing.T, callStep sourcetext.Position) (invocation.Graph, invocation.ID, invocation.ID) {
	t.Helper()
	builder, err := invocation.NewBuilder(invocation.EntryWorkflow, sourceAccessWorkflow, invocation.DefaultBudget())
	if err != nil {
		t.Fatal(err)
	}
	workflowScript, err := builder.AddScript(builder.RootContext(), sourceAccessWorkflowRun, invocation.ScriptRun, "")
	if err != nil {
		t.Fatal(err)
	}
	site := sourcetext.Reference{Document: sourceAccessWorkflow.Document, Revision: sourceAccessWorkflow.Revision, Node: "call"}
	ticket, err := builder.Begin(builder.RootContext(), site, invocation.Facts{Condition: invocation.ConditionEnabled, Uses: "owner/repo/action@v1", HasUses: true, Step: callStep})
	if err != nil {
		t.Fatal(err)
	}
	call, admitted := ticket.Context()
	if !admitted {
		t.Fatalf("call was not admitted: %v", ticket.Status())
	}
	expanded, err := invocation.Expanded(sourceAccessAction)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := builder.Resolve(call, expanded); err != nil {
		t.Fatal(err)
	}
	actionScript, err := builder.AddScript(call, sourceAccessActionRun, invocation.ScriptRun, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := builder.Close(call); err != nil {
		t.Fatal(err)
	}
	graph, err := builder.Publish()
	if err != nil {
		t.Fatal(err)
	}
	return graph, workflowScript, actionScript
}

func sourceAccessScript(occurrence invocation.ID, reference sourcetext.Reference, path, job string, line, column int) scriptanalysis.Unit {
	return scriptanalysis.Unit{
		Occurrence: occurrence, Reference: reference, Path: path, Site: &finding.Site{Job: job},
		Run: &definition.ExecRun{Run: &definition.String{Value: "echo test"}, RunPos: &sourcetext.Position{Line: line, Column: column}},
	}
}

func TestScriptSourceAccessSiteNamesScriptJobAndCallSite(t *testing.T) {
	t.Parallel()
	graph, workflowScript, actionScript := sourceAccessGraph(t, sourcetext.Position{Line: 22, Column: 9})
	unlocatedCallGraph, _, unlocatedActionScript := sourceAccessGraph(t, sourcetext.Position{})
	for _, tc := range []struct {
		name   string
		graph  invocation.Graph
		script scriptanalysis.Unit
		want   string
	}{
		{"workflow step", graph, sourceAccessScript(workflowScript, sourceAccessWorkflowRun, ".github/workflows/casks.yml", "macos", 62, 9), `.github/workflows/casks.yml:62:9 in job "macos"`},
		{"composite action step", graph, sourceAccessScript(actionScript, sourceAccessActionRun, "owner/repo/action/action.yml", "publish", 34, 7), `owner/repo/action/action.yml:34:7 in job "publish" called by "owner/repo/action@v1" in .github/workflows/release.yml:22:9`},
		{"composite call without a position", unlocatedCallGraph, sourceAccessScript(unlocatedActionScript, sourceAccessActionRun, "owner/repo/action/action.yml", "publish", 34, 7), `owner/repo/action/action.yml:34:7 in job "publish" called by "owner/repo/action@v1" in .github/workflows/release.yml`},
		{"unregistered script without job or position", graph, scriptanalysis.Unit{Path: ".github/workflows/casks.yml"}, ".github/workflows/casks.yml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := scriptSourceAccessSite(".github/workflows/release.yml", tc.graph, tc.script); got != tc.want {
				t.Fatalf("site=%q, want %q", got, tc.want)
			}
		})
	}
}

type workspaceRequestingGuest struct{ *fallbackGuest }

func (workspaceRequestingGuest) NegotiateTool(_ context.Context, data, _ json.RawMessage) (*checkinputs.ToolNegotiation, error) {
	return &checkinputs.ToolNegotiation{Options: data, Resources: []checkinputs.ToolResourceRequest{{Kind: checkinputs.ToolWorkspace}}}, nil
}

func (guest workspaceRequestingGuest) AnalyzeDocument(_ context.Context, input checkinputs.AnalyzerInput) ([]results.Diagnostic, error) {
	guest.inputs = append(guest.inputs, input)
	reference := slices.Concat(input.Scripts, input.Invoked)[0].Reference
	return []results.Diagnostic{{Path: input.Path, Reference: &reference, Message: "plugin"}}, nil
}

func TestDocumentPluginLocatesWithheldAndFailedSourceAccess(t *testing.T) {
	t.Parallel()
	graph, workflowScript, actionScript := sourceAccessGraph(t, sourcetext.Position{Line: 22, Column: 9})
	root, outside := t.TempDir(), t.TempDir()
	cfg, err := (configuration.RuleSet{}).ParseConfig([]byte("tools: {shellcheck: {config: {external-sources: true}}}"))
	if err != nil {
		t.Fatal(err)
	}
	outsideCfg, err := (configuration.RuleSet{}).ParseConfig(fmt.Appendf(nil, "tools: {shellcheck: {config: {external-sources: true, source-path: [%s]}}}", strconv.Quote(outside)))
	if err != nil {
		t.Fatal(err)
	}
	scope := &scriptanalysis.Scope{Config: cfg, Paths: execution.Paths{Workspace: root}, Reader: files.New(t.Context(), nil, nil)}
	outsideScope := &scriptanalysis.Scope{Config: outsideCfg, Paths: execution.Paths{Workspace: root}, Reader: files.New(t.Context(), nil, nil)}
	failed := sourceAccessScript(workflowScript, sourceAccessWorkflowRun, ".github/workflows/release.yml", "build", 12, 9)
	failed.Scope, failed.Execution = outsideScope, &scripts.Execution{Shell: scripts.Shell{Name: "bash"}, Directory: root, DirectoryKnown: true}
	withheld := sourceAccessScript(actionScript, sourceAccessActionRun, "owner/repo/action/action.yml", "publish", 34, 7)
	withheld.Scope, withheld.Execution = scope, &scripts.Execution{Shell: scripts.Shell{Name: "bash"}}
	guest := workspaceRequestingGuest{&fallbackGuest{}}
	var debug []string
	runner := documentRunner{
		documentRoute: shellcheckRoute, guest: guest, integrator: guest,
		context: contract.Context{
			Document: checkinputs.AnalyzerInput{Reference: graph.Entry().Reference, Path: ".github/workflows/release.yml", Kind: "workflow", ParseStatus: "complete"},
			Debug:    func(format string, args ...any) { debug = append(debug, fmt.Sprintf(format, args...)) },
		},
	}
	findings, err := runner.Analyze(t.Context(), scriptanalysis.Batch{CallGraph: graph, Scripts: []scriptanalysis.Unit{failed, withheld}})
	wantFailure := fmt.Sprintf(".github/workflows/release.yml:12:9 in job \"build\": shellcheck skipped the script: plugin source directory %q is outside workspace root ", outside)
	if err == nil || !strings.HasPrefix(err.Error(), wantFailure) {
		t.Fatalf("failure=%v, want prefix %q", err, wantFailure)
	}
	wantDebug := `owner/repo/action/action.yml:34:7 in job "publish" called by "owner/repo/action@v1" in .github/workflows/release.yml:22:9: unknown working directory; shellcheck analyzes only the embedded script`
	if !slices.Contains(debug, wantDebug) {
		t.Fatalf("debug=%q, want %q", debug, wantDebug)
	}
	if len(guest.inputs) != 1 || len(findings) != 1 || findings[0].Script != 1 {
		t.Fatalf("plugin inputs=%d findings=%+v", len(guest.inputs), findings)
	}
}
