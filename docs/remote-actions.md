# Remote action metadata

actionlint downloads remote action manifests to check their inputs, outputs, runtime and composite steps. Online checking is the default. `--offline` uses cached metadata and blocks every network request, including plugin and configuration downloads.

```console
actionlint check --online .github/workflows/build.yml
actionlint check --offline .github/workflows/build.yml
```

actionlint checks remote composite steps in the calling job's context and follows nested remote composites. For example, a composite that contains a Docker action produces a `container-runner` error in a Windows job. Diagnostics link to the manifest at the resolved commit.

A `./` reference inside a remote composite resolves against the caller's checkout, as on the runner. `$/` resolves against the remote action's repository at the same commit. actionlint does not download script files that a remote action references.

Each workflow or action allows 10 nested calls and 10,000 call occurrences. Acquisition stops with an error after 10,000 distinct remote references.

Online mode sends `GH_TOKEN`, or `GITHUB_TOKEN` when `GH_TOKEN` is unset. Without either it makes unauthenticated requests.

Online mode pins each named ref to one selected revision per repository and resolver request kind for the analysis. On Git protocol v2, actionlint requests the candidate names for each ref. Lookups that reach the same repository during discovery share a listing. The resolver fetches the objects it still needs in a batch over the same Git session. These reads use no GitHub REST API quota.

When a caller supplies a repository ID, actionlint verifies it through the GitHub REST API before accepting the session. A legacy Git server can list a tag without identifying its target as a commit or tree. In that case actionlint checks the target through the REST API. If a required listing fails with a transient server or connection error, actionlint retries it once. A named ref remains unavailable if discovery fails.

Online mode fetches `action.yml`, or `action.yaml` after a `404`, from `raw.githubusercontent.com` at the selected commit. A cached full SHA-1 reference makes no request. Before accepting a 64-digit hexadecimal reference as an object ID, actionlint reads the repository's advertised object format. On a SHA-1 repository it resolves that value as a ref name. If both raw filenames return 404 for a full SHA-1 or SHA-256 object ID, actionlint reads that object from `github.com` over the Git protocol. An annotated tag goes to the resolver, if one is configured. For a commit, actionlint reads the trees down to the action directory. A directory with a regular `Dockerfile` or `dockerfile` and neither manifest is Dockerfile-only. actionlint then reads the repository ID from the GitHub REST API, reads the commit over Git again and reads the repository ID once more. When the resolver already returned the repository ID, actionlint skips the first REST read and the second Git read. If the raw host fails, actionlint tries jsDelivr for public repositories and then the GitHub REST API. The REST API fallback never confirms a Dockerfile-only directory. `--network-stats` lists the requests by host and kind.

actionlint refuses redirects. It limits each manifest to 1 MiB, each reference list to 16 MiB, each HTTP request to 15 seconds and each lookup to 30 seconds.

## Metadata mirrors

actionlint uses jsDelivr only after the analysis shows that a repository is public. jsDelivr never receives a token.

```toml
[network.metadata-mirrors]
services                   = ["jsdelivr"]
allow-unknown-repositories = false
```

`allow-unknown-repositories = true` also sends repositories of unknown visibility to jsDelivr. jsDelivr then sees the owner, repository name, commit hash and file path, which can belong to a private repository. `services = []` disables mirrors. [Shared network policies](config.md#shared-defaults-and-restrictions) can exclude repositories or prohibit jsDelivr.

## Cache and offline checks

The cache lives in `actionlint/action-metadata/v2` under the user cache directory. Run `actionlint cache warm .github/workflows` before you disconnect. The command also caches remote configuration and plugins for those workflows. Verified Dockerfile-only directories use a separate evidence record. Older binaries see a YAML cache miss for those directories in a fresh cache.

Preview builds of this change stored Dockerfile evidence in the shared YAML cache slot. A current `cache warm` publishes separate evidence and leaves the shared slot alone so a concurrent writer can publish YAML safely.

Before rolling back to a binary that predates Dockerfile-only evidence, stop every actionlint process or CI job that uses the cache. Use `actionlint cache dir` to locate the active cache directory. Move its `action-metadata/v2` directory to an unused sibling name such as `v2-preview-backup` and keep it for recovery. Start the older binary with a fresh `v2` directory and warm the cache online if you need offline access. Restore the backup only with a compatible binary and while all writers are stopped.

## Reference resolution

The GitHub resolver reads the repository's object format (SHA-1 or SHA-256) from git-remote-refs. For actions, it tries literal qualified refs, the `refs/` prefix, tags, then branches. For workflows, it tries tags followed by branches and rejects qualified refs.

By default, the resolver warns when matching refs resolve to different commits or trees. Set `github.Options.ReferenceCollisionPolicy` in Go to disable warnings or report all matching refs. The selection order is the same in each mode.

To replace the default resolver, load a component that implements `kjanat:actionlint-resolver/reference-resolver@0.1.0` with `--plugin` or a config plugin declaration. actionlint accepts one resolver per analysis. The plugin reads repository data through `repository-objects@0.1.0`, limited to the repository it resolves.

`--resolve-with EXECUTABLE` selects a native resolver that exchanges version-1 JSON over stdin and stdout. `--resolver-arg VALUE` passes a literal argument.

## Reusable workflows

`--online` and `--offline` also control remote reusable workflows. The `workflow-call` rule checks required and unknown inputs and secrets, compares the caller's token permissions with the callee's job permissions, and types the declared outputs. actionlint checks only the directly referenced workflow and does not follow its calls.

## Coverage and enforcement

Version-1 JSON results list each distinct static remote reference that an active check requested in `action_metadata`:

- `available` means actionlint parsed the manifest and its structural checks passed.
- `unavailable` gives a reason and supplies no YAML metadata. When actionlint verifies a Dockerfile and the absence of both manifest filenames, it reports `reason: "not-found"`, `dockerfile_only: true`, and the pinned repository selection.
- `invalid` includes the manifest's parse or schema diagnostics. actionlint also reports them at the calling `uses`.

The list excludes local actions, Docker references, dynamic references, reusable workflows and transitive dependencies. An omitted `outputs` declaration leaves output names unknown.

Enable `missing-action-metadata` to report lookup failures and confirmed Dockerfile-only actions that lack a YAML manifest. The recommended preset leaves it off. Offline cache misses and disabled lookups never produce findings.

```yaml
lint:
  rules:
    conventions:
      missing-action-metadata: on
```
