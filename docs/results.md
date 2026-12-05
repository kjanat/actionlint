# Analysis results

CLI `check --json`, Action `format: json` and the Action `result-file` use the same [versioned schema](../schemas/results/v1.schema.json). JSONL (`jsonl` in the CLI, `json-lines` in the Action) emits the same diagnostic objects, each with `schema_version: 1`.

```json
{
  "schema_version": 1,
  "status": "success",
  "completed": true,
  "exit_code": 0,
  "file_count": 1,
  "diagnostics": [],
  "configurations": [],
  "hints": []
}
```

| Status            | Completed | Exit code | Meaning                      |
| ----------------- | --------- | --------- | ---------------------------- |
| `success`         | `true`    | 0         | No finding requires failure  |
| `problems-found`  | `true`    | 1         | A finding requires failure   |
| `invalid-options` | `false`   | 2         | Rejected arguments or inputs |
| `failure`         | `false`   | 3         | Could not complete the check |

An empty `diagnostics` list on a failed run says nothing about the inputs. `error` explains the failure. `file_count` is `null` when the count is unknown. The Action includes a `sarif` report only when `format: sarif` or `sarif: true` requests it. `action_metadata` records [remote action metadata](remote-actions.md#coverage-and-enforcement) coverage. A confirmed Dockerfile-only action has `state: "unavailable"`, `reason: "not-found"`, and the optional `dockerfile_only: true` field. The pinned selection identifies the directory that lacks a YAML manifest.

Diagnostics contain `rule`, `message`, `path`, `start` and `end`. Each entry in `fixes` is an alternative whose edits apply together. The CLI skips fixes that edit remote files. Findings with `non_blocking: true` leave the exit code unchanged. Positions count Unicode code points from one, and ends are exclusive.

JSONL contains findings only. Use the exit code or the Action `result-file` to detect failure. With Action `fail-on-error: false`, a step with findings passes, and the result still records the analysis exit code.

## Document outlines

The optional `documents` array outlines the parsed workflows and action manifests:

```json
{
  "documents": [
    {
      "kind": "workflow",
      "path": ".github/workflows/test.yml",
      "name": "Test",
      "parse_status": "complete",
      "triggers": [
        "push"
      ],
      "jobs": [
        {
          "id": "build",
          "start": {
            "line": 5,
            "column": 3
          },
          "needs": [],
          "steps": [
            {
              "kind": "uses",
              "uses": "actions/checkout@v6"
            },
            {
              "kind": "run",
              "name": "Test"
            }
          ]
        }
      ]
    }
  ]
}
```

`parse_status` is `complete`, `partial` when the parser recovered a tree despite errors, or `failed`. A `complete` outline can still describe invalid input. Positions follow the diagnostic convention and are omitted when unknown.

Known step kinds are `run`, `uses`, `wait`, `cancel`, `parallel` and `unknown`. Consumers must tolerate new kinds. A `uses` string can carry a structured `reference` of kind repository, workspace, self-repository, container, builtin or unknown. A job's `./` workflow call is a self-repository reference, like `$/`. Outlines omit script bodies and do not expand composite steps into callers.

Each document, job and step carries a `diagnostic_count`. A document counts the diagnostics whose `path` is the document's path. A job or step counts the diagnostics whose `reference.address` names it or one of its children. Addresses have the form `jobs["<id>"]`, `jobs["<id>"].steps[<index>]`, `runs.steps[<index>]` for a composite action step, and `.parallel[<index>]` after a parallel step. Job IDs in addresses are lowercase. A finding with the address `$` counts only in its document. A finding in a composite action counts in the action's document. The `invocations` list connects that action to the steps that call it.

## Analyzer coverage

`providers` lists the plugins and external tools selected for the analysis. `rules` lists every rule that ran:

```json
{
  "providers": [
    {
      "kind": "plugin",
      "name": "github.com/kjanat/actionlint-plugin-shellcheck",
      "version": "v0.3.1",
      "digest": "6c5ec0746a001b468283442ee7ddcacf5fa31bafc0ebe91ed2b4c9f05e71af31"
    },
    {
      "kind": "tool",
      "name": "ruff",
      "inactive": "disabled by --no-tool or disable-tools"
    },
    {
      "kind": "tool",
      "name": "shellcheck"
    }
  ],
  "rules": [
    {
      "rule": "missing-permissions",
      "collected": 2,
      "completed": 1
    },
    {
      "rule": "shellcheck",
      "collected": 1,
      "completed": 2
    }
  ]
}
```

An idle provider carries its reason in `inactive`. A tool that finishes no document is idle with `completed no check`. When a provider's checks stop early, `incomplete` lists why, including the error of a tool that failed. `incomplete_checks` records that error under the tool's rule. `digest` is the SHA-256 digest of a plugin artifact, and `on_demand: true` marks a plugin that loads only when a script needs it. When projects configure a provider differently, the provider appears once per state.

`collected` counts a rule's findings before inline suppressions, rule levels and ignore settings apply. `completed` counts the analyzed documents on which the rule finished. `added_during_suppression_evaluation` counts the `inline-suppression`, `forbidden-suppression` and `unused-suppression` findings from suppression evaluation. A rule that runs only during suppression evaluation has no `completed` count. In the example, `missing-permissions` checks the workflow and `shellcheck` checks the workflow and its local composite action. Both lists are sorted. A result omits an empty list.

## Entry files

`files` lists the workflows and action manifests that actionlint selected, sorted by path:

```json
{
  "files": [
    {
      "path": ".github/actions/setup/action.yml",
      "analysis": "complete",
      "configuration": [
        "/work/repo/.github/actionlint.yaml"
      ]
    },
    {
      "path": ".github/workflows/broken.yml",
      "analysis": "incomplete",
      "configuration": [
        "/work/repo/.github/actionlint.yaml"
      ]
    }
  ]
}
```

| `analysis`   | Meaning                                                                                    |
| ------------ | ------------------------------------------------------------------------------------------ |
| `complete`   | Every check on the file and on the actions it calls finished                               |
| `incomplete` | A check could not finish. `incomplete_checks` names the source, rule and reason            |
| `failed`     | The file's analysis stopped with an error, or actionlint withheld its results. See `error` |

`configuration` lists the configuration files that applied to the file, bases first. Each entry is an absolute path or an HTTPS address, in the same form as `configurations[].file`. A file checked with the default settings has no `configuration`.

## Action invocations

`invocations` lists the action calls that actionlint followed while it analyzed each entry file:

```json
{
  "invocations": [
    {
      "entry": ".github/workflows/ci.yml",
      "id": "7a059b0163502d6809b308dc97fa2bceb7cd18e508b8b2c021c46b91bde02e8a",
      "site": {
        "path": ".github/workflows/ci.yml",
        "address": "jobs[\"build\"].steps[0]",
        "start": {
          "line": 11,
          "column": 9
        }
      },
      "uses": "./.github/actions/setup",
      "outcome": "expanded",
      "target": {
        "path": ".github/actions/setup/action.yml",
        "address": "$"
      }
    },
    {
      "entry": ".github/workflows/ci.yml",
      "id": "39d15cb75ba7f00db07f1d9e5aca0358ed9d0066cb8955445dc82fe2762ab808",
      "parent": "7a059b0163502d6809b308dc97fa2bceb7cd18e508b8b2c021c46b91bde02e8a",
      "site": {
        "path": ".github/actions/setup/action.yml",
        "address": "runs.steps[1]",
        "start": {
          "line": 8,
          "column": 7
        }
      },
      "uses": "./.github/actions/inner",
      "outcome": "expanded",
      "target": {
        "path": ".github/actions/inner/action.yml",
        "address": "$"
      }
    }
  ]
}
```

`site` is the step that calls the action. `target` is the action manifest that an expanded call analyzed. A call from a composite action names the calling invocation in `parent`, so a consumer can rebuild the chain of nested composite calls. An `incomplete_checks[].invocation.id` that names a call matches the call's `id`. Known outcomes are `expanded`, `opaque`, `unavailable`, `unresolved`, `dynamic`, `cycle`, `depth-limit` and `interrupted`. The `opaque`, `unavailable`, `unresolved`, `dynamic` and `interrupted` outcomes carry a `reason`. Consumers must tolerate new outcomes. Calls appear in traversal order, grouped by entry.

## Run steps

`run_steps` lists the run steps whose shell and working directory the analysis resolved:

```json
{
  "run_steps": [
    {
      "entry": ".github/workflows/ci.yml",
      "step": {
        "path": ".github/workflows/ci.yml",
        "address": "jobs[\"build\"].steps[1]",
        "start": {
          "line": 12,
          "column": 9
        }
      },
      "shell": "bash",
      "working_directory": "app"
    },
    {
      "entry": ".github/workflows/ci.yml",
      "step": {
        "path": ".github/workflows/ci.yml",
        "address": "jobs[\"plain\"].steps[0]",
        "start": {
          "line": 18,
          "column": 9
        }
      },
      "shell": "bash",
      "implicit_shell": true,
      "working_directory": "."
    }
  ]
}
```

The step's own `shell` wins over job and workflow `defaults.run.shell`. `implicit_shell: true` marks the runner's default shell. An expression that selects the shell leaves `shell` out. `working_directory` is relative to the repository root. actionlint leaves it out when the directory is unknown or missing from the checkout. A composite action step appears once for each invocation that runs it, with that invocation's `id` in `invocation`. Run steps appear only when a selected rule or tool needs the shell or working directory.

## TypeScript and compatibility

```typescript
import type { CheckResult } from '@kjanat/actionlint/result';

function describe(result: CheckResult): string {
  if (!result.completed) return result.error ?? result.status;
  return `${result.diagnostics.length} findings`;
}
```

The npm package ships the types and the schema for its binary version. Import the schema as `@kjanat/actionlint/result.schema.json`. Consumers must ignore unknown properties. Version 1 can gain optional fields, rule IDs, analyzer codes and severities. Removing or changing a field requires a new `schema_version`.

## Migration

Read findings from `result.diagnostics`. `kind` becomes `rule`, `filepath` becomes `path`, `line`/`column` becomes `start`, and `end_column` becomes `end.column`. Add one to an old inclusive end column.

Go templates such as `-format '{{json .}}'` produce custom output outside this API.
