# Action data provider evaluation

Issue #336 asks whether [actup](https://github.com/kjanat/actup) can supply action data to actionlint and its language server. This note compares actup commit ecc25e4133522ff8418042b4d94635dd968e4865 with actionlint's provider interfaces. `plugins/examples/external-linters/actup` holds a prototype.

## What actionlint reads today

`actions.Provider` in `internal/input/references/actions/actions.go` supplies remote action metadata:

```go
type Provider interface {
	Lookup(context.Context, Reference) (Manifest, error)
}
```

`Lookup` returns a `Manifest` that holds the raw `action.yml` or `action.yaml` bytes and the commit they came from. `NewManifestFile` rejects a selection without a commit. Transport failures return an unavailable `Manifest` with a reason, and cancellation returns an error.

`checking.Options.RemoteActions` carries the provider. `assembly.ConnectGitHub` sets it to `*github.GitHub`, the only production implementation. `checkInvocation.checkingOptions` in `internal/cli/check_options.go` calls `ConnectGitHub` for `actionlint check` and for `actionlint lsp`, and both commands read the same provider.

WebAssembly plugins cannot supply manifests. The analyzer world receives call outcomes. The resolver world in `plugins/protocol/wit/resolver-world.wit` and `--resolve-with` map a reference to a commit and tree, and the GitHub provider still fetches the manifest bytes.

`--offline` sets the GitHub provider's mode to `offline`. The configuration has `network.metadata-mirrors` for alternative metadata sources.

## What actup provides

actup 0.1.0 is a Rust workspace with a CLI, a language server (`actup-lsp`), an MCP server and a WebAssembly build.

| Data                                                | actup interface                                                                        | actionlint today                                                |
| --------------------------------------------------- | -------------------------------------------------------------------------------------- | --------------------------------------------------------------- |
| Available versions of an action repository          | `Provider::get_versions`                                                               | Lists Git refs to resolve one reference                         |
| Outdated, major and floating reference status       | `actup check --format json` and `--format sarif`                                       | None                                                            |
| Repository archived or disabled                     | `Provider::get_repo_state`                                                             | None                                                            |
| Rewriting references to newer versions or SHA pins  | `actup update`, `actup pin`, `actup pin --unpin`                                       | The `pinned-actions` example plugin reports unpinned references |
| Parsed `action.yml` with inputs, outputs and `runs` | `Provider::get_action_yml`, MCP tool `actionGetActionYml`, WebAssembly `ActupProvider` | `actions.Provider.Lookup` and `internal/model/actionmeta`       |
| Per-input deprecation message                       | `ActionInput::deprecation_message`                                                     | Reads `deprecationMessage` from the manifest                    |
| GitLab and Gitea hosts                              | `provider-gitlab`, `provider-gitea`                                                    | GitHub and GitHub Enterprise Server                             |

actup adds version and maintenance data: the latest version, whether a reference is outdated or floating, and whether the repository is archived. actionlint already reads action metadata from the manifest at the resolved commit.

## Manifest seam

A second `actions.Provider` implementation that calls actup would replace the GitHub manifest fetch. Three facts block it:

- `Manifest` needs the commit of the manifest bytes. `actionGetActionYml` returns the owner, repository, reference and parsed `action.yml`, and omits the commit. A provider would resolve the commit in a second call, and the reference can move between the calls.
- The `actup` CLI prints version findings only. Action metadata is available through the Rust trait, the MCP server and the WebAssembly build. None of them has a documented, versioned JSON contract.
- actionlint's GitHub provider already fetches the same manifest from the same host, with the offline mode, cache and mirror settings above.

## Findings seam

actionlint's document providers run an external program on each captured workflow or action and turn its output into findings. `actup check --format sarif` reports outdated references as SARIF 2.1.0. Both sides already have this interface.

The prototype in `plugins/examples/external-linters/actup/actionlint.plugin.ts` follows the Poutine provider:

1. `withCapturedFile` writes the captured source to `.github/workflows/captured.yml` or `action.yml` in a temporary directory.
2. The provider runs `actup check --format sarif <file>` in that directory and accepts exit status 0 or 3.
3. `parseSarif` maps the results with an exact URI match on the staged file.

The rule `actup` has maturity `nursery`. A user loads it with `--plugin`. actionlint runs it when `--experimental`, `ACTIONLINT_EXPERIMENTAL` or `lint.experimental` enables nursery rules. The provider passes `GITHUB_TOKEN`, `XDG_CACHE_HOME` and `LOCALAPPDATA` to actup for API access and its version cache.

Two tests in `plugins/examples/external-linters/tests/parsers.test.ts` use the recorded output `testdata/actup-0.1.0.sarif.json` of `actup check --no-cache --format sarif` on `testdata/actup-workflow.yml`:

- The parser test checks rule codes, severities and ranges, and rejects results for a different file.
- The provider test puts a stub `actup` on `PATH`. The stub checks its arguments and the staged file, prints the recording and exits with status 3.

`actionlint check --experimental --json --plugin plugins/examples/external-linters/actup/actionlint-provider.json` on the same workflow, with actup 0.1.0 installed, reported `actup/error` on line 6 and `actup/outdated` on line 8. Without `--experimental`, it reported no `actup` findings.

## Language server

`actionlint lsp` builds its `checking.Options` with the same `checkingOptions` call as `actionlint check`, and it loads the same plugin selection. The language server reads the selection at startup. `report.Analysis.Inputs` lists the files that an analysis read, and `internal/lsp/report.go` reads it. Directories, the repository `HEAD` and pack files stay in that list. The prototype runs actup on a temporary copy, and actup's version cache stays outside `Inputs`. An editor sees new actup results on the next analysis of the document.

`actup-lsp` offers hover with action metadata, completion of versions after `@` and code actions that update references. Running both language servers on one workflow gives two hover and completion sources for each `uses` line.

## Risks

- actup has no release tag. Its `commitish` dependency comes from a Git URL, which blocks a crates.io release.
- The recorded run reports `actions/checkout@v3` as `actup/error`, whose SARIF rule description names network, authentication and rate limit errors. The message describes a tag that diverges from a release. actup exits with status 3 for that run.
- actup reads its own configuration. The prototype stages one file in a temporary directory, and actup sees no repository configuration.
- Each document runs a separate actup process with its own network client and rate limits beside actionlint's GitHub client.
- actup's `--offline` reads its version cache only. actionlint's `--offline` would need to forward that setting to keep both clients offline.
- actup's LSP completion uses a hard-coded list of popular actions, which issue #336 asks actionlint to avoid.

## Recommendation

Keep `*github.GitHub` as the manifest provider. Use actup for version and maintenance findings through the document provider. Publish the provider after actup publishes a release and documents its SARIF rule IDs.

## Open questions

- Should actup add the commit to `actionGetActionYml` and to a CLI JSON output, so that it can fill `actions.Provider`?
- Should the provider pass the repository's actup configuration, or a path to it, to the staged run?
- Should actionlint forward `--offline` to actup as `actup --offline`?
- Which actup release and SARIF rule set would the provider pin?
- Should the editor integration run `actup-lsp` beside `actionlint lsp`, or should one server serve both?
