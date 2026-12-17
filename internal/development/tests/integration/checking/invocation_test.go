package checking_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/rule"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
	"actionlint.kjanat.dev/v2/internal/model/checkinputs"
	"actionlint.kjanat.dev/v2/internal/results"
)

type invocationAnalyzer struct {
	mu     sync.Mutex
	inputs []checkinputs.AnalyzerInput
}

func (*invocationAnalyzer) Descriptor() checkinputs.Descriptor {
	return checkinputs.Descriptor{Name: "composite-scripts", Category: "correctness", RequiredInputs: []rule.InputKind{rule.Scripts, rule.Invocations, rule.Execution}}
}

func (a *invocationAnalyzer) AnalyzeDocument(_ context.Context, input checkinputs.AnalyzerInput) ([]results.Diagnostic, error) {
	if err := input.ValidateInvocations(); err != nil {
		return nil, err
	}
	a.mu.Lock()
	a.inputs = append(a.inputs, input)
	a.mu.Unlock()
	var findings []results.Diagnostic
	for _, script := range input.Invoked {
		start, ok := script.Position(1, 6, false)
		if !ok {
			continue
		}
		end, _ := script.Position(1, 11, true)
		call, found := input.CallGraph.Call(script.Occurrence.Owner)
		if !found {
			return nil, fmt.Errorf("missing owner %q", script.Occurrence.Owner)
		}
		findings = append(findings, results.Diagnostic{Reference: &script.Reference, Message: "invoked " + call.Uses(), Path: script.Path, Start: start, End: end})
	}
	return findings, nil
}

func TestPublicCompositeInvocationFacts(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		".git/HEAD":                        "ref: refs/heads/main\n",
		".github/actions/greet/action.yml": "name: greet\ndescription: greet\nruns:\n  using: composite\n  steps:\n    - run: echo hello\n      shell: bash\n",
		".github/workflows/ci.yml":         "on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v6\n      - uses: ./.github/actions/greet\n      - run: echo hi\npermissions: {}\n",
	} {
		full := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a := &invocationAnalyzer{}
	workflow := filepath.Join(root, ".github", "workflows", "ci.yml")
	result, err := checking.Check(t.Context(), checking.Options{
		WorkingDir: root, Analyzers: []results.AnalyzerRegistration{{Analyzer: a}}, SkipProjectConfig: true,
	}, checkrequest.Request{Kind: checkrequest.Files, Paths: []string{workflow}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.inputs) != 1 {
		t.Fatalf("inputs=%d", len(a.inputs))
	}
	input := a.inputs[0]
	if len(input.Scripts) != 1 || len(input.Invoked) != 1 {
		t.Fatalf("scripts=%+v invoked=%+v", input.Scripts, input.Invoked)
	}
	declared := input.Scripts[0]
	if declared.Path != "" || declared.JobID != "build" || declared.Occurrence.Owner != input.CallGraph.RootID() || declared.Runtime == nil {
		t.Fatalf("declared script=%+v", declared)
	}
	if declared.Runtime.Shell.Name != "bash" || !declared.Runtime.Shell.Known() || !declared.Runtime.Shell.Implicit {
		t.Fatalf("declared runtime=%+v", declared.Runtime)
	}
	invoked := input.Invoked[0]
	if !strings.HasSuffix(filepath.ToSlash(invoked.Path), ".github/actions/greet/action.yml") || invoked.JobID != "build" || invoked.Text != "echo hello" || invoked.Shell != "bash" {
		t.Fatalf("invoked script=%+v", invoked)
	}
	call, found := input.CallGraph.Call(invoked.Occurrence.Owner)
	facts, _ := call.Facts()
	if !found || facts.Uses != "./.github/actions/greet" || call.Parent() != input.CallGraph.RootID() || facts.Step.Line != 7 || call.Depth() != 1 {
		t.Fatalf("invocation=%+v", call)
	}
	if invoked.Reference.Node == "" || invoked.Reference.Document == input.Reference.Document || call.Site().Document != input.Reference.Document || call.Site().Node == "" || invoked.Reference.Address != "runs.steps[0]" {
		t.Fatalf("source and invocation identities were conflated: %+v %+v", invoked.Reference, call.Site())
	}
	if invoked.Runtime == nil || invoked.Runtime.Shell.Name != "bash" || invoked.Runtime.Shell.Implicit || !invoked.Runtime.DirectoryKnown || invoked.Runtime.Directory != resolved {
		t.Fatalf("invoked runtime=%+v (root %s)", invoked.Runtime, resolved)
	}
	if invoked.Start != (sourcetext.Position{Line: 6, Column: 12}) {
		t.Fatalf("invoked start=%+v", invoked.Start)
	}
	if len(result.Diagnostics) != 1 {
		t.Fatalf("diagnostics=%+v", result.Diagnostics)
	}
	finding := result.Diagnostics[0]
	if finding.Reference == nil || *finding.Reference != invoked.Reference || finding.Rule != "composite-scripts" || !strings.HasSuffix(filepath.ToSlash(finding.Path), ".github/actions/greet/action.yml") || finding.Start != (sourcetext.Position{Line: 6, Column: 17}) || finding.End != (sourcetext.Position{Line: 6, Column: 22}) {
		t.Fatalf("finding=%+v", finding)
	}
}

func TestNestedCompositeCallerHasIdentityWithoutDeclaredScripts(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for path, content := range map[string]string{
		".git/HEAD":                "ref: refs/heads/main\n",
		".github/workflows/ci.yml": "on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: ./outer\npermissions: {}\n",
		"outer/action.yml":         "name: outer\ndescription: outer\nruns:\n  using: composite\n  steps:\n    - id: call-inner\n      uses: ./inner\n",
		"inner/action.yml":         "name: inner\ndescription: inner\nruns:\n  using: composite\n  steps:\n    - run: echo hello\n      shell: bash\n",
	} {
		full := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	capture := &invocationAnalyzer{}
	_, err := checking.Check(t.Context(), checking.Options{WorkingDir: root, SkipProjectConfig: true, Analyzers: []results.AnalyzerRegistration{{Analyzer: capture}}}, checkrequest.Request{Kind: checkrequest.Files, Paths: []string{filepath.Join(root, ".github", "workflows", "ci.yml")}})
	if err != nil {
		t.Fatal(err)
	}
	if len(capture.inputs) != 1 || len(capture.inputs[0].Invoked) != 1 {
		t.Fatalf("inputs: %+v", capture.inputs)
	}
	input := capture.inputs[0]
	script := input.Invoked[0]
	call, found := input.CallGraph.Call(script.Occurrence.Owner)
	if !found || call.Site().Node == "" || !strings.HasSuffix(call.Site().Document, "/outer/action.yml") || call.Site().Address != "runs.steps[0]" || !strings.HasSuffix(script.Reference.Document, "/inner/action.yml") {
		t.Fatalf("lost intermediate caller identity: %+v %+v", script.Reference, call)
	}
}
