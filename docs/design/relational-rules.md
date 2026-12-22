# Relational rules experiment

Issue #351 asks whether rules can query exported workflow facts as relations. The experiment in `internal/development/experiments/relational-rules` exports one bound workflow document into typed relations and reimplements two built-in rules as queries over them. A test compares the query findings with the built-in rules' findings.

## Relations

`ExportWorkflowRelations` reads a `workflows.BoundDocument` and returns `WorkflowRelations`, which holds six relations:

| Relation               | One row per                                      | Source                                       |
| ---------------------- | ------------------------------------------------ | -------------------------------------------- |
| `JobDeclarations`      | job                                              | `BoundWorkflow.Jobs`                         |
| `JobNeedsEdges`        | entry in a job's `needs`                         | `Job.Needs`                                  |
| `StepDeclarations`     | step with an `id`, including steps in `parallel` | `BoundJob.AllSteps`                          |
| `ActionAndWorkflowUse` | static `uses` value of a step or job             | `BoundDocument.Declarations`                 |
| `EnvironmentEntries`   | key in an `env` mapping                          | `BoundDocument.Declarations`                 |
| `PermissionGrants`     | `permissions` scope at workflow or job level     | `Workflow.Permissions` and `Job.Permissions` |

Each identifier row records its text, whether the key was present, whether the text contains an expression, its source position and the `sourcetext.Reference` of its declaring node. `EnvironmentEntries` records whether the declaring mapping is complete. A query must read that flag before it treats a missing name as absent.

## Queries

The experiment implements two of the three checks that the issue lists:

- `QueryIdentifierRuleFindings` reimplements the `id` rule. It reports duplicate step IDs within a job and the rule's naming checks.
- `QueryJobNeedsRuleFindings` reimplements the `job-needs` rule. It reports repeated `needs` entries, duplicate job IDs, missing jobs and one dependency cycle.

The cycle query computes the transitive closure of the `needs` edges with semi-naive iteration. A job is cyclic when it reaches itself. The query takes the cyclic job with the earliest source position and finds the shortest path back to it inside its strongly connected component. The finding carries that path as `Cycle` evidence.

The experiment skips the third check, untrusted input through two composite calls. That check needs invocation occurrences and value-flow edges, and this snapshot exports declarations only.

The queries use plain Go loops and maps. The issue suggests Soufflé. The experiment adds no dependency, and Soufflé remains unevaluated.

## Agreement

`TestRelationalQueriesAgreeWithNativeRulesOnCorpus` parses every YAML file under `internal/development/tests/integration/workflow/testdata` and `.github/workflows`. It runs the `id` and `job-needs` rule visitors and the two queries on the same bound document, and compares rule name, position and message.

| Measure                        | Value |
| ------------------------------ | ----- |
| Workflows parsed               | 430   |
| Workflows with findings        | 7     |
| Native findings                | 16    |
| Query findings                 | 16    |
| Findings with identical output | 16    |

The corpus contains three workflows with a cycle. Each has exactly one cycle, and in each the two strategies choose the same path. `TestRelationalCycleEvidenceDivergesFromDepthFirstSearch` records two inputs where the reports differ:

| Input                                                         | `job-needs` reports        | Query reports       |
| ------------------------------------------------------------- | -------------------------- | ------------------- |
| Jobs `z`, `y` form one cycle, then jobs `a`, `b` form another | `"a" -> "b" -> "a"`        | `"z" -> "y" -> "z"` |
| `a` needs `b` and `c`, `b` needs `c`, `c` needs `a`           | `"a" -> "b" -> "c" -> "a"` | `"a" -> "c" -> "a"` |

`job-needs` reports the first cycle that its depth-first search meets when it visits job IDs in alphabetical order. The query reports the shortest cycle through the earliest job in the file. Both report one finding. The experiment keeps both behaviors and records the difference.

## Cost

`go test -run '^$' -bench . -benchmem -count=5 ./internal/development/experiments/relational-rules/` measured the corpus on an AMD Ryzen 9 3900X. About 25 other builds shared the machine, and latency varied by up to a factor of two between runs. The export median exceeds the median of export plus queries, which shows that noise. Allocation counts stayed constant across runs.

| Benchmark                                     | Median latency | Bytes allocated | Allocations |
| --------------------------------------------- | -------------- | --------------- | ----------- |
| `BenchmarkNativeRulesOnCorpus`                | 2.0 ms         | 412 KB          | 5,694       |
| `BenchmarkDeclarationProjectionOnCorpus`      | 8.0 ms         | 4.16 MB         | 30,855      |
| `BenchmarkRelationalExportOnCorpus`           | 13.8 ms        | 4.80 MB         | 35,320      |
| `BenchmarkRelationalExportAndQueriesOnCorpus` | 11.8 ms        | 5.07 MB         | 37,214      |

Each benchmark processes the 430 parsed workflows once per iteration. The native and query benchmarks both format their findings as strings.

- The two queries alone allocate 264 KB in 1,894 allocations. The native rules allocate 412 KB in 5,694 allocations, including their visitor adapters.
- `BoundDocument.Declarations` accounts for 87% of the export's bytes. It resolves `env`, `with` and `matrix` mappings, and the two queries read none of them. An exporter that builds only the job, `needs` and step relations would allocate about 640 KB.

## Code volume

| Implementation                                   | Lines |
| ------------------------------------------------ | ----- |
| `id.go` and `identifier/check.go`                | 109   |
| `job-needs.go` and `jobneeds/check.go`           | 162   |
| `relations.go` (exporter, all six relations)     | 160   |
| `queries.go` (both queries and the cycle search) | 235   |

The native rules already separate extraction from checking. `id.go` and `job-needs.go` copy the bound workflow into plain structs, and `identifier.Check` and `jobneeds.Check` are pure functions over those structs. The exporter generalizes that adapter step into shared relations. The identifier query has about the same size as `identifier.Check`. The `needs` query is longer than `jobneeds.Check`. It still needs a procedural search to produce the cycle path, and the closure adds a second pass over the edges.

## Result

For these two rules, the relational form keeps all existing machinery and adds an exporter. The rules hold no propagation state. Each rule reads one document, and the existing adapters already give each check a flat input. The shared export costs more than both rules together when it reuses `Declarations`.

The relational form adds two capabilities:

- The cycle finding carries the cycle members and their positions as structured evidence.
- The cycle choice depends on source order and graph structure only. The native choice depends on the alphabetical order of job IDs.

The issue expects a gain for rules that follow values through composite invocations. Native rules keep propagation state for those. This experiment covers none of those rules.

## Open questions

- Which shared relation should model invocation occurrences, so that one composite action can have several call sites with different bindings?
- Should `job-needs` report the shortest cycle through the earliest job, or keep its depth-first choice?
- Should the exporter build the `env`, `with` and `matrix` relations lazily, so that rules that skip them do not pay for them?
- Does a Soufflé prototype of the cycle query produce the path through its provenance feature, without a Go search?
- Which completeness record should a negative query read before it treats a missing row as proof of absence?
