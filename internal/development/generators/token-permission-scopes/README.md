# token-permission-scopes generator

`run generate:permission-scopes` reads the pinned workflow schema and regenerates [`scopes.gen.go`](../../../model/workflows/permissions/scopes.gen.go). The `permissions` rule reads its scope names and access levels from that file.

```sh
go run ./internal/development/generators/token-permission-scopes ./internal/model/workflows/permissions/scopes.gen.go
go test ./internal/development/generators/token-permission-scopes
```

## Source

The generator reads [`workflow-v1.0.json`](../event-triggers/sources/workflow-v1.0.json) from the [`actions/languageservices`](https://github.com/actions/languageservices) workflow parser. The `event-triggers` generator reads the same file. [`manifest.json`](../event-triggers/sources/manifest.json) records its upstream URL and SHA-256 digest. The schema is MIT licensed. Its licence is in [`LICENSE.languageservices`](../event-triggers/sources/LICENSE.languageservices).

The generator follows `permissions` to `permissions-mapping`. Each property of `permissions-mapping` names a scope. The scope's type resolves through `one-of` lists to `read`, `write` and `none` string constants. The generator keeps the schema's level order and sorts scopes by name.

## Source evaluation

| Source                                                                                                                                                              | Format                                                                                  | Scopes on 2026-12-04                                        | Use      |
| ------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------- | ----------------------------------------------------------- | -------- |
| [`actions/languageservices` `workflow-parser/src/workflow-v1.0.json`](https://github.com/actions/languageservices/blob/main/workflow-parser/src/workflow-v1.0.json) | JSON with one level definition per scope                                                | 20, with `copilot-requests`, `drives` and `code-quality`    | Source   |
| [`actions/runner` `src/Sdk/WorkflowParser/workflow-v1.0.json`](https://github.com/actions/runner/blob/main/src/Sdk/WorkflowParser/workflow-v1.0.json)               | The same JSON format                                                                    | 17, without `code-quality`, `copilot-requests` and `drives` | Rejected |
| [GitHub docs `github-token-available-permissions.md`](https://github.com/github/docs/blob/main/data/reusables/actions/github-token-available-permissions.md)        | YAML example with one `read\|write\|none` value per scope, wrapped in Liquid conditions | 17, without `drives`, `models` and `repository-projects`    | Rejected |

On 2026-12-04 the `permissions-mapping` definition at the pinned commit matched `actions/languageservices` `main`. The docs file listed the same levels as the schema for each of its 17 scopes. The docs render that file under [Defining access for the `GITHUB_TOKEN` scopes](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#defining-access-for-the-github_token-scopes).

## Update the pinned schema

1. Download `workflow-parser/src/workflow-v1.0.json` from an `actions/languageservices` commit into `internal/development/generators/event-triggers/sources/`.
2. Set the commit URL and the new SHA-256 digest for `workflow-v1.0.json` in `manifest.json`.
3. Run `run -s generate:events generate:permission-scopes`.
4. Review every added scope, removed scope and changed level in `scopes.gen.go`. Compare each change with the [`GITHUB_TOKEN` permission documentation](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#permissions).
5. Update the scope lists in `internal/development/tests/integration/workflow/testdata/err/invalid_permissions.out` and `docs/checks.md`. Run `run lint-docs`.
6. Run `go test ./internal/development/generators/... ./internal/model/workflows/permissions ./internal/checking/rules/correctness`.

The weekly `Upkeep` workflow and `autofix.ci` run `generate:permission-scopes`. Both regenerate from the pinned copy. Only step 1 contacts GitHub.

## Fallback

Generation reads only the pinned files. An unavailable upstream repository delays the next pin update. The committed `scopes.gen.go` stays in effect.

The generator stops with an error and leaves `scopes.gen.go` unchanged in these cases:

- The schema digest differs from `manifest.json`.
- `permissions` stops listing `permissions-mapping`, or `permissions-mapping` has no properties.
- A scope refers to a missing definition, or a definition has neither a string constant nor a `one-of` list.
- `permissions-mapping`, a scope property or a level definition has a member outside the set the generator reads, such as `loose-key-type`. Errors name the first failing scope in sorted order.
- A level constant is outside `read`, `write` and `none`.
- A level definition lists a level twice or refers to itself.

`TestGeneratedPermissionScopesFileMatchesGeneratorOutput` runs in CI and fails with the same error. To recover, adapt the generator to the new schema format and keep the committed table until the generator produces a reviewed replacement.

## Known gaps

The schema describes GitHub.com. GitHub Enterprise Server versions can lack some scopes, and actionlint accepts every scope in the table. A scope that GitHub adds before `actions/languageservices` adds it to the schema stays unknown to actionlint until the pin moves to that schema. The `permissions` rule checks the `read-all` and `write-all` shorthands separately.
