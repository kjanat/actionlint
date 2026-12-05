package results_test

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
	"actionlint.kjanat.dev/v2/internal/model/calls/invocation"
	"actionlint.kjanat.dev/v2/internal/output"

	"actionlint.kjanat.dev/v2/internal/results"

	"actionlint.kjanat.dev/v2/internal/cli/exitcode"
	"actionlint.kjanat.dev/v2/internal/results/outline"
	"actionlint.kjanat.dev/v2/internal/results/report"
	validator "github.com/santhosh-tekuri/jsonschema/v6"
)

func TestCheckResultSchema(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("schemas/results/v1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	partial := report.Analysis{IncompleteChecks: []report.IncompleteCheck{{Source: sourcetext.Reference{Document: "/work/ci.yml", Revision: "abc"}, Rule: "workflow-run-names", Reason: "producer names unavailable"}}}
	entry := sourcetext.Reference{Document: "/work/ci.yml", Revision: "abc", Node: "root"}
	partial.IncompleteChecks = append(partial.IncompleteChecks, report.IncompleteCheck{
		Source:     sourcetext.Reference{Document: "/work/action.yml", Revision: "def"},
		Invocation: report.CheckInvocation{Entry: entry, ID: invocation.ID(strings.Repeat("a", 64))},
		Rule:       "shellcheck", Reason: "tool unavailable",
	})
	partial.Providers = []report.ProviderStatus{
		{Kind: report.PluginProvider, Name: "github.com/kjanat/actionlint-plugin-shellcheck", Version: "v0.3.1", Digest: strings.Repeat("a", 64), OnDemand: true},
		{Kind: report.ToolProvider, Name: "shellcheck", Inactive: "completed no check", Incomplete: []string{"tool unavailable"}},
	}
	partial.CollectedByRule = []report.RuleCollection{{Rule: "shellcheck", Findings: 0, Completed: 0}, {Rule: "workflow-run-names", Findings: 1, Completed: 0}}
	partial.FindingsAddedDuringSuppressionEvaluationByRule = []report.RuleFindingCount{{Rule: "unused-suppression", Findings: 1}}
	call := invocation.ID(strings.Repeat("b", 64))
	compositeStep := report.SourceLocation{Path: "action.yml", Address: "runs.steps[0]", Start: &sourcetext.Position{Line: 6, Column: 7}}
	partial.EntryFileAnalyses = []report.EntryFileAnalysis{{Path: "ci.yml", Status: report.EntryFileAnalysisIncomplete, ConfigurationSources: []string{".github/actionlint.yaml"}}}
	partial.ActionInvocations = []report.ActionInvocation{
		{Entry: "ci.yml", ID: call, Site: report.SourceLocation{Path: "ci.yml", Address: `jobs["build"].steps[0]`}, Uses: "./action", Outcome: "expanded", Target: &report.SourceLocation{Path: "action.yml", Address: "$"}},
		{Entry: "ci.yml", ID: invocation.ID(strings.Repeat("c", 64)), Parent: call, Site: compositeStep, Uses: "example/action@v1", Outcome: "unavailable", Reason: "not-fetched"},
	}
	partial.RunStepExecutions = []report.RunStepExecution{{Entry: "ci.yml", Invocation: call, Step: compositeStep, Shell: "bash", ImplicitShell: true, WorkingDirectory: "app"}}
	partial.Documents = outline.Outlines{outline.WorkflowOutline{Path: "ci.yml", ParseStatus: "complete", Triggers: []string{"push"}, Jobs: []outline.JobOutline{
		{ID: "build", Needs: []string{}, Steps: []outline.StepOutline{{Kind: "uses", Uses: "./action"}}},
	}}}
	encoded, err := json.Marshal(exitcode.AnalysisResult(partial, false))
	if err != nil {
		t.Fatal(err)
	}
	var projected map[string]any
	if err := json.Unmarshal(encoded, &projected); err != nil {
		t.Fatal(err)
	}
	var document any
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	compiler := validator.NewCompiler()
	const location = "https://example.com/result.schema.json"
	if err := compiler.AddResource(location, document); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile(location)
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(projected); err != nil {
		t.Fatalf("incomplete-check result violates its schema: %v\n%s", err, encoded)
	}
	providers, _ := projected["providers"].([]any)
	rules, _ := projected["rules"].([]any)
	if len(providers) != 2 || len(rules) != 3 {
		t.Fatalf("providers or rules missing from result: %s", encoded)
	}
	files, _ := projected["files"].([]any)
	invocations, _ := projected["invocations"].([]any)
	runSteps, _ := projected["run_steps"].([]any)
	if len(files) != 1 || len(invocations) != 2 || len(runSteps) != 1 {
		t.Fatalf("files, invocations or run steps missing from result: %s", encoded)
	}
	for _, malformed := range []struct{ field, records string }{
		{"providers", `[{"kind":"linter","name":"ruff"}]`},
		{"providers", `[{"kind":"plugin","name":"p","digest":"ABC"}]`},
		{"providers", `[{"kind":"plugin","name":"p","on_demand":false}]`},
		{"providers", `[{"kind":"tool","name":"ruff","inactive":""}]`},
		{"providers", `[{"kind":"tool"}]`},
		{"rules", `[{"rule":"shellcheck","collected":-1,"completed":0}]`},
		{"rules", `[{"rule":"shellcheck","collected":0}]`},
		{"rules", `[{"rule":"unused-suppression","collected":0,"added_during_suppression_evaluation":0}]`},
		{"rules", `[{"rule":"shellcheck","completed":1}]`},
		{"rules", `[{"rule":"shellcheck","collected":0,"completed":null}]`},
		{"rules", `[{"rule":"unused-suppression","collected":0,"added_during_suppression_evaluation":1.5}]`},
		{"files", `[{"path":"ci.yml","analysis":"skipped"}]`},
		{"files", `[{"path":"ci.yml"}]`},
		{"invocations", `[{"entry":"ci.yml","id":"call","outcome":"expanded","site":{"path":"ci.yml","address":"$"}}]`},
		{"invocations", `[{"entry":"ci.yml","id":"` + strings.Repeat("a", 64) + `","outcome":"expanded","site":{"path":"ci.yml","address":""}}]`},
		{"run_steps", `[{"entry":"ci.yml","step":{"path":"ci.yml","address":"$"},"implicit_shell":false}]`},
		{"run_steps", `[{"entry":"ci.yml"}]`},
		{"documents", `[{"kind":"workflow","path":"ci.yml","parse_status":"complete","triggers":[],"jobs":[],"diagnostic_count":-1}]`},
		{"documents", `[{"kind":"workflow","path":"ci.yml","parse_status":"complete","triggers":[],"jobs":[{"id":"build","needs":[],"steps":[{"kind":"run","diagnostic_count":1.5}]}]}]`},
	} {
		original := projected[malformed.field]
		var value any
		if err := json.Unmarshal([]byte(malformed.records), &value); err != nil {
			t.Fatal(err)
		}
		projected[malformed.field] = value
		if err := schema.Validate(projected); err == nil {
			t.Errorf("schema accepted malformed %s: %s", malformed.field, malformed.records)
		}
		projected[malformed.field] = original
	}
	var records struct {
		Checks []map[string]json.RawMessage `json:"incomplete_checks"`
	}
	if err := json.Unmarshal(encoded, &records); err != nil {
		t.Fatal(err)
	}
	if len(records.Checks) != 2 || records.Checks[0]["invocation"] != nil || records.Checks[1]["invocation"] == nil {
		t.Fatalf("unknown invocation was invented or known invocation lost: %s", encoded)
	}
	for _, invalid := range []string{
		`null`, `{}`, `{"id":"` + strings.Repeat("a", 64) + `"}`,
		`{"entry":{"document":"ci.yml","revision":"abc","node":"root","address":""}}`,
		`{"entry":{"document":"ci.yml","revision":"abc","node":"root","address":""},"id":"bad"}`,
		`{"entry":{"document":"ci.yml","revision":"","node":"root","address":""},"id":"` + strings.Repeat("a", 64) + `"}`,
	} {
		var identity any
		if err := json.Unmarshal([]byte(invalid), &identity); err != nil {
			t.Fatal(err)
		}
		projected["incomplete_checks"] = []any{map[string]any{
			"source": map[string]any{"document": "action.yml", "revision": "def", "node": "", "address": ""},
			"reason": "tool unavailable", "invocation": identity,
		}}
		if err := schema.Validate(projected); err == nil {
			t.Errorf("schema accepted malformed invocation: %s", invalid)
		}
	}
	for _, runtime := range []string{
		`using: composite
  steps:
    - uses: actions/checkout@v7`,
		`using: node24
  main: action.mjs
  pre: pre.mjs`,
		`using: docker
  image: Dockerfile
  args: [hello]`,
		"plugin: internal/check",
		"using: future-runtime",
	} {
		analysis, err := checking.Analyze(t.Context(), checking.Options{}, []workspace.InputFile{{Path: "action.yml", Content: []byte(`name: Test
description: Test action
runs:
  ` + runtime + "\n")}})
		if err != nil {
			t.Fatal(err)
		}
		result := exitcode.NewCheckResult(0)
		result.Documents = analysis.Documents
		data, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		var value map[string]any
		if err := json.Unmarshal(data, &value); err != nil {
			t.Fatal(err)
		}
		if err := schema.Validate(value); err != nil {
			t.Fatalf("runtime %q: %v\n%s", runtime, err, data)
		}
	}
	for _, invalid := range []string{
		`{"kind":"workflow","path":"ci.yml","parse_status":"complete","triggers":[],"jobs":[],"runs":{"kind":"composite","steps":[]}}`,
		`{"kind":"action","path":"action.yml","parse_status":"complete","inputs":[],"outputs":[],"jobs":[],"runs":{"kind":"composite","steps":[]}}`,
		`{"kind":"action","path":"action.yml","parse_status":"complete","inputs":[],"outputs":[],"runs":{"kind":"javascript","using":"node24","steps":[]}}`,
	} {
		data, err := json.Marshal(exitcode.NewCheckResult(0))
		if err != nil {
			t.Fatal(err)
		}
		var value map[string]any
		if err := json.Unmarshal(data, &value); err != nil {
			t.Fatal(err)
		}
		var document any
		if err := json.Unmarshal([]byte(invalid), &document); err != nil {
			t.Fatal(err)
		}
		value["documents"] = []any{document}
		if err := schema.Validate(value); err == nil {
			t.Fatalf("schema accepted mixed document/runtime: %s", invalid)
		}
	}
	diagnostic := results.Diagnostic{
		Rule: "shellcheck", Code: "SC2086", Severity: "warning", Message: "Quote variable", Path: "ci.yml",
		Start: sourcetext.Position{Line: 2, Column: 3}, End: sourcetext.Position{Line: 3, Column: 4}, Snippet: "echo $value",
		Fixes: []results.Fix{{Description: "Quote", Edits: []results.Edit{{Path: "ci.yml", Start: sourcetext.Position{Line: 2, Column: 3}, End: sourcetext.Position{Line: 3, Column: 4}, Replacement: "\"$value\""}}}},
	}
	for _, tc := range []struct {
		name     string
		blocking []bool
	}{
		{"no findings", nil},
		{"dependency advice", []bool{false}},
		{"blocking finding", []bool{true}},
		{"mixed findings", []bool{false, true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			analysis := report.Analysis{}
			for _, blocking := range tc.blocking {
				finding := diagnostic
				finding.NonBlocking = !blocking
				analysis.Diagnostics = append(analysis.Diagnostics, results.PublishedDiagnostic{Diagnostic: finding})
			}
			result := exitcode.AnalysisResult(analysis, false)
			data, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			var value map[string]any
			if err := json.Unmarshal(data, &value); err != nil {
				t.Fatal(err)
			}
			if err := schema.Validate(value); err != nil {
				t.Fatalf("native result rejected: %v\n%s", err, data)
			}
			if result.ExitCode == 0 {
				value["exit_code"] = 1
			} else {
				value["exit_code"] = 0
			}
			if err := schema.Validate(value); err == nil {
				t.Fatalf("schema accepted contradictory result: %v", value)
			}
		})
	}
	for _, code := range []int{0, 1, 2, 3, 99} {
		result := exitcode.NewCheckResult(code)
		analysis, err := checking.Analyze(t.Context(), checking.Options{}, []workspace.InputFile{{Path: "ci.yml", Content: []byte(`on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: echo ok
permissions: {}
`)}})
		if err != nil {
			t.Fatal(err)
		}
		result.Documents = analysis.Documents
		if code == 1 || code == 3 {
			result.Diagnostics = []results.Diagnostic{diagnostic}
		}
		if code < 2 {
			count := 1
			result.FileCount = &count
		} else {
			result.Error = "could not complete"
		}
		var rendered bytes.Buffer
		if err := output.WriteJSON(&rendered, result, false); err != nil {
			t.Fatal(err)
		}
		var value map[string]any
		if err := json.Unmarshal(rendered.Bytes(), &value); err != nil {
			t.Fatal(err)
		}
		value["future"] = map[string]any{"jobs": []string{"test"}}
		if err := schema.Validate(value); err != nil {
			t.Fatalf("exit %d: %v\n%s", code, err, &rendered)
		}
		value["completed"] = !result.Completed
		if err := schema.Validate(value); err == nil {
			t.Fatalf("exit %d: accepted contradictory completion status", code)
		}
	}
	data, err = os.ReadFile("schemas/results/v1.diagnostic.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	if err := compiler.AddResource("https://example.com/results.schema.json", document); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile("schemas/results/v1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	if err := compiler.AddResource("https://example.com/v1.schema.json", document); err != nil {
		t.Fatal(err)
	}
	lineSchema, err := compiler.Compile("https://example.com/results.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	result := exitcode.NewCheckResult(1)
	result.Diagnostics = []results.Diagnostic{diagnostic, diagnostic}
	var lines bytes.Buffer
	if err := output.WriteJSON(&lines, result, true); err != nil {
		t.Fatal(err)
	}
	for line := range strings.SplitSeq(strings.TrimSpace(lines.String()), "\n") {
		var value any
		if err := json.Unmarshal([]byte(line), &value); err != nil {
			t.Fatal(err)
		}
		if err := lineSchema.Validate(value); err != nil {
			t.Fatal(err)
		}
		var record struct {
			SchemaVersion int `json:"schema_version"`
			results.Diagnostic
		}
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatal(err)
		}
		if record.SchemaVersion != 1 || record.End.Line != 3 || len(record.Fixes) != 1 || record.Code != "SC2086" {
			t.Fatalf("JSONL lost canonical metadata: %s", line)
		}
	}
}
