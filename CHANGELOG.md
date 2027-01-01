<a id="unreleased"></a>

# Unreleased

*See the [v2 release and migration notes](docs/releases/v2.0.0.md) before upgrading.*

- Add the rule `unset-context-property`. It warns about properties of the `github`, `job` and `env` contexts that are empty in the field that reads them, or that hold the value of another step. Examples are `github.action_path` in the outputs of a composite action, `github.job` in `concurrency` and `github.action_ref` in `run`. See [Context properties without a value](docs/checks.md#check-unset-context-property). (kjanat/actionlint#801)

- Warn about a repeated event, activity type, filter pattern or cron schedule under `on`. `actionlint fix` deletes the repeated entry. A repeated cron schedule needs `--include-suggested`. (kjanat/actionlint#800)

- Apply the `exclude` option of `unpinned-reference`. The rule ignored the list in configuration files and reported excluded actions. (kjanat/actionlint#732)

- Read Git references and objects from `github.com` over the Git protocol with [git-remote-refs](https://github.com/kjanat/git-remote-refs). A tag that points to a commit outside every branch, such as `actions/setup-go@v7`, cost at least four GitHub REST API requests before and costs none now. An unauthenticated run keeps its 60 REST requests an hour for other reads. When `github.com` serves no reference list, a named ref is unavailable and a full commit SHA still falls back to the REST API. actionlint confirms an action directory with only a `Dockerfile` by reading its Git trees. The confirmation cost three REST API requests plus one per directory level before. It now costs two REST API requests for the repository ID, or one when the resolver returned that ID. The REST API fallback no longer confirms such a directory. (kjanat/actionlint#709)

- Retry a required Git reference listing or a GitHub REST API read once after HTTP 500, 502, 503 or 504, or after a transport error other than a timeout. One such failure made `missing-action-metadata` report `could not inspect metadata for actions/setup-go@v7 (failed)` before. `--verbose` and `--network-stats` list the cause of every failed request. (kjanat/actionlint#709)

- Send the hostname of a plugin, registry or configuration download to the proxy from `HTTP_PROXY` or `HTTPS_PROXY`. actionlint sent the resolved IP address before, and proxies that allow destinations by hostname dropped the connection. HTTPS and SOCKS proxies now work, and plain HTTP downloads pass through a proxy. A download whose URL holds a private IP address still fails. `--trust-default-plugin-registry` remains for a built-in registry hostname that resolves to a private address.

- Reject unknown keys in the `network` configuration section, such as `network.unexpected`. A file with such a key stops the run with exit status 3. (kjanat/actionlint#579)

- Add `actionlint check --new-from-rev REV` to report only the findings that the commit `REV` lacks. Findings match by rule, file, job, step `id` or `name`, message subject, line text and column. A finding that moves with its line stays hidden. Files renamed since `REV` keep their matches. `--verbose` prints how many findings `REV` already has. See [Report only new findings](docs/usage.md#report-only-new-findings). (kjanat/actionlint#453)

- List the selected plugins and tools in JSON results under `providers`, with each idle provider's reason and incomplete checks. List every rule that ran under `rules`, with the findings it collected, the findings from suppression evaluation and the documents it finished. Failed checks keep both lists and `incomplete_checks` in their JSON result. A tool that fails or finishes no document is idle, and its error appears in its `incomplete` reasons and in `incomplete_checks`. See [Analyzer coverage](docs/results.md#analyzer-coverage). (kjanat/actionlint#189)

- Log what determined a check's findings with `--verbose`: each repository's HEAD and uncommitted linted files, a digest of every linted and configuration file, settings that differ from the defaults, ignore entries and where each was declared, active and inactive plugins and tools, network mode, token source, metadata cache hits and misses, result flags and, per rule, the findings collected and reported. `--network-stats` adds `cache_misses` and `cache` request groups for metadata cache lookups. See [Logging](docs/usage.md).

- Make `--offline` block all network requests, including plugin and configuration downloads. Use cached remote configuration, plugin artifacts and tag resolutions. Missing dependencies produce warnings. Skip native tools and resolver processes offline. Add `actionlint cache warm` to download dependencies for selected workflows before disconnecting.

- Compare `env` variable names the way the runner does. Linux and macOS runners treat `env.FILE` and `env.file` as different variables, and Windows runners treat them as one. `script-interpolation` matches `allow-expressions` entries under `env.` by exact spelling, and it reads step `env` values with the comparison of the job's runner. `step-local-env-reference` also follows the job's runner: on Linux and macOS, a job `env` entry named `file` leaves `env.FILE` reported, and on Windows the rule matches names in any case.

- Accept `plugins` as an alias for `plugin` and `plugin add` as an alias for `plugin install`. Help and shell completion list only the canonical names.

- Remove the retired GitHub-hosted `macos-14`, `macos-14-large`, and `macos-14-xlarge` labels. Custom self-hosted labels can still be configured explicitly. (kjanat/actionlint#216)

- Report `paths` and `paths-ignore` entries that start or end with `/`, contain `//`, or contain a `.` or `..` directory, including negated entries. GitHub accepts these entries and matches nothing with them. Write `docs/**` for `/docs/**` and `docs/`. GitHub reads `**/` as `**`, so `docs/**/`, `**//a.txt` and `**/./a.txt` stay valid. `**//a.txt` matches `d/a.txt`, and `**/./a.txt` matches `x./a.txt`.

- Accept branch, tag, path and `workflow_run` workflow-name filters that start with `?` or `+`, as GitHub does. A leading `?` matches every value that ends with the rest of the filter, so `?w.txt` matches `w.txt`, `xw.txt` and `d/w.txt`. A leading `+` changes nothing, and a filter of only `+` matches nothing and is reported. Match `**/` like `**` everywhere: `docs/**/` matches `docs/a.md`, `**/R.md` matches `xR.md`, and `a/**/b.txt` matches `a/xb.txt`.

- Report branch and tag filters that only invalid Git ref names could match: `..`, `@{`, `//`, `\`, ASCII control characters, a `/`-separated part that starts with `.` or ends with `.lock`, and negated filters that start with `/`.

- Validate character matches in branch, tag, path and `workflow_run` workflow-name filters the way GitHub does. `[A-z]` and `[^a-z]` are valid. Inside `[]`, actionlint reports every character outside `a-z`, `A-Z` and `0-9` except a leading `^`. An error for an escaped `\[`, `\?` or `\*` in a ref filter now names that character.

- Name larger runners in the `runner-label` message for unknown labels. A larger runner's label is the runner name chosen in organization settings, including for Red Hat Enterprise Linux images. Add those names to `repository.runners`. (kjanat/actionlint#496)

- Add the nursery rule `excessive-macos-runner-usage`. It warns when a pull request workflow starts two or more macOS jobs per run and no concurrency group cancels the run that a new commit supersedes. It reports an error when one job matrix starts more macOS jobs than `max-macos-jobs-per-matrix`, which defaults to 5. (kjanat/actionlint#545)

- **Breaking:** The browser language server's `client.discover(uris)` rejects when Git ignore rules apply and the host provides no `gitQuery`. Hosts without Git access pass `noIgnore`.
- Fail browser discovery when a host's `filesystem` response has a `kind` or fields that do not match the operation, or a directory entry name with more than one path element.
- Leave `GITHUB_SERVER_URL` unread in `check` and `lsp` when `--runner-service` or `--runner-service-version` selects the service.
- Name `repository.runners` in the `runner-label` messages for unknown labels and invalid label patterns.

- **Breaking:** `actionlint fix` writes safe fixes, checks the files again and exits with status 1 when findings remain. stderr lists each skipped fix with its location, edits, reason and the command that applies it. `--diff` prints a unified diff and writes no files. `--diff --json` prints the edit plan, and its `skipped` field is now a list of fixes. `--apply` is deprecated. (kjanat/actionlint#546)
- **Breaking:** Exit with status 2 when `--stdin-filename` is set and `-` is missing from the inputs. The error prints the corrected command. (kjanat/actionlint#534)
- **Breaking:** Report `error while parsing reusable workflow` at every call site when the callee's `on.workflow_call` declarations are invalid. Callers previously got no error for: an input without `type`, a `type` other than `boolean`, `number` or `string`, an output without `value`, `required` written as a string such as `'yes'`, unknown or duplicate keys, YAML `<<:` merge keys, and a misspelled `Workflow_Call` event. GitHub rejects these workflows, so fix the callee. (kjanat/actionlint#417)
- **Breaking:** Remove the `required-actions` rule and configuration. Remove its entries before migrating configuration.
- With no arguments, check the current Git repository, or print help on stdout and exit 0 outside a repository. Use `actionlint check` to request repository discovery explicitly; it exits 3 when no workflow or action inputs are found.
- Download the newest release when `download-actionlint.bash` runs without a version argument. Pass a version to pin the download.
- **Breaking:** Move source installation to `actionlint.kjanat.dev/v2` and make the Go host implementation private. Programs that embedded the former library can use the [CLI, language server or plugin interfaces](docs/api.md).
- **Breaking:** Migrate legacy configuration into `lint.rules` and root `plugins` declarations. When initializing configuration or migrating an omitted plugin selection, install and pin the default ShellCheck and Ruff Wasm plugins while preserving explicit disables and native backends. Commit the configuration with its exact plugin versions; direct HTTPS dependencies require a SHA-256 pin. Migration retires the old project lock after verifying the dependencies. ([`bb10ea0d`](https://github.com/kjanat/actionlint/commit/bb10ea0d), [`0617342b`](https://github.com/kjanat/actionlint/commit/0617342b))
- Add registry search, version selection, installation, explicit updates and synchronization, with registry-assigned short names and local withdrawal/revocation status. Checking restores the exact configured artifacts without upgrading them. ([`bb10ea0d`](https://github.com/kjanat/actionlint/commit/bb10ea0d))
- Add typed WIT script engines alongside document analyzers and runner providers; retain the core script-engine ABI for existing artifacts. Runner-dependent checks share provider answers before diagnostic evaluation. ([`d56f6e89`](https://github.com/kjanat/actionlint/commit/d56f6e89), [plugin interfaces](docs/plugins.md))
- Run configured Wasm plugins in the JavaScript Action and cache verified artifact bytes by operating system and exact digests; stop provisioning native Ruff and ShellCheck executables in the Action. ([`bb10ea0d`](https://github.com/kjanat/actionlint/commit/bb10ea0d))

- Load Wasm plugins and script engines from file URIs and HTTP(S) URLs, with mandatory SHA-256 pins for remote execution and verified download caching. Read the `actionlint.plugin` custom section with `actionlint plugin inspect` without executing the artifact; core engine loading checks that static and runtime metadata agree. Bound downloads and decompression independently of execution limits.

- Separate repository and configuration preparation from analysis execution. Apply diagnostic policy after analyzers complete. Preserve per-batch input provenance and cleanup on early failures.
- Separate CLI presentation from application execution. CLI and Go file-analysis entry points share runtime cleanup and partial-result handling; terminal rendering and atomic report publication stay in the CLI. Build recipes now stamp `internal/integrations/buildinfo.ReleaseVersion` and `internal/integrations/buildinfo.InstallOrigin`.
- Require Go 1.27 or later for source builds and library consumers. Decode core WebAssembly engine metadata and responses with `encoding/json/v2`, rejecting duplicate object keys and invalid UTF-8 and matching protocol fields case-sensitively. Keep unknown fields extensible and preserve existing JSON output formats.
- Keep execution, traversal rules and caches in private host packages. Supply analyzers with explicit facts and results, and finish document-scoped resources even after traversal failures. Run Ruff, ShellCheck and deprecated-command checks from prepared script inputs, with isolated per-script results.
- Supply analyzers with invocation context for scripts reached through composite actions, including their declaring source, calling step, `uses` reference and nesting depth. The host maps script positions to documents and supplies known shell and working-directory facts.
- Emit SARIF from a typed document.
- Load WebAssembly component plugins with `--plugin`. Document analyzers implement the `kjanat:actionlint/analyzer@0.2.0` WIT interface and run in a fresh instance per document with memory and time limits. Traps, exits and exceeded limits fail analysis. An analyzer declares its rule metadata and required inputs, and can return findings and revision-bound fixes. `actionlint rules --plugin PATH` lists its metadata, and `lint.rules.plugins` configures its level and options against its bundled JSON schema. Rust, C and TinyGo examples live under `plugins/examples`. See [Plugins](docs/plugins.md).
- Run core WebAssembly script engines in-process. `tools.<name>.backend.wasm.path` selects a raw or gzip-compressed module that follows the version 1 core JSON ABI. actionlint checks its exports and metadata, caches the compiled code under the user cache directory, pools instances, and fails a document's analysis on a trap or an exceeded limit. `--plugin` also accepts a core engine and selects the host from the module header; Ruff retains the host's expression masking and position mapping.
- Describe every rule with shared metadata: category, subcategory, maturity, provider, explanation, help, documentation URL and examples. Built-in and registered descriptors share one namespace and duplicate names are rejected. `actionlint rules RULE` prints the explanation, help and configuration path. The catalogue generates [`docs/rules.md`](docs/rules.md).
- Identify sources and nodes with document paths, content digests, node identities and structural addresses. Named jobs and steps keep their identity across edits; anonymous steps are identified by content and occurrence. Facts and diagnostics carry references. JSON can include `reference`, `explanation`, `help`, `documentation_url` and `related`; SARIF carries rule descriptions, help and related locations in its own fields. Fixes declare `applicability` and the `revisions` of the sources they edit.
- Add `actionlint fix`. It previews the safe edits of a check as JSON; `--include-suggested` adds edits that need review, and `--apply` writes the validated edits atomically per file and checks the files again. Conflicting edits and stale sources abort before any write. See [Editor, fixes and remote resolution](docs/usage.md#editor-fixes-and-remote-resolution).
- Add `actionlint lsp`, a language server over stdin and stdout with UTF-16 positions, versioned buffers, ranged changes, diagnostics with help and related locations, and versioned quick-fix code actions. Open buffers overlay the files they shadow for dependency reads.
- Resolve remote action and reusable-workflow references on request. `--resolve-with EXECUTABLE` and repeatable `--resolver-arg VALUE` select a provider that returns an immutable commit or tree, evidence and, when known, the repository ID; the `remote-resolution` rule reports the resolved commit and suggests a reviewable pin. The separate `actionlint-plugin-commitish` project is a provider built on `commitish` and `commitish-github`; it reads a token only through an explicit `--token-env NAME`. Remote action metadata is acquired online by default; use `--offline` to check cached metadata without fetching missing dependencies. `--online` selects the default explicitly. These flags replace `--action-metadata`.
- Move generators and release, CI, conformance and probe tooling under `internal/`, the install script to `distribution/install/download-actionlint.bash`, and the playground helper under `applications/playground/tooling`. Commit-pinned download URLs keep working.
- Validate action metadata mappings across `${{ insert }}` boundaries: a key duplicated between a literal entry and an inserted mapping is reported once, and an inserted unknown matrix axis no longer hides the known axes.
- Read `.github/actionlint.json` and `.github/actionlint.toml` after the YAML names, and accept `--config` files and `extends` entries in any of the three formats. Errors and warnings name the line and column in the file as written. See [JSON and TOML](docs/config.md#json-and-toml).
- Support `${{ insert }}` in action `with:` mappings and matrix axes, retaining input validation, matrix filtering and runner-label checks. Preserve one-level matrix sequence splicing. Check `case()` predicates as booleans and skip evaluation-dependent diagnostics in branches that cannot execute.
- Recognize `${{ insert }}` in workflow environment mappings. Validate inserted object expressions and literal mappings without treating the directive as a variable, and retain context, value-type, environment-name and invocation-safety checks.
- Accept root CLI flags before or after filenames, matching `check`. Use `--` to treat subsequent arguments as filenames.
- Refresh CLI help with terminal-width wrapping, explicit `[--]` usage and focused completion guidance. Fix command completion in Zsh, accept `completions` and init aliases, and generate a current configuration reference with relative, optionally clickable paths. Ask for confirmation before replacing an existing report, with `-y`/`--yes` to skip the prompt, retaining the previous report when analysis fails.
- Build the `actionlint-kjanat` and `actionlint-kjanat-git` AUR packages without reading the repository's mise configuration, so mise shims on the builder's `PATH` no longer ask to trust it. (kjanat/actionlint#195)
- Acquire remote action metadata for enabled checks and report whether each requested reference was available, unavailable or invalid. Cached metadata can be used offline. Online lookups read the cache first, list each repository's references once per analysis over the Git protocol and download manifests from `raw.githubusercontent.com`. If that host fails, actionlint can request the same file from jsDelivr when the mirror settings allow it. By default, only repositories known to be public qualify. Requests to jsDelivr contain no credentials. Any raw-host `404` prevents a jsDelivr request, but later failures can still lead to GitHub REST. REST also verifies object types that the Git reference listing cannot establish. Lookups for different repositories run concurrently. See [Remote action metadata](docs/remote-actions.md).
- **Breaking:** Move pre-commit hooks to `kjanat/actionlint-pre-commit`; change the configured repository URL and select a published hook tag. The default hook installs the exact native host wheel, while project configuration supplies ShellCheck and Ruff Wasm plugins; remove old Go `additional_dependencies`. ([`6e394c88`](https://github.com/kjanat/actionlint/commit/6e394c88), [hook migration](docs/migration-v2.md))
- Honour `.gitignore`, `.git/info/exclude` and the global Git excludes file when discovering `action.yml` and `action.yaml` manifests inside a repository, including Git worktrees. Discovery asks `git` 2.8 or newer which paths its ignore rules exclude. Tracked manifests inside ignored directories stay discovered. Discovery fails when `git` is missing or warns about an incomplete listing. Discovery walks the directory tree outside a repository. `files.excludes` remains the explicit override. The Docker image now includes `git`. (kjanat/actionlint#274)
- Discover `action.yml` and `action.yaml` manifests alongside workflows by default, including unreferenced actions and action-only repositories. Check action metadata at its declarations and lint composite scripts. Allow workflows and actions in the same invocation and report action document outlines. (kjanat/actionlint#243)
- Respect job event guards in `cache-call-unrestricted` and `cache-write-untrusted`. Keep findings for reachable restricted events, including unguarded jobs inheriting a workflow-level write grant. (kjanat/actionlint#198)
- Accept both Ubuntu 24.04 and 26.04 for `ubuntu-latest` during its migration, while rejecting combinations of x64 and ARM64 Ubuntu labels. Map `macos-latest-xlarge` to macOS 26. Explain the completed GitHub.com Node 24 migration without rejecting `node20` action metadata. (kjanat/actionlint#179; kjanat/actionlint#216; kjanat/actionlint#197)
- Publish `actionlint-kjanat` to PyPI with one wheel per release platform. Each wheel carries the release binary and installs the `actionlint` command without a Go toolchain.
- Generate the WinGet manifests in `distribution/winget`, validated against the official manifest schemas, with an `InstallationMetadata` entry for `actionlint.exe -version` and documentation links, replacing GoReleaser's winget pipe. Do not treat the CLI's exit code 3 as an installer success code. (kjanat/actionlint#258)
- Run every pre-commit hook on each commit against all repository workflows, so changing or deleting a local action, reusable workflow, or actionlint configuration rechecks the workflows that use it. The hooks run the new `actionlint pre-commit` command, which passes a repository without workflow files, ignores the arguments Git passes to a hook, and is left out of `--help`. Native Git hooks use the same command. The separate hook repository publishes its Docker hook with the verified release image digest. (kjanat/actionlint#170)
- Report workflow expression errors, action metadata expression errors, and ShellCheck and Ruff findings at their mapped source positions across YAML scalar styles, tags, anchors, and line endings. Highlight the failing expression node: a missing property covers the access through that property, while an error about a function covers its name. Use zero-width ranges at end of input. Share scalar boundaries with inline suppressions so they cover multi-line values. Name composite steps with zero-based paths such as `runs.steps[0]`, and quote special keys as in `runs.steps[0].with['a.b']`. Report each deprecated workflow command at its own position in workflow and composite-action scripts. Parsed Go expression nodes expose `Span()`, and expression errors include `EndOffset`; construct AST nodes with keyed literals. (kjanat/actionlint#252)
- Report missing local action manifests by default, including repeated references, under the independently configurable `missing-local-action` rule. (kjanat/actionlint#196; kjanat/actionlint#159)
- Add the nursery rule `concurrent-workspace-checkout`. It reports an `actions/checkout` step without `path` that runs at the same time as another `actions/checkout` step or a Bash or sh `run:` step that redirects output into the workspace. Steps run at the same time in one `parallel` group, or after a `background: true` step with no `wait` for it. On a workspace that holds no clone of the same repository, the checkout deletes the other step's files. Enable it with `--experimental`. (kjanat/actionlint#79)
- Accept short inline ignores without a reason and reusable configuration ignores matched by rule, file, job, step or action reference.
- Map generated local action paths to checked-in source directories for metadata, input and output validation.
- Suggest valid dotted expressions such as `github.repository` and `job.workflow_sha` when a context/property separator was written as an underscore. (kjanat/actionlint#224; kjanat/actionlint#206)
- Point out likely `.github/workflows` directory typos when repository discovery fails. (kjanat/actionlint#191)
- Keep sibling directories such as `repo-other` from inheriting the cached project configuration for `repo`.
- List Ruff as an optional dependency in all three AUR packages for checking Python scripts.
- Correct the v1.5.2 changelog entry: `0x01` and `1e0123` are valid in GitHub Actions, although that release rejected them. (kjanat/actionlint#176)
- Suggest the missing parentheses when an expression uses a function name, such as `always`, without calling it. (kjanat/actionlint#226)
- Resume WinGet update PRs for stable releases of `kjanat.actionlint`. (kjanat/actionlint#236)
- Include typed workflow and action documents in JSON results, with source positions, inputs, outputs, execution variants and structured `uses` references. Preserve partial parses and ship matching schema and npm types. (kjanat/actionlint#189)
- Select an exact Action binary with `version` or `version-file`, including `.tool-versions`; use `install-only` with `add-actionlint-to-path` to put the host binary on PATH without running analysis. (kjanat/actionlint#185)
- Unify CLI and Action JSON results, including completion status and configuration provenance. Action JSON now wraps findings in `diagnostics`; JSONL uses the same diagnostic fields as the CLI. Ship the versioned schema and TypeScript types in `@kjanat/actionlint`. See the [migration notes](docs/results.md#migration).
- Replace the Docker-only Action with a Node 24 launcher for the ordinary binary. Keep shipped inputs and output formats; add one inline configuration overlay, compact summaries, optional SARIF and PR reviews, and a versioned `result-file`. Normal release tags contain root `action.mjs`; retain the legacy Docker Action image tags. (kjanat/actionlint#185)
- Add shared ShellCheck configuration with inline directives, rc selection and source resolution. Preserve inline directives when rc loading is disabled, resolve overlay paths from the analysis directory, and warn about ignored legacy config keys. (kjanat/actionlint#182)
- Accept `uses: $/` and extra-slash variants for repository-root actions, including input and output validation. (kjanat/actionlint#199)
- Link CLI help to documentation at the release tag or development build's commit, including Go pseudo-versions and Makefile builds.
- Add documented `ACTIONLINT_*` defaults for configuration selection, output, filters, logging and presentation. Split ShellCheck environment settings into literal `BIN`, argument `FLAGS`, and child `ENV` values. Explicit flags override environment defaults, including empty and false values.
- Remove built-in Pyflakes execution and its environment-variable settings. The deprecated Pyflakes CLI option selects Ruff's `F` rules and does not execute the supplied command; the old Action input is ignored.
- Pretty-print JSON metadata and JSON/SARIF diagnostics with installed `jq` when stdout is a terminal. Respect color controls and provide `--json-pretty=false`. Keep redirected output, JSONL, templates and stderr records unchanged; fall back to the original JSON if jq is unavailable or fails.
- Make directory, configuration and executable paths in `doctor` clickable with OSC 8 `file://` links. Follow the existing hyperlink controls and preserve JSON output. Encode special characters in link targets and support Windows drive and UNC paths.
- Enable color automatically in GitHub Actions logs when `GITHUB_ACTIONS=true`. Respect `NO_COLOR` and explicit color controls, and keep automatic styling out of report files, structured output and custom templates.
- Add OSC 8 links to the project name and URLs in CLI help. `--hyperlinks=auto|always|never` follows the [no-hyperlinks convention], including `NO_HYPERLINKS` and `FORCE_HYPERLINKS`. Keep destination URLs visible and leave diagnostics and machine-readable output unchanged. (kjanat/actionlint#65)
- Rebuild the CLI with a typed invocation model, a preserved Go flag parser for root calls, and Cobra commands for `check`, config inspection, rules, doctor, completion and version. Add JSON/JSONL/SARIF/GitHub output, template and output files, summaries, configuration origins and generated four-shell completion. Style terminal help while respecting color controls, add `-V` as a version alias, align doctor output, and keep concurrent log records intact. Preserve supported legacy options, templates, version output, streams and exit codes. Protect consumed local inputs from report replacement and retain configuration origins through YAML merges. The CLI frontend lives in `internal/cli`; other programs can use the [integration interfaces](docs/api.md).
- Add a GitHub Actions expression reference with evaluated examples for numeric parsing, coercion and workflow conditions, backed by a reproducible 85-case probe and archived measurement results. (kjanat/actionlint#171)
- Change `--log-level` to `info` (default), `warn`, `error` or `silent`. The level selects the messages that actionlint prints on stderr about its own run. `info` prints the summary, the files that `fix` wrote, warnings and errors that stop the run. `warn` prints warnings and errors that stop the run, `error` prints errors that stop the run, and `silent` prints none of these. Findings, errors in the command line and the warning that an offline run could not complete print at every level, and the level never changes the exit status. `--quiet`, `ACTIONLINT_QUIET` and `output.quiet` are the same as `--log-level=warn`, and the quieter level applies when both are set. `--verbose` prints the run details and `--debug` prints the internal debugging output. Each works without the other and without a log level, and neither hides `ACTIONLINT_LOG_LEVEL` or `output.log-level`. `--log-level=none` and `--log-level=debug` are invalid. The error names `silent` and `--debug`.

- Print only the version number for `actionlint --quiet --version`, `actionlint --quiet version` and `ACTIONLINT_QUIET=true actionlint --version`. With `--json`, the output keeps all build metadata.

<a id="v1.17.0"></a>

## [v1.17.0](https://github.com/kjanat/actionlint/releases/tag/v1.17.0) - 2026-09-13

- Resolve Go dependency licenses from remote module sources when generating release SBOMs. Document remaining unknown SPDX fields. (kjanat/actionlint#167)

- Document installation through aqua and mise's aqua backend, including registry availability, and pin download-script examples to a commit independently of the requested binary version. (kjanat/actionlint#168)

- **Upgrade note:** the three new cache safety policies are enabled even without a configuration file and can make previously clean workflows exit with status 1. Disable individual checks with `policy.cache-write-untrusted: false`, `policy.cache-call-unrestricted: false`, or `policy.cache-operation: false`, or document a reviewed inline exception. Existing opt-in policies retain their defaults. (kjanat/actionlint#165)

- Support current workflow schema fields and expression objects, including workflow descriptions, cancellation timeouts, image-version filters, stacked pull requests, empty choice options, disabled service images, and UTC timezone aliases.

- Validate action manifests against generated runner schema constraints. Correct workflow expression contexts, matrix inference, function arity, expression depth, scalar decoding, required flags, schedule entries, and step ID checks.

- Document the pinned workflow/action schema audit, complete definition coverage, regression evidence, and existing compatibility differences.

- Enable cache safety policies by default: report explicit writes on low-trust triggers that can use default-branch caches, reusable calls without an explicit cache limit on those triggers, and official cache actions disabled by an explicit mode. Each policy can be disabled in configuration or suppressed on a specific line with a rule name and a reason.

- Add `policy.disallow-suppressions` to prohibit inline cache exceptions for all or selected rules. Select `report: suppression`, `violation`, or `all` to report the prohibited comment, retain the original violation, or report both. (kjanat/actionlint#165)

- Support workflow- and job-level `cache-mode` values, including jobs that call reusable workflows. Check explicit cache access limits through nested local workflow calls, preserving job overrides and the distinction between omitted settings and `none`. Report invalid values and types at their source locations. (kjanat/actionlint#163)

- Report cache operations disabled by a caller's explicit limit through nested local reusable workflows, including parallel child steps. Preserve the original reusable-workflow reference in diagnostics and report lookup failures consistently regardless of file analysis order. (kjanat/actionlint#164; kjanat/actionlint#165)

[Changes][v1.17.0]

<a id="v1.16.1"></a>

## [v1.16.1](https://github.com/kjanat/actionlint/releases/tag/v1.16.1) - 2026-09-09

- Report YAML alias type errors at each invalid alias use, with the anchor location included in the message. Preserve source locations inside anchored content and avoid missing-ref errors for malformed `uses` values. (kjanat/actionlint#149; kjanat/actionlint#154)

- Keep project-discovery test repositories in temporary directories so running tests does not add fake repositories to editors' repository lists. (kjanat/actionlint#150)

- Add a Nix flake with source builds, packaged external linters, completions, the manpage and configuration schema, a development shell, and package integration checks. Update its version during release preparation and require Nix checks before tagging and publishing. (kjanat/actionlint#151; NixOS/nixpkgs#561437; thanks @voidlily for the initial packaging proposal.)

- Allow source packages without Git metadata to run the documentation checker and full test suite, retaining local reusable-workflow checks and normalized diagnostic paths. (kjanat/actionlint#151)

- Restrict release-triggered Pages builds to successful push runs from this repository and grant Pages write and OIDC permissions only to the deployment job. (kjanat/actionlint#148)

- Add upstream conformance tests using GitHub's language-services and runner fixtures, with SchemaStore and YAML Test Suite comparisons. Run them across Linux, macOS, and Windows and report known differences separately from agreements. (kjanat/actionlint#147)

- Expand large-script ShellCheck regression tests across platforms, including a single large workflow and a required diagnostic after a long comment. The underlying stdin deadlock fix already shipped in v1.8.0. (kjanat/actionlint#146; rhysd/actionlint#651)

- Share CI setup and pin the ShellCheck version across runners and pre-commit hooks. (kjanat/actionlint#152)

- Give the release-failure test its own changelog so the full test suite passes after a version bump empties the real `Unreleased` section.

[Changes][v1.16.1]

<a id="v1.16.0"></a>

## [v1.16.0](https://github.com/kjanat/actionlint/releases/tag/v1.16.0) - 2026-09-08

- Derive the Playground version badge and links from Git during the Vite build, and redeploy after successful releases. Releases no longer require editing the Playground HTML. (kjanat/actionlint#144)

- Add inclusive `min-minutes` bounds to the `require-job-timeout` policy, validate minimum/maximum ranges, and expose `RequireJobTimeoutRange` in the Go API. (kjanat/actionlint#55)

- Add the opt-in `require-permissions` policy for explicit workflow-level or per-job permission declarations, including reusable workflow calls. Empty permission mappings satisfy the check. (kjanat/actionlint#83; rhysd/actionlint#728)

- Retry failed GitHub release requests when installing Pandoc in CI, replacing partial downloads and retaining asset verification before installation. (kjanat/actionlint#138)

- Reject YAML anchor and alias names containing `+`, which GitHub Actions does not accept. (kjanat/actionlint#114)

- Compare matrix scalars by YAML type and resolved value. Keep quoted numbers distinct from numbers, recognize equivalent numeric spellings, and preserve the distinction in diagnostics. (kjanat/actionlint#57)

- Validate matrix exclusions against the original rows. Values added by `include` cannot satisfy an exclusion because GitHub processes them afterwards. (rhysd/actionlint#634, thanks @muzimuzhi for the report)

- Place `required-actions` errors at the first job that runs its own steps when an earlier job calls a reusable workflow. (kjanat/actionlint#54)

- Include and export `actionlint.schema.json` in `@kjanat/actionlint`, and export `package.json` from every platform package. (kjanat/actionlint#136)

- Generate accepted JavaScript action runtimes, bundled-runtime availability, and deprecation details from GitHub's runner source. Distinguish invalid metadata values from deprecated and removed runtimes, report Node 20 deprecation for local and known popular actions, and preserve input/output validation for deprecated actions. Refresh the data through `go generate` and weekly Upkeep.

- Allow the `windows-11-arm` alias to overlap `windows-11-vs2026-arm` during its announced Visual Studio 2026 migration while retaining incompatible image diagnostics. (kjanat/actionlint#126)

- Check expressions in composite action input defaults against the runner's narrower set of available contexts, reporting errors at the value in the metadata file. (rhysd/actionlint#46, kjanat/actionlint#131, thanks @johnament)

- Generate action metadata context and special-function rules, including composite step keys, from GitHub's runner schema through the existing `go generate` and weekly Upkeep flow. Extend input-default checks to JavaScript and Docker actions, check composite `shell`, `continue-on-error`, and whole `with`/`env` expressions, and report unavailable status functions or incorrect special-function argument counts. Builds and lint runs use the generated data without downloading the schema. This continues @johnament's work in kjanat/actionlint#124 and kjanat/actionlint#131.

- Use npm trusted publishing through OIDC for the launcher, platform packages, and changelog package. Standardize workflow filenames on `.yml` and update workflow references and publishing configuration.

[Changes][v1.16.0]

<a id="v1.15.1"></a>

## [v1.15.1](https://github.com/kjanat/actionlint/releases/tag/v1.15.1) - 2026-09-07

- Check contexts used in `${{ }}` expressions inside `runs.steps` of a composite action. The `secrets`, `vars`, and `needs` contexts are not available to composite actions; `secrets` and `vars` must be passed as action `inputs:`. This is a first step toward checking the contents of `steps:` in action metadata files. (rhysd/actionlint#46, kjanat/actionlint#124, thanks @johnament)

- Respect quoted `}}` delimiters when scanning composite step expressions, avoiding false context errors for expression-like text inside strings. Cover following expressions, escaped quotes, and UTF-8 text with regression tests. (kjanat/actionlint#124)

- Remove the GPG signing service from floating action tag updates so a signing failure cannot block publishing the digest-pinned action commit. Exact release tags remain separate from these moving aliases.

- Refresh installation and release documentation for the published npm and AUR packages, pending WinGet review, the canonical Homebrew tap, and immutable releases. Update the upstream tracker with released feature versions, Go 1.26 compatibility, and the composite context checks.

[Changes][v1.15.1]

<a id="v1.15.0"></a>

## [v1.15.0](https://github.com/kjanat/actionlint/releases/tag/v1.15.0) - 2026-09-07

- Add a generated `actionlint.schema.json` for configuration completion, hover documentation, and validation in editors. `actionlint -init-config` now includes the YAML Language Server schema directive automatically. The schema follows the Go configuration types and documents where editor validation differs from runtime parsing. (kjanat/actionlint#120)

- Restore Go 1.26 compatibility for source builds and `go install`, while retaining Go 1.27.1 as the preferred development toolchain. (kjanat/actionlint#111)

- Distribute the release binaries through `@kjanat/actionlint` on npm, with eleven platform packages, a launcher that selects the host binary, and the manpage. Call npm publishing as a reusable workflow after the release binaries are uploaded, attested, and checked, avoiding the suppressed `release: published` event when releases use `GITHUB_TOKEN`. Dry runs can test current packaging sources against an existing release. (kjanat/actionlint#95, kjanat/actionlint#123)

- Add automated release updates for the `kjanat/actionlint` Scoop package, the `actionlint-kjanat` and `actionlint-kjanat-bin` AUR packages, and WinGet submissions under `kjanat.actionlint`. The AUR also provides `actionlint-kjanat-git` for builds from `master`; WinGet availability follows review in `winget-pkgs`. Each distribution uses a separate identity for this fork. (kjanat/actionlint#96, kjanat/actionlint#97, kjanat/actionlint#98)

- Publish the Homebrew cask only to `kjanat/tap`, with a manpage and generated Bash, Fish, Zsh, and PowerShell completions (kjanat/actionlint#113, thanks @muzimuzhi). The former `kjanat/actionlint` tap redirects through migration metadata. ShellCheck is optional and can be installed separately from `kjanat/tap/shellcheck`. (kjanat/actionlint#121)

- Pin `kjanat/runner` and `vedantmgoyal9/winget-releaser` to commit SHAs in the workflows. (kjanat/actionlint#115, thanks @sethbacon for the report; kjanat/actionlint#118)

- Refresh the command manual and installation guide to describe current flags, configuration, output formats, completions, and package availability. Document mise's `github:kjanat/actionlint` backend and distinguish fork packages from upstream packages. Update workflow action pins and checkout examples, and link the GitHub Actions changelog reader from the README, docs, and playground. Isolate the changelog monitor's dependency installation from npm workspaces. Extend the version-bump script to cover npm examples and the AUR git package template. (kjanat/actionlint#123)

- Show the fork version beside the upstream version in the README demo. The new `Upkeep` workflow regenerates the section after releases and weekly, and opens a pull request when it changes. The workflow also updates generated Go files and go-shellcheck on separate pull request branches. `make lint` no longer compares the README with releases, but the README check still runs on pull requests that change its fixture, script or section.

[Changes][v1.15.0]

<a id="v1.14.0"></a>

## [v1.14.0](https://github.com/kjanat/actionlint/releases/tag/v1.14.0) - 2026-09-02

- Accept `github.artifacts` and `github.artifacts_list` as strings in expressions, avoiding false errors for current artifact command files.
- Correct `github.retention_days` from a number to the string type documented and returned by GitHub Actions.
- Make successful Docker action runs visible in the step log with the actionlint version, problem count, workflow-file count, and enabled external linters. A run that checks no workflow files is now visibly distinct from a clean run. Document that the action needs a reachable Docker daemon, that `ubuntu-slim` is unsupported despite including the Docker client, that standard Arm Ubuntu runners are supported, and that daemon-less runners can download the binary instead. (kjanat/actionlint#56)
- Point SARIF tool and rule-documentation metadata at this fork, and use one canonical template for both the documented CLI format and the Docker action so the two cannot drift.
- Name the module in the first line of `-version`, so `actionlint.kjanat.dev v1.13.0` tells this fork apart from upstream actionlint on a machine holding both. `make build` now stamps the version with `git describe --tags`, so a checkout build reports `v1.13.0-3-gabc1234` instead of a pseudo-version or `(devel)`. The second line names how the binary got there: `from source`, `go install` (detected from the build info: a real version with no VCS stamp means a module install), the release page URL such as `https://github.com/kjanat/actionlint/releases/tag/v1.14.0`, or `official Docker image`, replacing the `installed by ...` sentences. (kjanat/actionlint#66)
- Publish `1` and `1.13` floating tags for the CLI image next to the exact version and `latest`, moved only when the release is the newest of its line the way the `action-v1` alias already worked. The images additionally carry SBOM attestations, explicit max-level provenance, and OCI labels and index annotations generated from the repository metadata, the release smoke-tests both images before either is pushed and reuses their build caches for the multi-platform pushes, both image digests get a signed GitHub build-provenance attestation, and every release archive gets a syft-generated SPDX SBOM asset, so `gh attestation verify oci://docker.io/kjanat/actionlint:latest -R kjanat/actionlint` passes from this release on, and the same holds for the `ghcr.io` name. (kjanat/actionlint#80)
- Pin the action's runtime image to the digest it was published as. `action.yml` names the image by tag when the release commit is made, because the image does not exist yet at that point, so the release now rewrites it to `action-{version}@sha256:...` afterwards and points the moving `v1` tag at that commit. `uses: kjanat/actionlint@v1` therefore resolves an action whose image cannot be replaced under it. The pinned commit is reachable through the major tag alone and never lands on the default branch, where a stale digest would survive the next version bump, and `uses: kjanat/actionlint@v1.14.0` still reads the tagged `action.yml`, which carries the tag reference.
- Make `bump-version` move the `Unreleased` changelog entries into a dated section for the version it releases, so the bump commit carries the complete changelog and a release leaves no manual changelog work behind.
- Raise the minimum Go version to 1.27, so `go install actionlint.kjanat.dev/cmd/actionlint@latest` needs a 1.27 toolchain. CI reads the version from `go.mod`, runs the unit tests on `ubuntu-26.04`, `ubuntu-26.04-arm`, `macos-26`, `macos-26-intel`, `windows-2025-vs2026` and `windows-11-vs2026-arm`, checks the generated Go tables against their generators, builds a goreleaser snapshot with SBOMs on every pull request, and the default branch requires a pull request with every check green. (kjanat/actionlint#106)

[Changes][v1.14.0]

<a id="v1.13.0"></a>

## [v1.13.0](https://github.com/kjanat/actionlint/releases/tag/v1.13.0) - 2026-08-29

- Add an opt-in `policy:` mapping to the configuration file for checks that enforce a convention the repository chose for itself. GitHub runs a workflow that violates one without complaining, so every policy check stays off until its key turns it on, and a repository with no configuration file never sees them. Correctness checks always run and are unaffected. (kjanat/actionlint#39)
- Add the `require-commit-hash` policy check. It reports a `uses:` which names something that can move: an action or reusable workflow whose ref is not 40 or 64 hexadecimal digits, and a `docker://` image without a `{image}@{algorithm}:{hex}` digest. Local `./` and `$/` references carry no ref and a `uses:` built with `${{ }}` cannot be read, so the check passes over them. (rhysd/actionlint#436, thanks @mortenson; rhysd/actionlint#435, thanks @jmeickle-theaiinstitute; rhysd/actionlint#524, thanks @perryd01; kjanat/actionlint#40)
- Add the `require-job-timeout` policy check. It reports a job which sets no `timeout-minutes:`, which GitHub cancels only after its default of 360 minutes. The value can also be a mapping whose `max-minutes` key additionally reports a job whose timeout exceeds that number. A job calling a reusable workflow cannot set the key and is passed over. (rhysd/actionlint#581, thanks @TomNorth; kjanat/actionlint#44)
- Add the `required-actions` policy check. It reports a workflow which does not use an action the repository requires. An entry is written like a `uses:` value and both halves are glob patterns, so `actions/checkout` accepts any ref and `actions/checkout@v4*` accepts `v4` and `v4.2.2`. One error per missing action is reported at the first job of the workflow. (rhysd/actionlint#469, rhysd/actionlint#474, thanks @chrisreddington for the idea; kjanat/actionlint#43)
- Add a `config-secrets` allowlist to the configuration file. When an array is set, `secrets` properties are checked against it case-insensitively. The secrets GitHub always provides (`GITHUB_TOKEN`, `ACTIONS_STEP_DEBUG`, `ACTIONS_RUNNER_DEBUG`) and secrets declared in `on.workflow_call.secrets` are always allowed. (rhysd/actionlint#649, thanks @tdeo; kjanat/actionlint#42)
- Check the permissions a job passes on when it calls a local reusable workflow, reporting a callee that needs a scope the caller does not grant. The new `assume-default-permissions` configuration key (`restricted` or `permissive`) tells actionlint which repository "Workflow permissions" setting to assume for a calling job that declares no `permissions:` and whose workflow declares none either. (rhysd/actionlint#670, thanks @SeriousBug; rhysd/actionlint#552, thanks @ianlewis; kjanat/actionlint#41)
- Resolve YAML aliases in reusable workflow metadata read from disk, and keep unused anchors non-fatal there, so a callee using `&anchor` and `*anchor` no longer fails metadata extraction. (kjanat/actionlint#41)
- Add a `-completion` flag printing a completion script for bash, zsh, fish, or PowerShell to stdout, with `auto` picking the shell from `$SHELL`. `-completions` is accepted as an alias. (rhysd/actionlint#716, rhysd/actionlint#300, thanks @Freed-Wu; kjanat/actionlint#45)
- Type a scalar matrix value the way GitHub resolves it, from the YAML tag the parser already determined, instead of re-deriving the type from the decoded text. A quoted scalar, a scalar tagged `!!str`, and a block scalar are always `string`. A plain scalar is read with the YAML 1.2 core schema, which is stricter than the YAML library's own resolution, so `0b10`, `-0x10` and `1_000` stay `string` as GitHub reads them. A quoted numeric matrix value is therefore a string now, so `timeout-minutes: ${{ matrix.version }}` with `version: ["3.10"]` reports a type error it did not report before, and workflows that quote numbers in a matrix may see new errors. An explicitly tagged matrix scalar whose value the tag does not accept is now reported, as is a tag other than `!!str` on a quoted or block scalar, and any tag outside `!!str`, `!!bool`, `!!int`, `!!float` and `!!null`. GitHub rejects all three when it parses the workflow. (rhysd/actionlint#727, thanks @hdimer; rhysd/actionlint#250, thanks @altendky; kjanat/actionlint#38)
- Validate the steps of a composite action. Each item in `runs.steps` must be a mapping in one of the two shapes the runner accepts: a script step with `run:` and `shell:`, or an action step with `uses:`. A step which mixes the two shapes, misses `shell:` next to `run:`, carries a key the runner does not know such as `parallel:` or `timeout-minutes:`, holds a non-string value at `run:`, `shell:`, or `uses:`, has an empty `uses:`, is `null`, or calls a reusable workflow at `uses:` is reported. (rhysd/actionlint#277, thanks @stefreak; kjanat/actionlint#70)
- Report errors found in local action metadata at the `action.yml` file and line that holds them instead of at the workflow's `uses:` site. (kjanat/actionlint#70)
- Match any property name with a `**` key in untrusted input maps. (rhysd/actionlint#332, rhysd/actionlint#345, thanks @hugo-syn; kjanat/actionlint#37)
- Accept the `copilot-requests` and `drives` permission scopes. (rhysd/actionlint#689, thanks @v1v for `copilot-requests`; kjanat/actionlint#28)
- Accept a plus sign and a leading zero in the exponent part of number literals, which GitHub's expression parser accepts. (rhysd/actionlint#708, thanks @semx for the exponent-sign fix; kjanat/actionlint#29)
- Reject self-repository `$/` `uses:` values that name no path. (kjanat/actionlint#30)
- List all expected keys of a `workflow_dispatch` input in the unexpected-key error message. (rhysd/actionlint#715, thanks @Socialpranker; kjanat/actionlint#25)
- Add OCI source and license labels to the runtime image, so a pulled image maps back to this repository and GHCR links the container package to it. (rhysd/actionlint#653, thanks @nozomiishii; kjanat/actionlint#26)
- Add a pre-commit hook that installs ShellCheck alongside actionlint. (rhysd/actionlint#482, thanks @kadykov; kjanat/actionlint#31)
- Add a hosted expression conformance probe that submits expressions to GitHub Actions and records how GitHub's own parser evaluates them, treating that parser as the oracle for expression semantics. (kjanat/actionlint#35)

[Changes][v1.13.0]

<a id="v1.12.0"></a>

## [v1.12.0](https://github.com/kjanat/actionlint/releases/tag/v1.12.0) - 2026-08-21

- Move the Go module to `actionlint.kjanat.dev`. The `go-import` and `go-source` meta tags that resolve it are served from the fork's GitHub Pages site, so `go install actionlint.kjanat.dev/cmd/actionlint@latest` resolves from this release onward. Library consumers must update their import paths.
- Rename the exported `InvalidGlobPattern` error type to `InvalidGlobPatternError`. It is returned by `ValidateRefGlob` and `ValidatePathGlob`, so consumers of those functions must update.
- Publish the CLI image to Docker Hub as `kjanat/actionlint` alongside `ghcr.io/kjanat/actionlint`. Both registries carry the same manifest. The `action-*` tags stay on `ghcr.io` only, since `action.yml` refers to them there.
- Publish the Homebrew cask to `kjanat/homebrew-actionlint` on every release instead of skipping it.
- Rebuild the playground on Vite with CodeMirror 6 and Vitest, and report lint errors through `@codemirror/lint` so they appear as inline underlines and tooltips instead of a custom gutter. This required the wasm bridge to pass the end column of each error.
- Add a `Context` field to `LinterOptions` so a caller can bound the lifetime of a lint run. Cancelling it kills the ShellCheck and pyflakes subprocesses, which `concurrentProcess` could not do before: it held a context to acquire its semaphore but never passed one to `exec.Command`.
- Fix `jobs.<job_id>.container.volumes` being parsed into `Container.Ports`. `Container.Volumes` was always nil, so `${{ }}` expressions inside volume strings were never checked, and on a container declaring both keys the volumes replaced the ports.
- Fix the end column reported for lines holding wide or non-ASCII characters. `ErrorTemplateFields.EndColumn` carried the display width of the `^~~~` indicator rather than a column, so it drifted from `Column` wherever a preceding character was not one cell wide. The value reaches `endColumn=` in the action's GitHub annotations and `{{$err.EndColumn}}` in `-format` templates.
- Fix `make` overwriting expected-output test fixtures with their input directories, caused by GNU make's built-in `%.out: %` rule.
- Compile, vet and test the internal/development/tests/integration/fuzz targets. They carried a `gofuzz` build tag for dvyukov/go-fuzz, which made the toolchain exclude the whole package. They are `testing.F` targets now, and `make internal/development/tests/integration/fuzz` drives `go test -fuzz`.
- Check the type assertions in `UpdateInputs` and `UpdateDispatchInputs`, which would panic if the expression variable map ever held another type.
- Give every outbound HTTP request in the code generators a deadline. They ran on clients with no timeout, so a stalled connection hung the generator indefinitely.
- Make `generate-availability` idempotent. It emitted map literals carrying a redundant element type that the formatter then stripped, so every run produced a diff that was immediately reverted.
- Lint the repository with golangci-lint, and lint the repository's own workflows with all optional ShellCheck rules enabled, which actionlint's `--norc` had been hiding.
- Verify the downloaded archive against its build provenance attestation in `download-actionlint.bash` when `gh` is installed and authenticated, and print a notice when it is skipped. Every release since v1.11.0 is attested.
- Confine the code generators' output paths and declare explicit permissions on every workflow.
- Render the command manual with pandoc from `man/actionlint.1.md` instead of ronn, which takes the Ruby toolchain and `man/Gemfile` out of the contributor setup. `make man` produces both the roff manual and the HTML one the site serves, and `man/manual.css` styles the latter.
- Replace Prettier and Stylelint with dprint, pin every action to a commit SHA, and drop the timestamp stamp files and the pre-push hook from the build.

[Changes][v1.12.0]

<a id="v1.11.0"></a>

## [v1.11.0](https://github.com/kjanat/actionlint/releases/tag/v1.11.0) - 2026-08-20

- Replace the Python action entrypoint with a Go program that reuses the actionlint package directly, keeping every declared input, output, format, and failure mode, and confining all workspace file access to an `os.Root` handle. (kjanat/actionlint#16)
- Replace `tools/release/bump-version.bash` with a Go tool that declares every version-bearing file and its expected occurrence count, verifies each update, refuses to run on a dirty tree or an existing tag, and pushes only with an explicit flag. (kjanat/actionlint#17)
- Raise the minimum Go version to 1.26 with Go 1.27 as the CI default, replace the 6x2 test matrix with seven targeted jobs plus one race and coverage job, cancel superseded pull request runs, and pin every action and Docker base image to a commit SHA. (kjanat/actionlint#14)
- Consolidate the JavaScript tooling into a single root npm workspace with one lockfile. (kjanat/actionlint#15)
- Add a first-party Docker action with validated inputs, GitHub annotations, multiple output formats, and structured result outputs, following up on rhysd/actionlint#257 and rhysd/actionlint#479. Release images are published as `action-{version}`, `action-v1`, and `action-latest`, so consumer workflows pull a prebuilt actionlint, ShellCheck, and pyflakes image instead of compiling actionlint. Releases also update the moving `v1` Git tag for `kjanat/actionlint@v1`. (kjanat/actionlint#5, thanks @norwd)
- Harden the Docker action and its release path by containing configuration and workflow inputs within the workspace, rejecting option-like paths and directory output destinations before linting, bounding actionlint execution time, pinning the Alpine runtime, defaulting the CLI image to `/w`, serializing releases before moving mutable image aliases, and verifying every expected version replacement independently.
- Restore the generated command manual to the fork's Pages deployment at `usage.html` and `man.html`, add a `404.html` fallback, and document whether each third-party integration uses this fork, upstream actionlint, or a configurable local executable.
- Report ShellCheck findings at their exact YAML source locations for literal block and plain `run:` scripts, including precise ranges. Scalar forms that cannot be mapped safely continue to report at the `run:` key. (rhysd/actionlint#88, rhysd/actionlint#360; building on the direction explored in rhysd/actionlint#556, thanks @dpsutton)
- Update the playground's preloaded workflow to the current major versions of `actions/checkout`, `actions/setup-node`, and `actions/cache`.

[Changes][v1.11.0]

<a id="v1.10.0"></a>

## [v1.10.0](https://github.com/kjanat/actionlint/releases/tag/v1.10.0) - 2026-08-19

- Move the Go module to `github.com/kjanat/actionlint` and update installation and API documentation for the fork.
- Update the README workflow example to the current major versions of `actions/checkout`, `actions/setup-node`, and `actions/cache`.
- Make download-script CI release-safe by resolving `latest` dynamically on branch pushes, testing the pinned default only after release assets are uploaded, and failing cleanly for missing assets.

[Changes][v1.10.0]

<a id="v1.9.0"></a>

## [v1.9.0](https://github.com/kjanat/actionlint/releases/tag/v1.9.0) - 2026-08-19

- Support `background`, `wait`, `wait-all`, `cancel`, and `parallel` steps, including validation of background-step references and invalid nested parallel steps. (rhysd/actionlint#695, thanks @devantler)
- Support the `code-quality` and `vulnerability-alerts` permission scopes with their GitHub-supported access levels, and accept the `models` and `repository-projects` permission names. (rhysd/actionlint#674, thanks @smlx; rhysd/actionlint#714, thanks @kalverra)
- Support `$/path` self-repository references for actions and reusable workflows, including local metadata, input, and output validation. (rhysd/actionlint#711)
- Support `job.workflow_file_path`, `job.workflow_ref`, `job.workflow_repository`, `job.workflow_sha`, and `jobs.<job_id>.result` in expressions. (rhysd/actionlint#696, thanks @nikolauspschuetz; rhysd/actionlint#707, thanks @alexchen-sys; rhysd/actionlint#724, thanks @Eljees)
- Avoid false errors for repository secrets in reusable workflows that also define another trigger. (rhysd/actionlint#701, rhysd/actionlint#703, thanks @Eljees)
- Support the `destroyed` activity type for the `merge_group` event and refresh the generated webhook activity types. (rhysd/actionlint#726)
- Update the popular actions data set with current major releases, including `actions/checkout@v7`, `actions/cache@v6`, `actions/setup-go@v7`, and `codecov/codecov-action@v7`. (Based on rhysd/actionlint#718, thanks @kolyshkin)

[Changes][v1.9.0]

<a id="v1.8.0"></a>

## [v1.8.0](https://github.com/kjanat/actionlint/releases/tag/v1.8.0) - 2026-08-19

- Add support for `entrypoint` and `command` in service containers. (rhysd/actionlint#645, thanks @mkusaka)
- Fix a ShellCheck integration deadlock when script input fills the pipe before the child starts. Reproduced on macOS and Linux, including a single large `run:` step. (rhysd/actionlint#651, thanks @attehuhtakangas for the fix and @kjanat for the Linux reproducer)
- Support the [`queue` configuration in workflow- and job-level `concurrency`]. The documented literal values `single` (default) and `max` are accepted, and invalid values or `queue: max` combined with `cancel-in-progress: true` are reported as errors. (rhysd/actionlint#654, rhysd/actionlint#657, thanks @vvoland)
- Support the `ubuntu-26.04`, `ubuntu-26.04-arm`, `xcode-27`, `xcode-27-xlarge`, and `windows-11-vs2026-arm` runner labels. (rhysd/actionlint#683, thanks @ericcornelissen; rhysd/actionlint#710, thanks @TheAlphaEngineerCode)
- Follow the moving runner aliases: `macos-latest` now maps to `macos-26`, `macos-latest-large` maps to `macos-26-large`, and `windows-latest` and `windows-2025` map to `windows-2025-vs2026`. The macOS and Windows migrations are confirmed in actions/runner-images#14167 and actions/runner-images#14017.
- Update Go dependencies to the latest versions, including go-yaml v4.0.0-rc.6. YAML parse errors now report corrected columns and source positions for undefined aliases.
- Keep CI compatible with current Windows arm64 runner and hadolint images by installing ShellCheck with Chocolatey and using Alpine's numeric guest UID in the container image.
- Enable releases from `kjanat/actionlint`, publish multi-platform Docker images to `ghcr.io/kjanat/actionlint` with `GITHUB_TOKEN`, and skip Winget and Homebrew publishing.

[Changes][v1.8.0]

---

## Upstream history

This project was forked from [rhysd/actionlint] after its v1.7.12 release. Every section above this line is a kjanat/actionlint release, starting at v1.8.0. Every section below is inherited upstream history, and its version links point at rhysd's release pages.

---

<a id="v1.7.12"></a>

## [v1.7.12](https://github.com/rhysd/actionlint/releases/tag/v1.7.12) - 2026-03-30

- Support the [`timezone` configuration in `on.schedule`] with checks for IANA timezone string. See the [documentation] for more details. Note that actionlint starts to embed the timezone database in the executables from this version so the binary sizes slightly increase. (rhysd/actionlint#641, thanks [@martincostello])

  ```yaml
  on:
    schedule:
      # ERROR: The timezone is not a valid IANA timezone string
      - cron: "*/5 * * * *"
        timezone: "Asia/Somewhere"
  ```

- Support the [`jobs.<job_name>.environment.deployment` configuration]. (rhysd/actionlint#639, thanks [@springmeyer])
- Support the [`macos-26-intel` runner label]. (rhysd/actionlint#629, thanks [@hugovk])
- Fix the [table of webhook activity types] are outdated by rebuilding the [script to scrape the table] from scratch.
- Support Go 1.26 and drop the support for Go 1.24. Now supported versions are 1.25 and 1.26.
- Tests are run on arm64 Windows in CI.
- Update the popular actions data set to the latest.

[Changes][v1.7.12]

<a id="v1.7.11"></a>

## [v1.7.11](https://github.com/rhysd/actionlint/releases/tag/v1.7.11) - 2026-02-14

- Support the [`case()` function] in `${{ }}` expressions which was recently added to GitHub Actions. (rhysd/actionlint#612, rhysd/actionlint#614, thanks [@heppu])

  ```yaml
  env:
    # ERROR: case() requires an odd number of arguments
    ENVIRONMENT: |-
      ${{ case(
        github.ref == 'refs/heads/main', 'production',
        github.ref == 'refs/heads/staging', 'staging'
      ) }}
  ```

- Support new `macos-26-large` and `windows-2025-vs2026` runner labels. See the [GitHub's announce] for more details. (rhysd/actionlint#615, thanks [@hugovk] and [@muzimuzhi])
- Enable [Artifact attestations] for the released binaries. From v1.7.11 [`gh` command] can verify the integrity of the downloaded binaries as follows. The verification is highly recommended in terms of supply chain security. (rhysd/actionlint#608, thanks [@takaram])

  ```sh
  $ gh release download --repo rhysd/actionlint --pattern '*_darwin_amd64.tar.gz' v1.7.11
  $ gh attestation verify --repo rhysd/actionlint actionlint_1.7.11_darwin_amd64.tar.gz
  Loaded digest sha256:17ffc17fed8f0258ef6ad4aed932d3272464c7ef7d64e1cb0d65aa97c9752107 for file://actionlint_1.7.11_darwin_amd64.tar.gz
  Loaded 1 attestation from GitHub API

  The following policy criteria will be enforced:
  - Predicate type must match:................ https://slsa.dev/provenance/v1
  - Source Repository Owner URI must match:... https://github.com/rhysd
  - Source Repository URI must match:......... https://github.com/rhysd/actionlint
  - Subject Alternative Name must match regex: (?i)^https://github.com/rhysd/actionlint/
  - OIDC Issuer must match:................... https://token.actions.githubusercontent.com

  ✓ Verification succeeded!

  The following 1 attestation matched the policy criteria

  - Attestation #1
    - Build repo:..... rhysd/actionlint
    - Build workflow:. .github/workflows/release.yaml@refs/tags/v1.7.11
    - Signer repo:.... rhysd/actionlint
    - Signer workflow: .github/workflows/release.yaml@refs/tags/v1.7.11
  ```

- Report path filters with `./` as error because they never match anything. (rhysd/actionlint#521)

  ```yaml
  on:
    push:
      paths:
        # ERROR: This never matches anything. `foo/bar.txt` is correct.
        - ./foo/bar.txt
  ```

- Fix comparing matrix items when an item is a super set of another item. (rhysd/actionlint#523, rhysd/actionlint#613, thanks [@michaelgruenewald])
- Fix stack overflow crash by a recursive anchor in matrix items. (rhysd/actionlint#610)
- Fix an unassigned variable false positive from shellcheck by disabling SC2153 rule. (rhysd/actionlint#573)
- Reduce the number of memory allocations on resolving anchors.
- Update the popular actions data set to the latest.
- Update Go dependencies to the latest.
- Remove legacy Homebrew formula in rhysd/actionlint repository in favor of the [cask package]. Note that this change does not affect Homebrew's official formula.
- Add a link to the release page of the version in the [playground].

[Changes][v1.7.11]

<a id="v1.7.10"></a>

## [v1.7.10](https://github.com/rhysd/actionlint/releases/tag/v1.7.10) - 2025-12-30

- Support [YAML anchors and aliases] (`&anchor` and `*anchor`) in workflow files. In addition to parsing YAML anchors correctly, actionlint checks unused and undefined anchors. See the [document] for more details. (rhysd/actionlint#133, thanks [@srz-zumix] for the initial implementation at rhysd/actionlint#568 and [@alexaandru] for trying another approach at rhysd/actionlint#557)

  ```yaml
  jobs:
    test:
      runs-on: ubuntu-latest
      services:
        nginx:
          image: nginx:latest
          credentials: &credentials
            username: ${{ secrets.user }}
            password: ${{ secrets.password }}
      steps:
        - run: ./download.sh
          # OK: Valid alias to &credentials
          env: *credentials
        - run: ./check.sh
          # ERROR: Undefined anchor 'credential'
          env: *credential
        - run: ./upload.sh
          # ERROR: Unused anchor 'credentials'
          env: &credentials
  ```

- Remove support for `*-xl` macOS runner labels because they were [dropped]. (rhysd/actionlint#592, thanks [@muzimuzhi])
- Remove support for the macOS 13 runner labels because they were [dropped on Dec 4, 2025]. (rhysd/actionlint#593, thanks [@muzimuzhi])
  - `macos-13`
  - `macos-13-large`
  - `macos-13-xlarge`
- Increase the maximum number of inputs in the `workflow_dispatch` event from 10 to 25 because the limitation [was recently relaxed]. (rhysd/actionlint#598, thanks [@Haegi])
- Support [`artifact-metadata` permission] for workflow permissions. (rhysd/actionlint#602, thanks [@martincostello])
- Detect more complicated constants at `if:` conditions as error. See the [rule document] for more details.
- Refactor the workflow parser with [Go iterators]. This slightly improves the performance and memory usage.
- Fix parsing extra `{` and `}` characters in format string of `format()` function call. For example v1.7.9 didn't parse `"{{0} {1} {2}}"` correctly.
- Detect an invalid value at `type` in workflow call inputs as error.
- Report [YAML merge key] `<<` as error because GitHub Actions doesn't support the syntax.
- Check available contexts in expressions at `jobs.<job_id>.snapshot.if`.

  ```yaml
  snapshot:
    image-name: my-custom-image
    # ERROR: `env` context is not allowed here
    if: ${{ env.USE_SNAPSHOT == 'true' }}
  ```

- Fix the instruction to install actionlint with `mise` in the installation document. (rhysd/actionlint#591, thanks [@risu729])
- Update the popular actions data set to the latest to include new major versions of the actions.

[Changes][v1.7.10]

<a id="v1.7.9"></a>

## [v1.7.9](https://github.com/rhysd/actionlint/releases/tag/v1.7.9) - 2025-11-21

- Add support for [`ubuntu-slim` runner] label. (rhysd/actionlint#585, thanks [@cestorer])
- Check input deprecation in action by checking [`deprecationMessage` property]. Using a deprecated input is reported as error if it is not marked as `required`. See [the document] for more details. (rhysd/actionlint#580)

  ```yaml
  - uses: reviewdog/action-actionlint@v1
    with:
      # ERROR: Using a deprecated input
      fail_on_error: true
  ```

- Add support for the [Custom images] feature.
  - Support [`image_version` workflow trigger].

    ```yaml
    on:
      image_version:
        names:
          - "MyNewImage"
          - "MyOtherImage"
        versions:
          - 1.*
          - 2.*
    ```

  - Support [`jobs.<job_id>.snapshot` syntax]. To make actionlint recognize your own image generation runner, use [`self-hosted-runner.labels` config].

    ```yaml
    jobs:
      build:
        runs-on: my-image-generation-runner
        snapshot:
          image-name: my-custom-image
          version: 2.*
    ```

- Report constant conditions at `if:` like `if: true` as error. Only very simple expressions like `true` or `false` are detected for now. See the [document][document-2] for more details.
- Check unexpected keys in inputs in [action metadata].

  ```yaml
  inputs:
    some_input:
      # Error: `type` is not supported for inputs in action metadata
      type: boolean
  ```

- Fix some invalid permissions are not reported as error in `id-token` and `models` scopes. (rhysd/actionlint#582, thanks [@holtkampjs])
- Fix `args` and `entrypoint` inputs are not recognized at `uses:` when it's not a Docker action. (rhysd/actionlint#550)
- Set correct column in source position of YAML parse error.
- Fix `credentials` cannot be configured with `${{ }}`. (rhysd/actionlint#590)
- Improve messages in syntax errors on parsing steps (`run:` and `uses:`). Available keys suggestion is now more accurate and unexpected keys are detected more accurately.
- Fix the order of errors can be non-deterministic when multiple errors are caused at the same source positions.
- Improve error messages showing suggestions on detecting invalid permissions.
- Add instruction for installing actionlint with [mise package manager]. (rhysd/actionlint#589, thanks [@jylenhof])
- Fix outdated URLs in the document.
- Add new [`actionlint.AllContexts` map constant] in Go API that contains the information about all context availability.
- Update popular actions data set to the latest with several major versions of actions and the following new actions.
  - `anthropics/claude-code-action`
  - `openai/codex-action`
  - `google-github-actions/run-gemini-cli`
- Add `make cov` task to easily generate a code coverage report.
- Make installing the formula version of `actionlint` pacakge from tap of this repository with Homebrew a hard error. Install the cask version instead following the instruction in the error message.

[Changes][v1.7.9]

<a id="v1.7.8"></a>

## [v1.7.8](https://github.com/rhysd/actionlint/releases/tag/v1.7.8) - 2025-10-11

- Support `models` permission in `permissions` section. (rhysd/actionlint#531, thanks [@muzimuzhi])
- Support [`job.check_run_id` property]. (rhysd/actionlint#576, thanks [@muzimuzhi] for fixing the type at rhysd/actionlint#577)
- Support `node24` runtime at `using` section in action metadata. (rhysd/actionlint#561, thanks [@salmanmkc])
- Add support for the following runner labels.
  - [`macos-26` and `macos-26-xlarge`] (rhysd/actionlint#572, thanks [@muzimuzhi])
  - [`macos-15`] (rhysd/actionlint#572, thanks [@muzimuzhi])
- Drop support for the following runner labels which are no longer supported by GitHub.
  - [`ubuntu-20.04`] (rhysd/actionlint#534, thanks [@shogo82148])
  - [`windows-2019`] (rhysd/actionlint#572, thanks [@muzimuzhi])
- Support [`deprecationMessage`] in action inputs metadata. (rhysd/actionlint#540, thanks [@saansh45])
- Support [`windows-11-arm` runner]. (rhysd/actionlint#542, thanks [@trim21])
- Handle `ubuntu-latest` runner label as `ubuntu-24.04` and `macos-latest` runner label as `macos-15`.
- Report mixing Intel Mac labels and Arm Mac labels as error.
- Add new types to `issues` and `pull_request_target` webhooks.
- Update the popular actions data set to the latest and add more actions to it. (thanks [@sethvargo] for fixing the `go generate` scripts)
  - `actions/create-github-app-token`
  - `actions/attest-sbom`
  - `actions/ai-inference`
  - `peter-evans/create-or-update-comment`
  - `release-drafter/release-drafter`
  - `SamKirkland/FTP-Deploy-Action`
- Fix the version value in `actionlint -version` output can be empty.
- Fix outdated URL links in some error messages and documents.
- [Homebrew formula in this repository] is deprecated and [Homebrew cask] is newly added instead because [GoReleaser no longer supports Homebrew formula update]. Note that Homebrew's official `actionlint` formula is still maintained. Please read the [documentation][documentation-2] for more details.
- Drop support for Go 1.23 and earlier because they are no longer maintained officially. Go 1.24 and later are supported to build actionlint.
- Replace [`go-yaml/yaml@v3`] package with [`yaml/go-yaml@v4`] package. `go-yaml/yaml` was used for parsing workflow files however it was unmaintained. `yaml/go-yaml` is a successor of the library officially maintained by YAML organization. (rhysd/actionlint#575)
- Improve error messages on parsing workflow and action metadata files.

[Changes][v1.7.8]

<a id="v1.7.7"></a>

## [v1.7.7](https://github.com/rhysd/actionlint/releases/tag/v1.7.7) - 2025-01-19

- Support runner labels for [Linux arm64 hosted runners]. (rhysd/actionlint#503, rhysd/actionlint#504, thanks [@martincostello])
  - `ubuntu-24.04-arm`
  - `ubuntu-22.04-arm`
- Update Go dependencies to the latest.
- Update the popular actions data set to the latest.
- Add Linux arm64 job to our CI workflow. Now actionlint is tested on the platform. (rhysd/actionlint#507, thanks [@cclauss])

[Changes][v1.7.7]

<a id="v1.7.6"></a>

## [v1.7.6](https://github.com/rhysd/actionlint/releases/tag/v1.7.6) - 2025-01-04

- Fix using contexts at specific workflow keys is incorrectly reported as not allowed. Affected workflow keys are as follows. (rhysd/actionlint#495, rhysd/actionlint#497, rhysd/actionlint#498, rhysd/actionlint#500)
  - `jobs.<job_id>.steps.with.args`
  - `jobs.<job_id>.steps.with.entrypoint`
  - `jobs.<job_id>.services.<service_id>.env`
- Update Go dependencies to the latest.

[Changes][v1.7.6]

<a id="v1.7.5"></a>

## [v1.7.5](https://github.com/rhysd/actionlint/releases/tag/v1.7.5) - 2024-12-28

- Strictly check available contexts in `${{ }}` placeholders following the ['Context availability' table] in the official document.
  - For example, `jobs.<job_id>.defaults.run.shell` allows `env` context but `shell` workflow keys in other places allow no context.

    ```yaml
    defaults:
      run:
        # ERROR: No context is available here
        shell: ${{ env.SHELL }}

    jobs:
      test:
        runs-on: ubuntu-latest
        defaults:
          run:
            # OK: 'env' context is available here
            shell: ${{ env.SHELL }}
        steps:
          - run: echo hello
            # ERROR: No context is available here
            shell: ${{ env.SHELL}}
    ```

- Check a string literal passed to `fromJSON()` call. This pattern is [popular] to create array or object constants because GitHub Actions does not provide the literal syntax for them. See the [document][document-3] for more details. (rhysd/actionlint#464)

  ```yaml
  jobs:
    test:
      # ERROR: Key 'mac' does not exist in the object returned by the fromJSON()
      runs-on: ${{ fromJSON('{"win":"windows-latest","linux":"ubuntul-latest"}')['mac'] }}
      steps:
        - run: echo This is a special branch!
          # ERROR: Broken JSON string passed to fromJSON.
          if: contains(fromJSON('["main","release","dev"'), github.ref_name)
  ```

- Allow passing command arguments to `-shellcheck` argument. (rhysd/actionlint#483, thanks [@anuraaga])
  - This is useful when you want to use alternative build of shellcheck like [go-shellcheck].

    ```sh
    actionlint -shellcheck="go run github.com/wasilibs/go-shellcheck/cmd/shellcheck@latest"
    ```

- Support undocumented `repository_visibility`, `artifact_cache_size_limit`, `step_summary`, `output`, `state` properties in `github` context. (rhysd/actionlint#489, thanks [@rasa] for adding `repository_visibility` property)
- Remove `macos-12` runner label from known labels because it was [dropped][dropped-2] from GitHub-hosted runners on Dec. 3 and is no longer available.
- Add `windows-2025` runner label to the known labels. The runner is in [public preview]. (rhysd/actionlint#491, thanks [@ericcornelissen])
- Add `black` to the list of colors for `branding.color` action metadata. (rhysd/actionlint#485, thanks [@eifinger])
- Add `table` to the list of icons for `branding.icon` action metadata.
- Fix parsing escaped `{` in `format()` function call's first argument.
- Fix the incorrect `join()` function overload. `join(s1: string, s2: string)` was wrongly accepted.
- Update popular actions data set to the latest.
  - Add `download-artifact/v3-node20` to the data set. (rhysd/actionlint#468)
  - Fix missing the `reviewdog/action-hadolint@v1` action input. (rhysd/actionlint#487, thanks [@mi-wada])
- Link to the documents of the stable version in actionlint `man` page and `-help` output.
- Refactor `LintStdin()` API example and some unit tests. (rhysd/actionlint#472, rhysd/actionlint#475, thanks [@alexandear])
- Improve the configuration example in `actionlint.yaml` document to explain glob patterns for `paths`. (rhysd/actionlint#481)

[Changes][v1.7.5]

<a id="v1.7.4"></a>

## [v1.7.4](https://github.com/rhysd/actionlint/releases/tag/v1.7.4) - 2024-11-04

- Disallow the usage of popular actions that run on `node16` runner. The `node16` runner [will reach the end of life on November 12].
  - In case of the error, please update your actions to the latest version so that they run on the latest `node20` runner.
  - If you're using self-hosted runner and you cannot upgrade your runner to `node20` soon, please consider to ignore the error by the `paths` configuration described below.
  - If you're using `actions/upload-artifact@v3` and `actions/download-artifact@v3` on GHES, please replace them with `actions/upload-artifact@v3-node20` and `actions/download-artifact@v3-node20`. (rhysd/actionlint#468)
- Provide the configuration for ignoring errors by regular expressions in `actionlint.yml` (or `actionlint.yaml`). Please see the [document][document-4] for more details. (rhysd/actionlint#217, rhysd/actionlint#342)
  - The `paths` is a mapping from the file path glob pattern to the corresponding configuration. The `ignore` configuration is a list of regular expressions to match error messages (similar to the `-ignore` command line option).

    ```yaml
    paths:
      # This pattern matches any YAML file under the '.github/workflows/' directory.
      .github/workflows/**/*.yaml:
        ignore:
          # Ignore the specific error from shellcheck
          - "shellcheck reported issue in this script: SC2086:.+"
      # This pattern only matches '.github/workflows/release.yaml' file.
      .github/workflows/release.yaml:
        ignore:
          # Ignore errors from the old runner check. This may be useful for (outdated) self-hosted runner environment.
          - 'the runner of ".+" action is too old to run on GitHub Actions'
    ```

  - This configuration was not implemented initially because I wanted to keep the configuration as minimal as possible. However, due to several requests for it, the configuration has now been added.
- Untrusted inputs check is safely skipped inside specific function calls. (rhysd/actionlint#459, thanks [@IlyaGulya])
  - For example, the following step contains the untrusted input `github.head_ref`, but it is safe because it's passed to the `contains()` argument.

    ```yaml
    - run: echo "is_release_branch=${{ contains(github.head_ref, 'release') }}" >> "$GITHUB_OUTPUT"
    ```

  - For more details, please read the [rule document][rule document-2].
- Recognize `gcr.io` and `gcr.dev` as the correct container registry hosts. (rhysd/actionlint#463, thanks [@takaidohigasi])
  - Note that it is recommended explicitly specifying the scheme like `docker://gcr.io/...`.
- Remove `macos-x.0` runner labels which are no longer available. (rhysd/actionlint#452)
- Disable shellcheck [`SC2043`] rule because it can cause false positives on checking `run:`. (rhysd/actionlint#355)
  - The [rule document][rule document-3] was updated as well. (rhysd/actionlint#466, thanks [@risu729])
- Fix the error message was not deterministic when detecting cycles in `needs` dependencies.
- Fix the check for `format()` function was not applied when the function name contains upper case like `Format()`. Note that function names in `${{ }}` placeholders are case-insensitive.
- Update the popular actions data set to the latest.
  - This includes the [new `ref` and `commit` outputs] of `actions/checkout`.
- Add [`actions/cache/save`] and [`actions/cache/restore`] to the popular actions data set.
- Links in the [README.md] now point to the document of the latest version tag instead of HEAD of `main` branch.
- Add [`Linter.LintStdin`] method dedicated to linting STDIN instead of handling STDIN in `Command`.
- (Dev) Add new [`check-checks` script] to maintain the ['Checks' document]. It automatically updates the outputs and playground links for example inputs in the document. It also checks the document is up-to-date on CI. Please read the [document][document-5] for more details.

[Documentation][Documentation-3]

[Changes][v1.7.4]

<a id="v1.7.3"></a>

## [v1.7.3](https://github.com/rhysd/actionlint/releases/tag/v1.7.3) - 2024-09-29

- Remove `macos-11` runner labels because [macOS 11 runner was dropped on 6/28/2024]. (rhysd/actionlint#451, thanks [@muzimuzhi])
- Support `macos-15`, `macos-15-large`, and `macos-15-xlarge` runner labels. The macOS 15 runner is not globally available yet, but [they are available in beta]. (rhysd/actionlint#453, thanks [@muzimuzhi])
- Release artifact includes checksums for the released binaries. The file name is `actionlint_{version}_checksums.txt`. (rhysd/actionlint#449)
  - For example, the checksums for v1.7.3 can be found [here].
- Fix `download-path` output is missing in `actions/download-artifact@v3` action. (rhysd/actionlint#442)
  - Note that the latest version `actions/download-artifact@v4` was not affected by this issue.
- Support Go 1.23.

[Documentation][Documentation-4]

[Changes][v1.7.3]

<a id="v1.7.2"></a>

## [v1.7.2](https://github.com/rhysd/actionlint/releases/tag/v1.7.2) - 2024-09-23

- Fix child processes to run in parallel.
- Update the popular actions data set to the latest. (rhysd/actionlint#442, rhysd/actionlint#445, rhysd/actionlint#446, rhysd/actionlint#447, thanks [@maikelvdh])
- Add support for checking branch filters on [`merge_group` event]. (rhysd/actionlint#448, thanks [@muzimuzhi])
- [The playground] now supports both light and dark modes and automatically applies the system's theme.
- Fix releasing a failure on making a new winget package. (rhysd/actionlint#438, thanks [@vedantmgoyal9])

[Changes][v1.7.2]

<a id="v1.7.1"></a>

## [v1.7.1](https://github.com/rhysd/actionlint/releases/tag/v1.7.1) - 2024-05-28

- Support `ubuntu-24.04` runner label, which was [recently introduced as beta]. (rhysd/actionlint#425, thanks [@bitcoin-tools])
- Remove the support for `macos-10` runner label which was [officially dropped about 2 years ago].
- Remove the support for `windows-2016` runner label which was [officially dropped about 2 years ago][officially dropped about 2 years ago-2].
- Document URLs used in help output and links in the playground prefer specific version tag rather than `main` branch. For example,
  - Before: <https://github.com/rhysd/actionlint/tree/main/docs>
  - After: <https://github.com/rhysd/actionlint/tree/v1.7.1/docs>
- Fix actionlint wrongly reports an error when using `ghcr.io` or `docker.io` at `image` field of action metadata file of Docker action without `docker://` scheme. (rhysd/actionlint#428)

  ```yaml
  runs:
    using: "docker"
    # This should be OK
    image: "ghcr.io/user/repo:latest"
  ```

- Fix checking `preactjs/compressed-size-action@v2` usage caused a false positive. (rhysd/actionlint#422)
- Fix an error message when invalid escaping is found in globs.
- The design of the [playground page] is overhauled following the upgrade of bulma package to v1.
  - Current actionlint version is shown in the heading.
  - The color theme is changed to the official dark theme.
  - The list of useful links is added to the bottom of the page as 'Resources' section.

[Changes][v1.7.1]

<a id="v1.7.0"></a>

## [v1.7.0](https://github.com/rhysd/actionlint/releases/tag/v1.7.0) - 2024-05-08

- From this version, actionlint starts to check action metadata file `action.yml` (or `action.yaml`). At this point, only very basic checks are implemented and contents of `steps:` are not checked yet.
  - It checks properties under `runs:` section (e.g. `main:` can be specified when it is a JavaScript action), `branding:` properties, and so on.

    ```yaml
    name: "My action"
    author: "..."
    # ERROR: 'description' section is missing

    branding:
      # ERROR: Invalid icon name
      icon: dog

    runs:
      # ERROR: Node.js runtime version is too old
      using: "node12"
      # ERROR: The source file being run by this action does not exist
      main: "this-file-does-not-exist.js"
      # ERROR: 'env' configuration is only allowed for Docker actions
      env:
        SOME_VAR: SOME_VALUE
    ```

  - actionlint still focuses on checking workflow files. So there is no way to directly specify `action.yml` as an argument of `actionlint` command. actionlint checks all local actions which are used by given workflows. If you want to use actionlint for your action development, prepare a test/example workflow which uses your action, and check it with actionlint instead.
  - Checks for `steps:` contents are planned to be implemented. Since several differences are expected between `steps:` in workflow file and `steps:` in action metadata file (e.g. available contexts), the implementation is delayed to later version. And the current implementation of action metadata parser is ad hoc. I'm planning a large refactorying and breaking changes Go API around it are expected.
- Add `runner.environment` property. (rhysd/actionlint#412)

  ```yaml
  - run: echo 'Run by GitHub-hosted runner'
    if: runner.environment == 'github-hosted'
  ```

- Using outdated popular actions is now detected at error. See [the document][the document-2] for more details.
  - Here 'outdated' means actions which use runtimes no longer supported by GitHub-hosted runners such as `node12`.

    ```yaml
    # ERROR: actions/checkout@v2 is using the outdated runner 'node12'
    - uses: actions/checkout@v2
    ```

- Support `attestations` permission which was [recently added to GitHub Actions as beta]. (rhysd/actionlint#418, thanks [@bdehamer])

  ```yaml
  permissions:
    id-token: write
    contents: read
    attestations: write
  ```

- Check comparison expressions more strictly. Arbitrary types of operands can be compared as [the official document] explains. However, comparisons between some types are actually meaningless because the values are converted to numbers implicitly. actionlint catches such meaningless comparisons as errors. Please see [the check document] for more details.

  ```yaml
  on:
    workflow_call:
      inputs:
        timeout:
          type: boolean

  jobs:
    test:
      runs-on: ubuntu-latest
      steps:
        - run: echo 'called!'
          # ERROR: Comparing string to object is always evaluated to false
          if: ${{ github.event == 'workflow_call' }}
        - run: echo 'timeout is too long'
          # ERROR: Comparing boolean value with `>` doesn't make sense
          if: ${{ inputs.timeout > 60 }}
  ```

- Follow the update that `macos-latest` is now an alias to `macos-14` runner.
- Support a custom python shell by `pyflakes` rule.
- Add workaround actionlint reports that `dorny/paths-filter`'s `predicate-quantifier` input is not defined. (rhysd/actionlint#416)
- Fix the type of a conditional expression by comparison operators is wider than expected by implementing type narrowing. (rhysd/actionlint#384)
  - For example, the type of following expression should be `number` but it was actually `string | number` and actionlint complained that `timeout-minutes` must take a number value.

    ```yaml
    timeout-minutes: ${{ env.FOO && 10 || 60 }}
    ```

- Fix `${{ }}` placeholder is not available at `jobs.<job_id>.services`. (rhysd/actionlint#402)

  ```yaml
  jobs:
    test:
      services: ${{ fromJSON('...') }}
      runs-on: ubuntu-latest
      steps:
        - run: ...
  ```

- Do not check outputs of `google-github-actions/get-secretmanager-secrets` because this action sets outputs dynamically. (rhysd/actionlint#404)
- Fix `defaults.run` is ignored on detecting the shell used in `run:`. (rhysd/actionlint#409)

  ```yaml
  defaults:
    run:
      shell: pwsh
  jobs:
    test:
      runs-on: ubuntu-latest
      steps:
        # This was wrongly detected as bash script
        - run: $Env:FOO = "FOO"
  ```

- Fix parsing a syntax error reported from pyflakes when checking a Python script in `run:`. (rhysd/actionlint#411)

  ```yaml
  - run: print(
    shell: python
  ```

- Skip checking `exclude:` items in `matrix:` when they are constructed from `${{ }}` dynamically. (rhysd/actionlint#414)

  ```yaml
  matrix:
    foo: ["a", "b"]
    exclude:
      # actionlint complained this value didn't exist in matrix combinations
      - foo: ${{ env.EXCLUDE_FOO }}
  ```

- Fix checking `exclude:` items when `${{ }}` is used in nested arrays at matrix items.

  ```yaml
  matrix:
    foo:
      - ["${{ fromJSON('...') }}"]
    exclude:
      # actionlint complained this value didn't match to any matrix combinations
      - foo: ["foo"]
  ```

- Update popular actions data set. New major versions are added and the following actions are newly added.
  - `peaceiris/actions-hugo`
  - `actions/attest-build-provenance`
  - `actions/add-to-project`
  - `octokit/graphql-action`
- Update Go dependencies to the latest.
- Reduce the size of `actionlint` executable by removing redundant data from popular actions data set.
  - x86_64 executable binary size was reduced from 6.9MB to 6.7MB (2.9% smaller).
  - Wasm binary size was reduced from 9.4MB to 8.9MB (5.3% smaller).
- Describe how to [integrate actionlint to Pulsar Edit] in [the document][the document-3]. (rhysd/actionlint#408, thanks [@mschuchard])
- Update outdated action versions in the usage document. (rhysd/actionlint#413, thanks [@naglis])

[Changes][v1.7.0]

<a id="v1.6.27"></a>

## [v1.6.27](https://github.com/rhysd/actionlint/releases/tag/v1.6.27) - 2024-02-24

- Add macOS 14 runner labels for [Apple Silicon support]. The following labels are added. (thanks [@harryzcy], rhysd/actionlint#392)
  - `macos-14`
  - `macos-14-xlarge`
  - `macos-14-large`
- Remove `ubuntu-18.04` runner label from runners list since [it is no longer supported]. (rhysd/actionlint#363)
- Allow glob patterns in `self-hosted-runner.labels` configuration. For example, the following configuration defines any runner labels prefixed with `private-linux-`. (thanks [@kishaningithub], rhysd/actionlint#378)

  ```yaml
  self-hosted-runner:
    labels:
      - private-linux-*
  ```

- Fix a race condition bug when `-format` option is used for linting multiple workflow files. Thanks [@ReinAchten-TomTom] for your help on the investigation. (rhysd/actionlint#370)
- Fix a race condition due to conflicts between some goroutine which starts to run shellcheck process and other goroutine which starts to wait until all processes finish.
- The popular actions data set was updated to the latest and the following actions were newly added. (thanks [@jmarshall], rhysd/actionlint#380)
  - `google-github-actions/auth`
  - `google-github-actions/get-secretmanager-secrets`
  - `google-github-actions/setup-gcloud`
  - `google-github-actions/upload-cloud-storage`
  - `pulumi/actions`
  - `pypa/gh-action-pypi-publish`
- Add support for larger runner labels. The following labels are added. (thanks [@therealdwright], rhysd/actionlint#371)
  - `windows-latest-8-cores`
  - `ubuntu-latest-4-cores`
  - `ubuntu-latest-8-cores`
  - `ubuntu-latest-16-cores`
- The following WebHook types are supported for `pull_request` event.
  - `enqueued`
  - `dequeued`
  - `milestoned`
  - `demilestoned`
- Explain how to control shellckeck behavior in the [shellcheck rule document]. Use `SHELLCHECK_OPTS` environment variable to pass arguments to shellcheck. See [the shellcheck's official document] for more details.

  ```text
  # Enable some optional rules
  SHELLCHECK_OPTS='--enable=avoid-nullary-conditions' actionlint
  # Disable some rules
  SHELLCHECK_OPTS='--exclude=SC2129' actionlint
  ```

- Explicitly specify `docker.io` host name in pre-commit hook. (thanks [@gotmax23], rhysd/actionlint#382)
- Explain how to report issues and send patches in [CONTRIBUTING.md].
- Fix the link to super-linter project. (thanks [@zkoppert], rhysd/actionlint#376)
- Add the instruction to install actionlint via the Arch Linux's official repository. (thanks [@sorairolake], rhysd/actionlint#381)
- Prefer fixed revisions in the pre-commit usage. (thanks [@corneliusroemer], rhysd/actionlint#354)
- Add instructions to use actionlint with Emacs. (thanks [@tirimia], rhysd/actionlint#341)
- Add instructions to use actionlint with Vim and Neovim text editors.
- Add [`actionlint.RuleBase.Config`] method to get the actionlint configuration passed to rules. (thanks [@hugo-syn], rhysd/actionlint#387)
- Add [`actionlint.ContainsExpression`] function to check if the given string contains `${{ }}` placeholders or not. (thanks [@hugo-syn], rhysd/actionlint#388)
- Support Go 1.22 and set the minimum supported Go version to 1.18 for `x/sys` package.
- Update Go dependencies to the latest.

[Changes][v1.6.27]

<a id="v1.6.26"></a>

## [v1.6.26](https://github.com/rhysd/actionlint/releases/tag/v1.6.26) - 2023-09-18

- Several template fields and template actions were added. All fields and actions are listed in [the document][the document-4]. Please read it for more details. (rhysd/actionlint#311)
  - By these additions, now actionlint can output the result in [the SARIF format]. SARIF is a format for the output of static analysis tools used by [GitHub CodeQL]. [the example Go template] to format actionlint output in SARIF.

    ```sh
    actionlint -format "$(cat /path/to/sarif_template.txt)" >output.json
    ```

  - `allKinds` returns the kinds (lint rules) information as an array. You can include what lint rules are defined in the command output.
  - `toPascalCase` converts snake case (`foo_bar`) or kebab case (`foo-bar`) into pascal case (`FooBar`).
- Report an error when the condition at `if:` is always evaluated to true. See [the check document][the check document-2] to know more details. (rhysd/actionlint#272)

  ```yaml
  # ERROR: All the following `if:` conditions are always evaluated to true
  - run: echo 'Commit is pushed'
    if: |
      ${{ github.event_name == 'push' }}
  - run: echo 'Commit is pushed'
    if: "${{ github.event_name == 'push' }} "
  - run: echo 'Commit is pushed to main'
    if: ${{ github.event_name == 'push' }} && ${{ github.ref_name == 'main' }}
  ```

- Fix actionlint didn't understand `${{ }}` placeholders in environment variable names. (rhysd/actionlint#312)

  ```yaml
  env:
    "${{ steps.x.outputs.value }}": "..."
  ```

- Fix type of matrix row when some expression is assigned to it with `${{ }}` (rhysd/actionlint#285)

  ```yaml
  strategy:
    matrix:
      test:
        # Matrix rows are assigned from JSON string
        - ${{ fromJson(inputs.matrix) }}
  steps:
    - run: echo ${{ matrix.test.foo.bar }}
  ```

- Fix checking `exclude` of matrix was incorrect when some matrix row is dynamically constructed with `${{ }}`. (rhysd/actionlint#261)

  ```yaml
  strategy:
    matrix:
      build-type:
        - debug
        - ${{ fromJson(inputs.custom-build-type) }}
      exclude:
        # 'release' is not listed in 'build-type' row, but it should not be reported as error
        # since the second row of 'build-type' is dynamically constructed with ${{ }}.
        - build-type: release
  ```

- Fix checking `exclude` of matrix was incorrect when object is nested at row of the matrix. (rhysd/actionlint#249)

  ```yaml
  matrix:
    os:
      - name: Ubuntu
        matrix: ubuntu
      - name: Windows
        matrix: windows
    arch:
      - name: ARM
        matrix: arm
      - name: Intel
        matrix: intel
    exclude:
      # This should exclude { os: { name: Windows, matrix: windows }, arch: {name: ARM, matrix: arm } }
      - os:
          matrix: windows
        arch:
          matrix: arm
  ```

- Fix data race when `actionlint.yml` config file is used by multiple goroutines to check multiple workflow files. (rhysd/actionlint#333)
- Check keys' case sensitivity. (rhysd/actionlint#302)

  ```yaml
  steps:
    # ERROR: 'run:' is correct
    - ruN: echo "hello"
  ```

- Add `number` as [input type of `workflow_dispatch` event]. (rhysd/actionlint#316)
- Check max number of inputs of `workflow_dispatch` event is 10.
- Check numbers at `timeout-minutes` and `max-parallel` are greater than zero.
- Add Go APIs to define a custom rule. Please read [the code example] to know the usage.
  - Make some [`RuleBase`] methods public which are useful to implement your own custom rule type. (thanks [@hugo-syn], rhysd/actionlint#327, rhysd/actionlint#331)
  - `OnRulesCreated` field is added to [`LinterOptions`] struct. You can modify applied rules with the hook (add your own rule, remove some rule, ...).
- Add `NewProject()` Go API to create a [`Project`] instance.
- Fix tests failed when sources are downloaded from `.tar.gz` link. (rhysd/actionlint#307)
- Improve [the pre-commit document] to explain all pre-commit hooks by this repository.
- Clarify the regular expression syntax of `-ignore` option is [RE2]. (rhysd/actionlint#320)
- Use ubuntu-latest runner to create winget release. (thanks [@sitiom], rhysd/actionlint#308)
- Update popular actions data set, available contexts, webhook types to the latest.
  - Fix typo in `watch` webhook's types (thanks [@suzuki-shunsuke], rhysd/actionlint#334)
  - Add `secret_source` property to [`github` context]. (thanks [@asml-mdroogle], rhysd/actionlint#339)
  - Many new major releases are added to the popular actions data set (including `actions/checkout@v4`).
- Use Go 1.21 to build release binaries.
- Update Go dependencies to the latest. (thanks [@harryzcy], rhysd/actionlint#322)

[Changes][v1.6.26]

<a id="v1.6.25"></a>

## [v1.6.25](https://github.com/rhysd/actionlint/releases/tag/v1.6.25) - 2023-06-15

- Parse new syntax at `runs-on:`. Now `runs-on:` can have `group:` and `labels:` configurations. Please read [the official document][the official document-2] for more details. (rhysd/actionlint#280)

  ```yaml
  runs-on:
    group: ubuntu-runners
    labels: ubuntu-20.04-16core
  ```

- Add support for macOS XL runners. `macos-latest-xl`, `macos-13-xl`, `macos-12-xl` labels are available at `runs-on:`. (rhysd/actionlint#299, thanks [@woa7])
- Find Git project directory from `-stdin-filename` command line argument. Even if the workflow content is passed via stdin, actionlint can recognize reusable workflows depended by the workflow using file path passed at `-stdin-filename` argument. (rhysd/actionlint#283)
- Fix order of errors is not deterministic when multiple errors happen at the same location (file name, line number, column number). It happens only when building actionlint with Go 1.20 or later.
- Fix type name of `watch` webhook.
- Fix type of matrix row (property of `matrix` context) when `${{ }}` is used in the row value. (rhysd/actionlint#294)
- Fix `go install ./...` doesn't work. (rhysd/actionlint#297)
- Update `actionlint` pre-commit hook to use Go toolchain. Now pre-commit automatically installs `actionlint` command so you don't need to install it manually. Note that this hook requires pre-commit v3.0.0 or later. For those who don't have Go toolchain, the previous hook is maintained as `actionlint-system` hook. Please read [the document][the document-5] to know the usage details. (rhysd/actionlint#301, thanks [@Freed-Wu] and [@dokempf])
- Update Go dependencies to the latest.
- Update npm dependencies for playground to the latest and fix optimizing Wasm binary with `wasm-opt`.
- Update popular actions data set. New major versions and new inputs of many popular actions are now supported like `sparse-checkout` input of `actions/checkout` action. (rhysd/actionlint#305)
- Fix outdated document for Problem Matchers. (rhysd/actionlint#289, thanks [@carlcsaposs-canonical])
- Fix outdated links in document for super-linter. (rhysd/actionlint#303, thanks [@gmacario])
- Automate releasing the Winget package with GitHub Actions. (rhysd/actionlint#276, rhysd/actionlint#293, thanks [@sitiom])

[Changes][v1.6.25]

<a id="v1.6.24"></a>

## [v1.6.24](https://github.com/rhysd/actionlint/releases/tag/v1.6.24) - 2023-04-04

- Add support for [configuration variables]. However actionlint doesn't know what variables are defined in the repository on GitHub. To notify them, [you need to configure your variables in your repository].

  ```yaml
  config-variables:
    - DEFAULT_RUNNER
    - DEFAULT_TIMEOUT
  ```

- Fix type error when `inputs` context is shared by multiple events. (rhysd/actionlint#263)
- Add document for [how to install actionlint with winget]. (rhysd/actionlint#267, thanks [@sitiom])
- Add document for [how to integrate actionlint to trunk.io]. (rhysd/actionlint#269, thanks [@dapirian])
- Add document for [how to install actionlint with Nix package manager]. (rhysd/actionlint#273, thanks [@diohabara])
- Update popular actions data set to the latest
- Add support for Go 1.20 and build release binaries with Go 1.20

[Changes][v1.6.24]

<a id="v1.6.23"></a>

## [v1.6.23](https://github.com/rhysd/actionlint/releases/tag/v1.6.23) - 2023-01-19

- Fix using [`vars` context] causes 'undefined context' error. This context is for ['Variables' feature] which was recently added to GitHub Actions. (rhysd/actionlint#260)

  ```yaml
  - name: Use variables
    run: |
      echo "repository variable : ${{ vars.REPOSITORY_VAR }}"
      echo "organization variable : ${{ vars.ORGANIZATION_VAR }}"
      echo "overridden variable : ${{ vars.OVERRIDE_VAR }}"
      echo "variable from shell environment : $env_var"
  ```

- Fix 'no property' error on accessing some `github` context's properties which were added recently. (rhysd/actionlint#259)
- Update popular actions data set and add some new actions to it
  - [actions/dependency-review-action]
  - [dtolnay/rust-toolchain]
- Playground is improved by making the right pane sticky. It is useful when many errors are reported. (rhysd/actionlint#253, thanks [@ericcornelissen])
- Update Go modules dependencies and playground dependencies

[Changes][v1.6.23]

<a id="v1.6.22"></a>

## [v1.6.22](https://github.com/rhysd/actionlint/releases/tag/v1.6.22) - 2022-11-01

- Detect deprecated workflow commands such as [`set-output` or `save-state`] and suggest the alternative. See [the document][the document-6] for more details. (rhysd/actionlint#234)

  ```yaml
  # ERROR: This format of 'set-output' workflow command was deprecated
  - run: echo '::set-output name=foo::bar'
  ```

- Fix that `${{ }}` expression at `on.workflow_call.inputs.<id>.default` caused an error. (rhysd/actionlint#235)

  ```yaml
  on:
    workflow_call:
      inputs:
        project:
          type: string
          # OK: The default value is generated dynamically
          default: ${{ github.event.repository.name }}
  ```

- Improve type of `inputs` context to grow gradually while checking inputs in `workflow_call` event.

  ```yaml
  on:
    workflow_call:
      inputs:
        input1:
          type: string
          # ERROR: `input2` is not defined yet
          default: ${{ inputs.input2 }}
        input2:
          type: string
          # OK: `input1` was already defined above
          default: ${{ inputs.input1 }}
  ```

- Check types of default values of workflow call inputs even if `${{ }}` expression is used.

  ```yaml
  on:
    workflow_call:
      inputs:
        input1:
          type: boolean
        input2:
          type: number
          # ERROR: Boolean value cannot be assigned to number
          default: ${{ inputs.input1 }}
  ```

- Fix the download script is broken since GHE server does not support the new `set-output` format yet. (rhysd/actionlint#240)
- Replace the deprecated `set-output` workflow command in our own workflows. (rhysd/actionlint#239, thanks [@Mrtenz])
- Popular actions data set was updated to the latest as usual.

[Changes][v1.6.22]

<a id="v1.6.21"></a>

## [v1.6.21](https://github.com/rhysd/actionlint/releases/tag/v1.6.21) - 2022-10-09

- [Check contexts availability]. Some contexts limit where they can be used. For example, `jobs.<job_id>.env` workflow key does not allow accessing `env` context, but `jobs.<job_id>.steps.env` allows. See [the official document][the official document-3] for the complete list of contexts availability. (rhysd/actionlint#180)

  ```yaml
  ...

  env:
    TOPLEVEL: ...

  jobs:
    test:
      runs-on: ubuntu-latest
      env:
        # ERROR: 'env' context is not available here
        JOB_LEVEL: ${{ env.TOPLEVEL }}
      steps:
        - env:
            # OK: 'env' context is available here
            STEP_LEVEL: ${{ env.TOPLEVEL }}
          ...
  ```

  actionlint reports the context is not available and what contexts are available as follows:

  ```text
  test.yaml:11:22: context "env" is not allowed here. available contexts are "github", "inputs", "matrix", "needs", "secrets", "strategy". see https://docs.github.com/en/actions/learn-github-actions/contexts#context-availability for more details [expression]
     |
  11 |       JOB_LEVEL: ${{ env.TOPLEVEL }}
     |                      ^~~~~~~~~~~~
  ```

- [Check special functions availability]. Some functions limit where they can be used. For example, status functions like `success()` or `failure()` are only available in conditions of `if:`. See [the official document][the official document-3] for the complete list of special functions availability. (rhysd/actionlint#214)

  ```yaml
  ...

  steps:
    # ERROR: 'success()' function is not available here
    - run: echo 'Success? ${{ success() }}'
      # OK: 'success()' function is available here
      if: success()
  ```

  actionlint reports `success()` is not available and where the function is available as follows:

  ```text
  test.yaml:8:33: calling function "success" is not allowed here. "success" is only available in "jobs.<job_id>.if", "jobs.<job_id>.steps.if". see https://docs.github.com/en/actions/learn-github-actions/contexts#context-availability for more details [expression]
    |
  8 |       - run: echo 'Success? ${{ success() }}'
    |                                 ^~~~~~~~~
  ```

- Fix `inputs` context is not available in `run-name:` section. (rhysd/actionlint#223)
- Allow dynamic shell configuration like `shell: ${{ env.SHELL }}`.
- Fix no error is reported when `on:` does not exist at toplevel. (rhysd/actionlint#232)
- Fix an error position is not correct when the error happens at root node of workflow AST.
- Fix an incorrect empty event is parsed when `on:` section is empty.
- Fix the error message when parsing an unexpected key on toplevel. (thanks [@norwd], rhysd/actionlint#231)
- Add `in_progress` type to `workflow_run` webhook event trigger.
- Describe [the actionlint extension] for [Nova.app] in [the usage document]. (thanks [@jbergstroem], rhysd/actionlint#222)
- Note [Super-Linter] uses a different place for configuration file. (thanks [@per-oestergaard], rhysd/actionlint#227)
- Add `actions/setup-dotnet@v3` to popular actions data set.
- [`generate-availability` script] was created to scrape the information about contexts and special functions availability from the official document. The information can be used through [`actionlint.WorkflowKeyAvailability()`] Go API. This script is run once a week on CI to keep the information up-to-date.

[Changes][v1.6.21]

<a id="v1.6.20"></a>

## [v1.6.20](https://github.com/rhysd/actionlint/releases/tag/v1.6.20) - 2022-09-30

- Support `run-name` which [GitHub introduced recently]. It is a name of workflow run dynamically configured. See [the official document][the official document-4] for more details. (rhysd/actionlint#220)

  ```yaml
  on: push
  run-name: Deploy by @${{ github.actor }}

  jobs:
    ...
  ```

- Add `end_column` property to JSON representation of error. The property indicates a column of the end position of `^~~~~~~` indicator in snippet. Note that `end_column` is equal to `column` when the indicator cannot be shown. (rhysd/actionlint#219)

  ```sh
  $ actionlint -format '{{json .}}' test.yaml | jq
  [
    {
      "message": "property \"unknown_prop\" is not defined in object type {arch: string; debug: string; name: string; os: string; temp: string; tool_cache: string; workspace: string}",
      "filepath": "test.yaml",
      "line": 7,
      "column": 23,
      "kind": "expression",
      "snippet": "      - run: echo ${{ runner.unknown_prop }}\n                      ^~~~~~~~~~~~~~~~~~~",
      "end_column": 41
    }
  ]
  ```

- Overhaul the workflow parser to parse workflow keys in case-insensitive. This is a work derived from the fix of rhysd/actionlint#216. Now the parser parses all workflow keys in case-insensitive way correctly. Note that permission names at `permissions:` are exceptionally case-sensitive.
  - This fixes properties of `inputs` for `workflow_dispatch` were not case-insensitive.
  - This fixes inputs and outputs of local actions were not handled in case-insensitive way.
- Update popular actions data set. `actions/stale@v6` was newly added.

[Changes][v1.6.20]

<a id="v1.6.19"></a>

## [v1.6.19](https://github.com/rhysd/actionlint/releases/tag/v1.6.19) - 2022-09-22

- Fix inputs, outputs, and secrets of reusable workflow should be case-insensitive. (rhysd/actionlint#216)

  ```yaml
  # .github/workflows/reusable.yaml
  on:
    workflow_call:
      inputs:
        INPUT_UPPER:
          type: string
        input_lower:
          type: string
      secrets:
        SECRET_UPPER:
        secret_lower:
  ...

  # .github/workflows/test.yaml
  ...

  jobs:
    caller:
      uses: ./.github/workflows/reusable.yaml
      # Inputs and secrets are case-insensitive. So all the followings should be OK
      with:
        input_upper: ...
        INPUT_LOWER: ...
      secrets:
        secret_upper: ...
        SECRET_LOWER: ...
  ```

- Describe [how to install specific version of `actionlint` binary with the download script]. (rhysd/actionlint#218)

[Changes][v1.6.19]

<a id="v1.6.18"></a>

## [v1.6.18](https://github.com/rhysd/actionlint/releases/tag/v1.6.18) - 2022-09-17

- This release much enhances checks for local reusable workflow calls. Note that these checks are done for local reusable workflows (starting with `./`). (rhysd/actionlint#179).
  - Detect missing required inputs/secrets and undefined inputs/secrets at `jobs.<job_id>.with` and `jobs.<job_id>.secrets`. See [the document][the document-7] for more details.

    ```yaml
    # .github/workflows/reusable.yml
    on:
      workflow_call:
        inputs:
          name:
            type: string
            required: true
        secrets:
          password:
            required: true
    ...

    # .github/workflows/test.yml
    ...

    jobs:
      missing-required:
        uses: ./.github/workflows/reusable.yml
        with:
          # ERROR: Undefined input "user"
          user: rhysd
          # ERROR: Required input "name" is missing
        secrets:
          # ERROR: Undefined secret "credentials"
          credentials: my-token
          # ERROR: Required secret "password" is missing
    ```

  - Type check for reusable workflow inputs at `jobs.<job_id>.with`. Types are defined at `on.workflow_call.inputs.<name>.type` in reusable workflow. actionlint checks types of expressions in workflow calls. See [the document][the document-7] for more details.

    ```yaml
    # .github/workflows/reusable.yml
    on:
      workflow_call:
        inputs:
          id:
            type: number
          message:
            type: string
    ...

    # .github/workflows/test.yml
    ...

    jobs:
      type-checks:
        uses: ./.github/workflows/reusable.yml
        with:
          # ERROR: Cannot assign string value to number input. format() returns string value
          id: ${{ format('runner name is {0}', runner.name) }}
          # ERROR: Cannot assign null to string input. If you want to pass string "null", use ${{ 'null' }}
          message: null
    ```

  - Detect local reusable workflow which does not exist at `jobs.<job_id>.uses`. See [the document][the document-8] for more details.

    ```yaml
    jobs:
      test:
        # ERROR: This workflow file does not exist
        with: ./.github/workflows/does-not-exist.yml
    ```

  - Check `needs.<job_id>.outputs.<output_id>` in downstream jobs of workflow call jobs. The outputs object is now typed strictly based on `on.workflow_call.outputs.<name>` in the called reusable workflow. See [the document][the document-9] for more details.

    ```yaml
    # .github/workflows/get-build-info.yml
    on:
      workflow_call:
        outputs:
          version:
            value: ...
            description: version of software
    ...

    # .github/workflows/test.yml
    ...

    jobs:
      # This job's outputs object is typed as {version: string}
      get_build_info:
        uses: ./.github/workflows/get-build-info.yml
      downstream:
        needs: [get_build_info]
        runs-on: ubuntu-latest
        steps:
          # OK. `version` is defined in the reusable workflow
          - run: echo '${{ needs.get_build_info.outputs.version }}'
          # ERROR: `tag` is not defined in the reusable workflow
          - run: echo '${{ needs.get_build_info.outputs.tag }}'
    ```

- Add missing properties in contexts and improve types of some properties looking at [the official contexts document].
  - `github.action_status`
  - `runner.debug`
  - `services.<service_id>.ports`
- Fix `on.workflow_call.inputs.<name>.description` and `on.workflow_call.secrets.<name>.description` were incorrectly mandatory. They are actually optional.
- Report parse errors when parsing `action.yml` in local actions. They were ignored in previous versions.
- Sort the order of properties in an object type displayed in error message. In previous versions, actionlint sometimes displayed `{a: true, b: string}`, or it displayed `{b: string, a: true}` for the same object type. This randomness was caused by random iteration of map values in Go.
- Update popular actions data set to the latest.

[Changes][v1.6.18]

<a id="v1.6.17"></a>

## [v1.6.17](https://github.com/rhysd/actionlint/releases/tag/v1.6.17) - 2022-08-28

- Allow workflow calls are available in matrix jobs. See [the official announcement] for more details. (rhysd/actionlint#197)

  ```yaml
  jobs:
    ReusableMatrixJobForDeployment:
      strategy:
        matrix:
          target: [dev, stage, prod]
      uses: octocat/octo-repo/.github/workflows/deployment.yml@main
      with:
        target: ${{ matrix.target }}
  ```

- Allow nested workflow calls. See [the official announcement] for more details. (rhysd/actionlint#201)

  ```yaml
  on: workflow_call

  jobs:
    call-another-reusable:
      uses: path/to/another-reusable.yml@v1
  ```

- Fix job outputs should be passed to `needs.*.outputs` of only direct children. Until v1.6.16, they are passed to any downstream jobs. (rhysd/actionlint#151)

  ```yaml
  jobs:
    first:
      runs-on: ubuntu-latest
      outputs:
        first: "output from first job"
      steps:
        - run: echo 'first'

    second:
      needs: [first]
      runs-on: ubuntu-latest
      outputs:
        second: "output from second job"
      steps:
        - run: echo 'second'

    third:
      needs: [second]
      runs-on: ubuntu-latest
      steps:
        - run: echo '${{ toJSON(needs.second.outputs) }}'
        # ERROR: `needs.first` does not exist, but v1.6.16 reported no error
        - run: echo '${{ toJSON(needs.first.outputs) }}'
  ```

  When you need both `needs.first` and `needs.second`, add the both to `needs:`.

  ```yaml
  third:
    needs: [first, second]
    runs-on: ubuntu-latest
    steps:
      # OK
      - echo '${{ toJSON(needs.first.outputs) }}'
  ```

- Fix `}}` in string literals are detected as end marker of placeholder `${{ }}`. (rhysd/actionlint#205)

  ```yaml
  jobs:
    test:
      runs-on: ubuntu-latest
      strategy:
        # This caused an incorrect error until v1.6.16
        matrix: ${{ fromJSON('{"foo":{}}') }}
  ```

- Fix `working-directory:` should not be available with `uses:` in steps. `working-directory:` is only available with `run:`. (rhysd/actionlint#207)

  ```yaml
  steps:
    - uses: actions/checkout@v3
      # ERROR: `working-directory:` is not available here
      working-directory: ./foo
  ```

- The working directory for running `actionlint` command can be set via [`WorkingDir` field of `LinterOptions` struct]. When it is empty, the return value from `os.Getwd` will be used.
- Update popular actions data set. `actions/configure-pages@v2` was added.
- Use Go 1.19 on CI by default. It is used to build release binaries.
- Update dependencies (go-yaml/yaml v3.0.1).
- Update playground dependencies (except for CodeMirror v6).

[Changes][v1.6.17]

<a id="v1.6.16"></a>

## [v1.6.16](https://github.com/rhysd/actionlint/releases/tag/v1.6.16) - 2022-08-19

- Allow an empty object at `permissions:`. You can use it to disable permissions for all of the available scopes. (rhysd/actionlint#170, rhysd/actionlint#171, thanks [@peaceiris])

  ```yaml
  permissions: {}
  ```

- Support `github.triggering_actor` context value. (rhysd/actionlint#190, thanks [@stefreak])
- Rename `step-id` rule to `id` rule. Now the rule checks both job IDs and step IDs. See [the document][the document-10] for more details. (rhysd/actionlint#182)

  ```yaml
  jobs:
    # ERROR: '.' cannot be contained in ID
    v1.2.3:
      runs-on: ubuntu-latest
      steps:
        - run: echo 'job ID with version'
          # ERROR: ID cannot contain spaces
          id: echo for test
    # ERROR: ID cannot start with numbers
    2d-game:
      runs-on: ubuntu-latest
      steps:
        - run: echo 'oops'
  ```

- Accessing `env` context in `jobs.<id>.if` is now reported as error. (rhysd/actionlint#155)

  ```yaml
  jobs:
    test:
      runs-on: ubuntu-latest
      # ERROR: `env` is not available here
      if: ${{ env.DIST == 'arch' }}
      steps:
        - run: ...
  ```

- Fix actionlint wrongly typed some matrix value when the matrix is expanded with `${{ }}`. For example, `matrix.foo` in the following code is typed as `{x: string}`, but it should be `any` because it is initialized with the value from `fromJSON`. (rhysd/actionlint#145)

  ```yaml
  strategy:
    matrix:
      foo: ${{ fromJSON(...) }}
      exclude:
        - foo:
            x: y
  ```

- Fix incorrect type check when multiple runner labels are set to `runs-on:` via expanding `${{ }}` for selecting self-hosted runners. (rhysd/actionlint#164)

  ```yaml
  jobs:
    test:
      strategy:
        matrix:
          include:
            - labels: ["self-hosted", "macOS", "X64"]
            - labels: ["self-hosted", "linux"]
      # actionlint incorrectly reported type error here
      runs-on: ${{ matrix.labels }}
  ```

- Fix usage of local actions (`uses: ./path/to/action`) was not checked when multiple workflow files were passed to `actionlint` command. (rhysd/actionlint#173)
- Allow `description:` is missing in `secrets:` of reusable workflow call definition since it is optional. (rhysd/actionlint#174)
- Fix type of property of `github.event.inputs` is string unlike `inputs` context. See [the document][the document-11] for more details. (rhysd/actionlint#181)

  ```yaml
  on:
    workflow_dispatch:
      inputs:
        is-valid:
          # Type of `inputs.is-valid` is bool
          # Type of `github.event.inputs.is-valid` is string
          type: boolean
  ```

- Fix crash when a value is expanded with `${{ }}` at `continue-on-error:`. (rhysd/actionlint#193)
- Fix some error was caused by some other error. For example, the following code reported two errors. '" is not available for string literal' error caused another 'one placeholder should be included in boolean value string' error. This was caused because the `${{ x == "foo" }}` placeholder was not counted due to the previous type error.

  ```yaml
  if: ${{ x == "foo" }}
  ```

- Add support for [`merge_group` workflow trigger].
- Add official actions to manage GitHub Pages to popular actions data set.
  - `actions/configure-pages@v1`
  - `actions/deploy-pages@v1`
  - `actions/upload-pages-artifact@v1`
- Update popular actions data set to the latest. Several new major versions and new inputs of actions were added to it.
- Describe how to install actionlint via [Chocolatey], [scoop], and [AUR] in [the installation document]. (rhysd/actionlint#167, rhysd/actionlint#168, thanks [@sitiom])
- [VS Code extension for actionlint] was created by [@arahatashun]. See [the document][the document-12] for more details.
- Describe how to use [the Docker image] at step of GitHub Actions workflow. See [the document][the document-13] for the details. (rhysd/actionlint#146)

  ```yaml
  - uses: docker://rhysd/actionlint:latest
    with:
      args: -color
  ```

- Clarify the behavior if empty strings are set to some command line options in documents. `-shellcheck=` disables shellcheck integration and `-pyflakes=` disables pyflakes integration. (rhysd/actionlint#156)
- Update Go module dependencies.

[Changes][v1.6.16]

<a id="v1.6.15"></a>

## [v1.6.15](https://github.com/rhysd/actionlint/releases/tag/v1.6.15) - 2022-06-28

- Fix referring `env` context from `env:` at step level caused an error. `env:` at toplevel and job level cannot refer `env` context, but `env:` at step level can. (rhysd/actionlint#158)

  ```yaml
  on: push

  env:
    # ERROR: 'env:' at toplevel cannot refer 'env' context
    ERROR1: ${{ env.PATH }}

  jobs:
    my_job:
      runs-on: ubuntu-latest
      env:
        # ERROR: 'env:' at job level cannot refer 'env' context
        ERROR2: ${{ env.PATH }}
      steps:
        - run: echo "$THIS_IS_OK"
          env:
            # OK: 'env:' at step level CAN refer 'env' context
            THIS_IS_OK: ${{ env.PATH }}
  ```

- [Docker image for linux/arm64] is now provided. It is useful for M1 Mac users. (rhysd/actionlint#159, thanks [@politician])
- Fix [the download script] did not respect the version specified via the first argument. (rhysd/actionlint#162, thanks [@mateiidavid])

[Changes][v1.6.15]

<a id="v1.6.14"></a>

## [v1.6.14](https://github.com/rhysd/actionlint/releases/tag/v1.6.14) - 2022-06-26

- Some filters are exclusive in events at `on:`. Now actionlint checks the exclusive filters are used in the same event. `paths` and `paths-ignore`, `branches` and `branches-ignore`, `tags` and `tags-ignore` are exclusive. See [the document][the document-14] for the details.

  ```yaml
  on:
    push:
      # ERROR: Both 'paths' and 'paths-ignore' filters cannot be used for the same event
      paths: ...
      paths-ignore: ...
  ```

- Some event filters are checked more strictly. Some filters are only available with specific events. Now actionlint checks the limitation. See [the document][the document-14] for complete list of such filters.

  ```yaml
  on:
    release:
      # ERROR: 'tags' filter is only available for 'push' event
      tags: v*.*.*
  ```

- Paths starting/ending with spaces are now reported as error.
- Inputs of workflow which specify both `default` and `required` are now reported as error. When `required` is specified at input of workflow call, a caller of it must specify value of the input. So the default value will never be used. (rhysd/actionlint#154, thanks [@sksat])

  ```yaml
  on:
    workflow_call:
      inputs:
        my_input:
          description: test
          type: string
          # ERROR: The default value 'aaa' will never be used
          required: true
          default: aaa
  ```

- Fix inputs of `workflow_dispatch` are set to `inputs` context as well as `github.event.inputs`. This was added by [the recent change of GitHub Actions]. (rhysd/actionlint#152)

  ```yaml
  on:
    workflow_dispatch:
      inputs:
        my_input:
          type: string
          required: true
  jobs:
    my_job:
      runs-on: ubuntu-latest
      steps:
        - run: echo ${{ github.event.inputs.my_input }}
        # Now the input is also set to `inputs` context
        - run: echo ${{ inputs.my_input }}
  ```

- Improve that `env` context is now not defined in values of `env:`, `id:` and `uses:`. actionlint now reports usage of `env` context in such places as type errors. (rhysd/actionlint#158)

  ```yaml
  runs-on: ubuntu-latest
  env:
    FOO: aaa
  steps:
    # ERROR: 'env' context is not defined in values of 'env:', 'id:' and 'uses:'
    - uses: test/${{ env.FOO }}@main
      env:
        BAR: ${{ env.FOO }}
      id: foo-${{ env.FOO }}
  ```

- `actionlint` command gains `-stdin-filename` command line option. When it is specified, the file name is used on reading input from stdin instead of `<stdin>`. (rhysd/actionlint#157, thanks [@arahatashun])

  ```sh
  # Error message shows foo.yml as file name where the error happened
  ... | actionlint -stdin-filename foo.yml -
  ```

- [The download script][The download script-2] allows to specify a directory path to install `actionlint` executable with the second argument of the script. For example, the following command downloads `/path/to/bin/actionlint`:

  ```sh
  # Downloads the latest stable version at `/path/to/bin/actionlint`
  bash <(curl https://raw.githubusercontent.com/rhysd/actionlint/main/scripts/download-actionlint.bash) latest /path/to/bin
  # Downloads actionlint v1.6.14 at `/path/to/bin/actionlint`
  bash <(curl https://raw.githubusercontent.com/rhysd/actionlint/main/scripts/download-actionlint.bash) 1.6.14 /path/to/bin
  ```

- Update popular actions data set including `goreleaser-action@v3`, `setup-python@v4`, `aks-set-context@v3`.
- Update Go dependencies including go-yaml/yaml v3.

[Changes][v1.6.14]

<a id="v1.6.13"></a>

## [v1.6.13](https://github.com/rhysd/actionlint/releases/tag/v1.6.13) - 2022-05-18

- [`secrets: inherit` in reusable workflow] is now supported (rhysd/actionlint#138)

  ```yaml
  on:
    workflow_dispatch:

  jobs:
    pass-secrets-to-workflow:
      uses: ./.github/workflows/called-workflow.yml
      secrets: inherit
  ```

  This means that actionlint cannot know the workflow inherits secrets or not when checking a reusable workflow. To support `secrets: inherit` without giving up on checking `secrets` context, actionlint assumes the followings. See [the document][the document-15] for the details.
  - when `secrets:` is omitted in a reusable workflow, the workflow inherits secrets from a caller
  - when `secrets:` exists in a reusable workflow, the workflow inherits no other secret
- [`macos-12` runner] is now supported (rhysd/actionlint#134, thanks [@shogo82148])
- [`ubuntu-22.04` runner] is now supported (rhysd/actionlint#142, thanks [@shogo82148])
- `concurrency` is available on reusable workflow call (rhysd/actionlint#136)

  ```yaml
  jobs:
    checks:
      concurrency:
        group: ${{ github.ref }}-${{ github.workflow }}
        cancel-in-progress: true
      uses: ./path/to/workflow.yaml
  ```

- [pre-commit] hook now uses a fixed version of actionlint. For example, the following configuration continues to use actionlint v1.6.13 even if v1.6.14 is released. (rhysd/actionlint#116)

  ```yaml
  repos:
    - repo: https://github.com/rhysd/actionlint
      rev: v1.6.13
      hooks:
        - id: actionlint-docker
  ```

- Update popular actions data set including new versions of `docker/*`, `haskell/actions/setup`, `actions/setup-go`, ... (rhysd/actionlint#140, thanks [@bflad])
- Update Go module dependencies

[Changes][v1.6.13]

<a id="v1.6.12"></a>

## [v1.6.12](https://github.com/rhysd/actionlint/releases/tag/v1.6.12) - 2022-04-14

- Fix `secrets.ACTIONS_RUNNER_DEBUG` and `secrets.ACTIONS_STEP_DEBUG` are not pre-defined in a reusable workflow. (rhysd/actionlint#130)
- Fix checking permissions is outdated. `pages` and `discussions` permissions were added and `metadata` permission was removed. (rhysd/actionlint#131, thanks [@suzuki-shunsuke])
- Disable [SC2157] shellcheck rule to avoid a false positive due to [the replacement of `${{ }}`] in script. For example, in the below script `-z ${{ env.FOO }}` was replaced with `-z ______________` and it caused 'always false due to literal strings' error. (rhysd/actionlint#113)

  ```yaml
  - run: |
      if [[ -z ${{ env.FOO }} ]]; then
        echo "FOO is empty"
      fi
  ```

- Add codecov-action@v3 to popular actions data set.

[Changes][v1.6.12]

<a id="v1.6.11"></a>

## [v1.6.11](https://github.com/rhysd/actionlint/releases/tag/v1.6.11) - 2022-04-05

- Fix crash on making [outputs in JSON format] with `actionlint -format '{{json .}}'`. (rhysd/actionlint#128)
- Allow any outputs from `actions/github-script` action because it allows to set arbitrary outputs via calling `core.setOutput()` in JavaScript. (rhysd/actionlint#104)

  ```yaml
  - id: test
    uses: actions/github-script@v5
    with:
      script: |
        core.setOutput('answer', 42);
  - run: |
      echo "The answer is ${{ steps.test.outputs.answer }}"
  ```

- Add support for Go 1.18. All released binaries were built with Go 1.18 compiler. The bottom supported version is Go 1.16 and it's not been changed.
- Update popular actions data set (`actions/cache`, `code-ql-actions/*`, ...)
- Update some Go module dependencies

[Changes][v1.6.11]

<a id="v1.6.10"></a>

## [v1.6.10](https://github.com/rhysd/actionlint/releases/tag/v1.6.10) - 2022-03-11

- Support outputs in reusable workflow call. See [the official document][the official document-5] for the usage of the outputs syntax. (rhysd/actionlint#119, rhysd/actionlint#121) Example of reusable workflow definition:

  ```yaml
  on:
    workflow_call:
      outputs:
        some_output:
          description: "Some awesome output"
          value: "result value of workflow call"
  jobs:
    job:
      runs-on: ubuntu-latest
      steps:
        ...
  ```

  Example of reusable workflow call:

  ```yaml
  jobs:
    job1:
      uses: ./.github/workflows/some_workflow.yml
    job2:
      runs-on: ubuntu-latest
      needs: job1
      steps:
        - run: echo ${{ needs.job1.outputs.some_output }}
  ```

- Support checking `jobs` context, which is only available in `on.workflow_call.outputs.<name>.value`. Outputs of jobs can be referred via the context. See [the document][the document-16] for more details.

  ```yaml
  on:
    workflow_call:
      outputs:
        image-version:
          description: "Docker image version"
          # ERROR: 'imagetag' does not exist (typo of 'image_tag')
          value: ${{ jobs.gen-image-version.outputs.imagetag }}
  jobs:
    gen-image-version:
      runs-on: ubuntu-latest
      outputs:
        image_tag: "${{ steps.get_tag.outputs.tag }}"
      steps:
        - run: ./output_image_tag.sh
          id: get_tag
  ```

- Add new major releases in `actions/*` actions including `actions/checkout@v3`, `actions/setup-go@v3`, `actions/setup-python@v3`, ...
- Check job IDs. They must start with a letter or `_` and contain only alphanumeric characters, `-` or `_`. See [the document][the document-17] for more details. (rhysd/actionlint#80)

  ```yaml
  on: push
  jobs:
    # ERROR: '.' cannot be contained in job ID
    foo-v1.2.3:
      runs-on: ubuntu-latest
      steps:
        - run: "job ID with version"
  ```

- Fix `windows-latest` now means `windows-2022` runner. See [virtual-environments#4856] for the details. (rhysd/actionlint#120)
- Update [the playground][The playground] dependencies to the latest.
- Update Go module dependencies

[Changes][v1.6.10]

<a id="v1.6.9"></a>

## [v1.6.9](https://github.com/rhysd/actionlint/releases/tag/v1.6.9) - 2022-02-24

- Support [`runner.arch` context value]. (thanks [@shogo82148], rhysd/actionlint#101)

  ```yaml
  steps:
    - run: ./do_something_64bit.sh
      if: ${{ runner.arch == 'x64' }}
  ```

- Support [calling reusable workflows in local directories]. (thanks [@jsok], rhysd/actionlint#107)

  ```yaml
  jobs:
    call-workflow-in-local-repo:
      uses: ./.github/workflows/useful_workflow.yml
  ```

- Add [a document] to install actionlint via [asdf] version manager. (thanks [@crazy-matt], rhysd/actionlint#99)
- Fix using `secrets.GITHUB_TOKEN` caused a type error when some other secret is defined. (thanks [@mkj-is], rhysd/actionlint#106)
- Fix nil check is missing on parsing `uses:` step. (thanks [@shogo82148], rhysd/actionlint#102)
- Fix some documents including broken links. (thanks [@ohkinozomu], rhysd/actionlint#105)
- Update popular actions data set to the latest. More arguments are added to many actions. And a few actions had new major versions.
- Update webhook payload data set to the latest. `requested_action` type was added to `check_run` hook. `requested` and `rerequested` types were removed from `check_suite` hook. `updated` type was removed from `project` hook.

[Changes][v1.6.9]

<a id="v1.6.8"></a>

## [v1.6.8](https://github.com/rhysd/actionlint/releases/tag/v1.6.8) - 2021-11-15

- [Untrusted inputs] detection can detect untrusted inputs in object filter syntax. For example, `github.event.*.body` filters `body` properties and it includes the untrusted input `github.event.comment.body`. actionlint detects such filters and causes an error. The error message includes all untrusted input names which are filtered by the object filter so that you can know what inputs are untrusted easily. See [the document][the document-18] for more details. Input example:

  ```yaml
  - name: Get comments
    run: echo '${{ toJSON(github.event.*.body) }}'
  ```

  Error message:

  ```text
  object filter extracts potentially untrusted properties "github.event.comment.body", "github.event.discussion.body", "github.event.issue.body", ...
  ```

  Instead you should do:

  ```yaml
  - name: Get comments
    run: echo "$JSON"
    env:
      JSON: { { toJSON(github.event.*.body) } }
  ```

- Support [the new input type syntax for `workflow_dispatch` event], which was introduced recently. You can declare types of inputs on triggering a workflow manually. actionlint does two things with this new syntax.
  - actionlint checks the syntax. Unknown input types, invalid default values, missing options for 'choice' type.

    ```yaml
    inputs:
      # Unknown input type
      id:
        type: number
      # ERROR: No options for 'choice' input type
      kind:
        type: choice
      name:
        type: choice
        options:
          - Tama
          - Mike
        # ERROR: Default value is not in options
        default: Chobi
      verbose:
        type: boolean
        # ERROR: Boolean value must be 'true' or 'false'
        default: yes
    ```

  - actionlint give a strict object type to `github.event.inputs` so that a type checker can check unknown input names and type mismatches on using the value.

    ```yaml
    on:
      workflow_dispatch:
        inputs:
          message:
            type: string
          verbose:
            type: boolean
    # Type of `github.event.inputs` is {"message": string; "verbose": bool}
    jobs:
      test:
        runs-on: ubuntu-latest
        steps:
          # ERROR: Undefined input
          - run: echo "${{ github.event.inputs.massage }}"
          # ERROR: Bool value is not available for object key
          - run: echo "${{ env[github.event.inputs.verbose] }}"
    ```

  - See [the document][the document-19] for more details.
- Add missing properties in `github` context. See [the contexts document] to know the full list of properties.
  - `github.ref_name` (thanks [@dihmandrake], rhysd/actionlint#72)
  - `github.ref_protected`
  - `github.ref_type`
- Filtered array by object filters is typed more strictly.

  ```text
  # `env` is a map object { string => string }
  # Previously typed as array<any> now it is typed as array<string>
  env.*
  ```

- Update Go module dependencies and playground dependencies.

[Changes][v1.6.8]

<a id="v1.6.7"></a>

## [v1.6.7](https://github.com/rhysd/actionlint/releases/tag/v1.6.7) - 2021-11-08

- Fix missing property `name` in `runner` context object (thanks [@ioanrogers], rhysd/actionlint#67).
- Fix a false positive on type checking at `x.*` object filtering syntax where the receiver is an object. actionlint previously only allowed arrays as receiver of object filtering (rhysd/actionlint#66).

  ```ruby
  fromJSON('{"a": "from a", "b": "from b"}').*
  # => ["from a", "from b"]

  fromJSON('{"a": {"x": "from a.x"}, "b": {"x": "from b.x"}}').*.x
  # => ["from a.x", "from b.x"]
  ```

- Add [rust-cache] as new popular action.
- Remove `bottle: unneeded` from Homebrew formula (thanks [@oppara], rhysd/actionlint#63).
- Support `branch_protection_rule` webhook again.
- Update popular actions data set to the latest (rhysd/actionlint#64, rhysd/actionlint#70).

[Changes][v1.6.7]

<a id="v1.6.6"></a>

## [v1.6.6](https://github.com/rhysd/actionlint/releases/tag/v1.6.6) - 2021-10-17

- `inputs` and `secrets` objects are now typed looking at `workflow_call` event at `on:`. See [the document][the document-15] for more details.
  - `inputs` object is typed with definitions at `on.workflow_call.inputs`. When the workflow is not callable, it is typed at `{}` (empty object) so any `inputs.*` access causes a type error.
  - `secrets` object is typed with definitions at `on.workflow_call.secrets`.

  ```yaml
  on:
    workflow_call:
      # `inputs` object is typed {url: string; lucky_number: number}
      inputs:
        url:
          description: "your URL"
          type: string
        lucky_number:
          description: "your lucky number"
          type: number
      # `secrets` object is typed {user: string; credential: string}
      secrets:
        user:
          description: "your user name"
        credential:
          description: "your credential"
  jobs:
    test:
      runs-on: ubuntu-20.04
      steps:
        - name: Send data
          # ERROR: uri is typo of url
          run: curl ${{ inputs.uri }} -d ${{ inputs.lucky_number }}
          env:
            # ERROR: credentials is typo of credential
            TOKEN: ${{ secrets.credentials }}
  ```

- `id-token` is added to permissions (thanks [@cmmarslender], rhysd/actionlint#62).
- Report an error on nested workflow calls since it is [not allowed].

  ```yaml
  on:
    # This workflow is reusable
    workflow_call:

  jobs:
    test:
      # ERROR: Nested workflow call is not allowed
      uses: owner/repo/path/to/workflow.yml@ref
  ```

- Parse `uses:` at reusable workflow call more strictly following `{owner}/{repo}/{path}@{ref}` format.
- Popular actions data set was updated to the latest (rhysd/actionlint#61).
- Dependencies of playground were updated to the latest (including eslint v8).

[Changes][v1.6.6]

<a id="v1.6.5"></a>

## [v1.6.5](https://github.com/rhysd/actionlint/releases/tag/v1.6.5) - 2021-10-08

- Support [reusable workflows] syntax which is now in beta. Only very basic syntax checks are supported at this time. Please see [the document][the document-20] to know checks for reusable workflow syntax.
  - Example of `workflow_call` event

    ```yaml
    on:
      workflow_call:
        inputs:
          name:
            description: your name
            type: string
        secrets:
          token:
            required: true

    jobs:
      ...
    ```

  - Example of reusable workflow call with `uses:` at `job.<job_id>`

    ```yaml
    on: ...
    jobs:
      hello:
        uses: owner/repo/path/to/workflow.yml@main
        with:
          name: Octocat
        secrets:
          token: ${{ secrets.token }}
    ```

- Support `github.run_attempt` property in `${{ }}` expression (rhysd/actionlint#57).
- Add support for `windows-2022` runner which is now in [public beta].
- Remove support for `ubuntu-16.04` runner which was [removed from GitHub Actions at the end of September].
- Ignore [SC2154] shellcheck rule which can cause false positive (rhysd/actionlint#53).
- Fix error position was not correct when required keys are not existing in job configuration.
- Update popular actions data set. New major versions of github-script and lock-threads actions are supported (rhysd/actionlint#59).
- Fix document (thanks [@fornwall] at rhysd/actionlint#52, thanks [@equal-l2] at rhysd/actionlint#56).
  - Now actionlint is [an official package of Homebrew]. Simply executing `brew install actionlint` can install actionlint.

[Changes][v1.6.5]

<a id="v1.6.4"></a>

## [v1.6.4](https://github.com/rhysd/actionlint/releases/tag/v1.6.4) - 2021-09-21

- Implement 'map' object types `{ string => T }`, where all properties of the object are typed as `T`. Since a key of object is always string, left hand side of `=>` is fixed to `string`. For example, `env` context only has string properties so it is typed as `{ string => string}`. Previously its properties were typed `any`.

  ```yaml
  # typed as string (previously any)
  env.FOO

  # typed as { id: string; network: string; ports: object; } (previously any)
  job.services.redis
  ```

- `github.event.discussion.title` and `github.event.discussion.body` are now checked as untrusted inputs.
- Update popular actions data set. (rhysd/actionlint#50, rhysd/actionlint#51)
- Update webhooks payload data set. `branch_protection_rule` hook was dropped from the list due to [github/docs@179a6d3]. (rhysd/actionlint#50, rhysd/actionlint#51)

[Changes][v1.6.4]

<a id="v1.6.3"></a>

## [v1.6.3](https://github.com/rhysd/actionlint/releases/tag/v1.6.3) - 2021-09-04

- Improve guessing a type of matrix value. When a matrix contains numbers and strings, previously the type fell back to `any`. Now it is deduced as string.

  ```yaml
  strategy:
    matrix:
      # matrix.node is now deduced as `string` instead of `any`
      node: [14, "latest"]
  ```

- Fix types of `||` and `&&` expressions. Previously they were typed as `bool` but it was not correct. Correct type is sum of types of both sides of the operator like TypeScript. For example, type of `'foo' || 'bar'` is a string, and `github.event && matrix` is an object.
- actionlint no longer reports an error when a local action does not exist in the repository. It is a popular pattern that a local action directory is cloned while a workflow running. (rhysd/actionlint#25, rhysd/actionlint#40)
- Disable [SC2050] shellcheck rule since it causes some false positive. (rhysd/actionlint#45)
- Fix `-version` did not work when running actionlint via [the Docker image][the Docker image-2] (rhysd/actionlint#47).
- Fix pre-commit hook file name. (thanks [@xsc27], rhysd/actionlint#38)
- [New `branch_protection_rule` event] is supported. (rhysd/actionlint#48)
- Update popular actions data set. (rhysd/actionlint#41, rhysd/actionlint#48)
- Update Go library dependencies.
- Update playground dependencies.

[Changes][v1.6.3]

<a id="v1.6.2"></a>

## [v1.6.2](https://github.com/rhysd/actionlint/releases/tag/v1.6.2) - 2021-08-23

- actionlint now checks evaluated values at `${{ }}` are not an object nor an array since they are not useful. See [the check document][the check document-3] for more details.

```yaml
# ERROR: This will always be replaced with `echo 'Object'`
- run: echo '${{ runner }}'
# OK: Serialize an object into JSON to check the content
- run: echo '${{ toJSON(runner) }}'
```

- Add [pre-commit] support. pre-commit is a framework for managing Git `pre-commit` hooks. See [the usage document][the usage document-2] for more details. (thanks [@xsc27] for adding the integration at rhysd/actionlint#33) (rhysd/actionlint#23)
- Add [an official Docker image]. The Docker image contains shellcheck and pyflakes as dependencies. Now actionlint can be run with `docker run` command easily. See [the usage document][the usage document-3] for more details. (thanks [@xsc27] for the help at rhysd/actionlint#34)

```sh
docker run --rm -v $(pwd):/repo --workdir /repo rhysd/actionlint:latest -color
```

- Go 1.17 is now a default compiler to build actionlint. Built binaries are faster than before by 2~7% when the process is CPU-bound. Sizes of built binaries are about 2% smaller. Note that Go 1.16 continues to be supported.
- `windows/arm64` target is added to released binaries thanks to Go 1.17.
- Now any value can be converted into bool implicitly. Previously this was not permitted as actionlint provides stricter type check. However it is not useful that a condition like `if: github.event.foo` causes a type error.
- Fix a prefix operator cannot be applied repeatedly like `!!42`.
- Fix a potential crash when type checking on expanding an object with `${{ }}` like `matrix: ${{ fromJSON(env.FOO) }}`
- Update popular actions data set (rhysd/actionlint#36)

[Changes][v1.6.2]

<a id="v1.6.1"></a>

## [v1.6.1](https://github.com/rhysd/actionlint/releases/tag/v1.6.1) - 2021-08-16

- [Problem Matchers] is now officially supported by actionlint to annotate errors on GitHub. The matcher definition is maintained at [`.github/actionlint-matcher.json`] by [script]. For the usage, see [the document][the document-21].

[Annotation examples for this fork](docs/usage.md#problem-matchers).

- `runner_label` rule now checks conflicts in labels at `runs-on`. For example, there is no runner which meats both `ubuntu-latest` and `windows-latest`. This kind of misconfiguration sometimes happen when a beginner misunderstands the usage of `runs-on:`. To run a job on each runners, `matrix:` should be used. See [the document][the document-22] for more information.

```yaml
on: push
jobs:
  test:
    # These labels match to no runner
    runs-on: [ubuntu-latest, windows-latest]
    steps:
      - run: echo ...
```

- Reduce memory footprint (around 16%) on starting `actionlint` command by removing unnecessary data from `PopularActions` global variable. This also slightly reduces binary size (about 3.7% at `applications/playground/main.wasm`).
- Fix accessing `steps.*` objects in job's `environment:` configuration caused a type error (rhysd/actionlint#30).
- Fix checking that action's input names at `with:` were not in case insensitive (rhysd/actionlint#31).
- Ignore outputs of [getsentry/paths-filter]. It is a fork of [dorny/paths-filter]. actionlint cannot check the outputs statically because it sets outputs dynamically.
- Add [Azure/functions-action] to popular actions.
- Update popular actions data set (rhysd/actionlint#29).

[Changes][v1.6.1]

<a id="v1.6.0"></a>

## [v1.6.0](https://github.com/rhysd/actionlint/releases/tag/v1.6.0) - 2021-08-11

- Check potentially untrusted inputs to prevent [a script injection vulnerability] at `run:` and `script` input of [actions/github-script]. See [the rule document] for more explanations and workflow example. (thanks [@azu] for the feature request at rhysd/actionlint#19)

Incorrect code

```yaml
- run: echo '${{ github.event.pull_request.title }}'
```

should be replaced with

```yaml
- run: echo "issue ${TITLE}"
  env:
    TITLE: ${{github.event.issue.title}}
```

- Add `-format` option to `actionlint` command. It allows to flexibly format error messages as you like with [Go template syntax]. See [the usage document][the usage document-4] for more details. (thanks [@ybiquitous] for the feature request at rhysd/actionlint#20)

Simple example to output error messages as JSON:

```sh
actionlint -format '{{json .}}'
```

More compliated example to output error messages as markdown:

````sh
actionlint -format '{{range $ := .}}### Error at line {{$.Line}}, col {{$.Column}} of `{{$.Filepath}}`\n\n{{$.Message}}\n\n```\n{{$.Snippet}}\n```\n\n{{end}}'
````

- Documents are reorganized. Long `README.md` is separated into several document files (rhysd/actionlint#28)
  - [`README.md`]: Introduction, Quick start, Document links
  - [`docs/checks.md`]: Full list of all checks done by actionlint with example inputs, outputs, and playground links
  - [`docs/install.md`]: Installation instruction
  - [`docs/usage.md`]: Advanced usage of `actionlint` command, usage of playground, integration with [reviewdog], [Problem Matchers], [super-linter][Super-Linter]
  - [`docs/config.md`]: About configuration file
  - [`doc/api.md`]: Using actionlint as Go library
  - [`doc/reference.md`]: Links to resources
- Fix checking shell names was not case-insensitive, for example `PowerShell` was detected as invalid shell name
- Update popular actions data set to the latest
- Make lexer errors on checking `${{ }}` expressions more meaningful

[Changes][v1.6.0]

<a id="v1.5.3"></a>

## [v1.5.3](https://github.com/rhysd/actionlint/releases/tag/v1.5.3) - 2021-08-04

- Now actionlint allows to use any operators outside `${{ }}` on `if:` condition like `if: github.repository_owner == 'rhysd'` (rhysd/actionlint#22). [The official document][The official document-6] said that using any operator outside `${{ }}` was invalid even if it was on `if:` condition. However, github/docs#8786 clarified that the document was not correct.

[Changes][v1.5.3]

<a id="v1.5.2"></a>

## [v1.5.2](https://github.com/rhysd/actionlint/releases/tag/v1.5.2) - 2021-08-02

- Outputs of [dorny/paths-filter] are now not typed strictly because the action dynamically sets outputs which are not defined in its `action.yml`. actionlint cannot check such outputs statically (rhysd/actionlint#18).
- [The table] for checking [Webhooks supported by GitHub Actions] is now generated from the official document automatically with [script][script-2]. The table continues to be updated weekly by [the CI workflow].
- Improve error messages while lexing expressions as follows.
- Fix column numbers are off-by-one on some lexer errors.
- This change incorrectly rejected `0x01` and `1e0123`, which GitHub accepts.
- Fix a parse error message when some tokens still remain after parsing finishes.
- Refactor the expression lexer to lex an input incrementally. It slightly reduces memory consumption.

Lex error until v1.5.1:

`test.yaml:9:26: got unexpected character '+' while lexing expression, expecting '_', '\'', '}', '(', ')', '[', ']', '.', '!', '<', '>', '=', '&', '|', '*', ',', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9', 'a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i', 'j', 'k', 'l', 'm', 'n', 'o', 'p', 'q', 'r', 's', 't', 'u', 'v', 'w', 'x', 'y', 'z', 'A', 'B', 'C', 'D', 'E', 'F', 'G', 'H', 'I', 'J', 'K', 'L', 'M', 'N', 'O', 'P', 'Q', 'R', 'S', 'T', 'U', 'V', 'W', 'X', 'Y', 'Z' [expression]`

Lex error from v1.5.2:

`test.yaml:9:26: got unexpected character '+' while lexing expression, expecting 'a'..'z', 'A'..'Z', '0'..'9', ''', '}', '(', ')', '[', ']', '.', '!', '<', '>', '=', '&', '|', '*', ',', '_' [expression]`

[Changes][v1.5.2]

<a id="v1.5.1"></a>

## [v1.5.1](https://github.com/rhysd/actionlint/releases/tag/v1.5.1) - 2021-07-29

- Improve checking the intervals of scheduled events (rhysd/actionlint#14, rhysd/actionlint#15). Since GitHub Actions [limits the interval to once every 5 minutes], actionlint now reports an error when a workflow is configured to be run once per less than 5 minutes.
- Skip checking inputs of [octokit/request-action] since it allows to specify arbitrary inputs though they are not defined in its `action.yml` (rhysd/actionlint#16).
  - Outputs of the action are still be typed strictly. Only its inputs are not checked.
- The help text of `actionlint` is now hosted online: <https://rhysd.github.io/actionlint/usage.html>
- Add new fuzzing target for parsing glob patterns.

[Changes][v1.5.1]

<a id="v1.5.0"></a>

## [v1.5.0](https://github.com/rhysd/actionlint/releases/tag/v1.5.0) - 2021-07-26

- `action` rule now validates inputs of popular actions at `with:`. When a required input is not specified or an undefined input is specified, actionlint will report it.
  - Popular actions are updated automatically once a week and the data set is embedded to executable directly. The check does not need any network request and does not affect performance of actionlint. Sources of the actions are listed [here][here-2]. If you have some request to support new action, please report it at [the issue form].
  - Please see [the document][the document-23] for example ([Playground][Playground-2]).
- `expression` rule now types outputs of popular actions (type of `steps.{id}.outputs` object) more strictly.
  - For example, `actions/cache@v2` sets `cache-hit` output. The outputs object is typed as `{ cache-hit: any }`. Previously it was typed as `any` which means no further type check was performed.
  - Please see the second example of [the document][the document-24] ([Playground][Playground-3]).
- Outputs of local actions (their names start with `./`) are also typed more strictly as well as popular actions.
- Metadata (`action.yml`) of local actions are now cached to avoid reading and parsing `action.yml` files repeatedly for the same action.
- Add new rule `permissions` to check [permission scopes] for default `secrets.GITHUB_TOKEN`. Please see [the document][the document-25] for more details ([Playground][Playground-4]).
- Structure of [`actionlint.Permissions`] struct was changed. A parser no longer checks values of `permissions:` configuration. The check is now done by `permissions` rule.

[Changes][v1.5.0]

<a id="v1.4.3"></a>

## [v1.4.3](https://github.com/rhysd/actionlint/releases/tag/v1.4.3) - 2021-07-21

- Support new Webhook events [`discussion` and `discussion_comment`] (rhysd/actionlint#8).
- Read file concurrently with limiting concurrency to number of CPUs. This improves performance when checking many files and disabling shellcheck/pyflakes integration.
- Support Linux based on musl libc by [the download script] (rhysd/actionlint#5).
- Reduce number of goroutines created while running shellcheck/pyflakes processes. This has small impact on memory usage when your workflows have many `run:` steps.
- Reduce built binary size by splitting an external library which is only used for debugging into a separate command line tool.
- Introduce several micro benchmark suites to track performance.
- Enable code scanning for Go/TypeScript/JavaScript sources in actionlint repository.

[Changes][v1.4.3]

<a id="v1.4.2"></a>

## [v1.4.2](https://github.com/rhysd/actionlint/releases/tag/v1.4.2) - 2021-07-16

- Fix executables in the current directory may be used unexpectedly to run `shellcheck` or `pyflakes` on Windows. This behavior could be security vulnerability since an attacker might put malicious executables in shared directories. actionlint searched an executable with [`exec.LookPath`], but it searched the current directory on Windows as golang/go#43724 pointed. Now actionlint uses [`execabs.LookPath`] instead, which does not have the issue. (ref: sharkdp/bat#1724)
- Fix issue caused by running so many processes concurrently. Since checking workflows by actionlint is highly parallelized, checking many workflow files makes too many `shellcheck` processes and opens many files in parallel. This hit OS resources limitation (issue rhysd/actionlint#3). Now reading files is serialized and number of processes run concurrently is limited for fixing the issue. Note that checking workflows is still done in parallel so this fix does not affect actionlint's performance.
- Ensure cleanup processes even if actionlint stops due to some fatal issue while visiting a workflow tree.
- Improve fatal error message to know which workflow file caused the error.
- [Playground][playground] improvements
  - "Permalink" button was added to make permalink directly linked to the current workflow source code. The source code is embedded in hash of the URL.
  - "Check" button and URL input form was added to check workflow files on <https://github.com> or <https://gist.github.com> easily. Visit a workflow file on GitHub, copy the URL, paste it to the input form and click the button. It instantly fetches the workflow file content and checks it with actionlint.
  - `u=` URL parameter was added to specify GitHub or Gist URL like <https://rhysd.github.io/actionlint/?u=https://github.com/rhysd/actionlint/blob/main/.github/workflows/ci.yaml>

[Changes][v1.4.2]

<a id="v1.4.1"></a>

## [v1.4.1](https://github.com/rhysd/actionlint/releases/tag/v1.4.1) - 2021-07-12

- A pre-built executable for `darwin/arm64` (Apple M1) was added to CI (rhysd/actionlint#1)
  - Managing `actionlint` command with Homebrew on M1 Mac is now available. See [the instruction] for more details
  - Since the author doesn't have M1 Mac and GitHub Actions does not support M1 Mac yet, the built binary is not tested
- Pre-built executables are now built with Go 1.16 compiler (previously it was 1.15)
- Fix error message is sometimes not in one line when the error message was caused by go-yaml/yaml parser
- Fix playground does not work on Safari browsers on both iOS and Mac since they don't support `WebAssembly.instantiateStreaming()` yet
- Make URLs in error messages clickable on playground
- Code base of playground was migrated from JavaScript to Typescript along with improving error handlings

[Changes][v1.4.1]

<a id="v1.4.0"></a>

## [v1.4.0](https://github.com/rhysd/actionlint/releases/tag/v1.4.0) - 2021-07-09

- New rule to validate [glob pattern syntax] to filter branches, tags and paths. For more details, see [documentation][documentation-5].
  - syntax errors like missing closing brackets for character range `[..]`
  - invalid usage like `?` following `*`, invalid character range `[9-1]`, ...
  - invalid character usage for Git ref names (branch name, tag name)
    - ref name cannot start/end with `/`
    - ref name cannot contain `[`, `:`, `\`, ...
- Fix column of error position is off by one when the error is caused by quoted strings like `'...'` or `"..."`.
- Add `--norc` option to `shellcheck` command to check shell scripts in `run:` in order not to be affected by any user configuration.
- Improve some error messages
- Explain playground in `man` manual

[Changes][v1.4.0]

<a id="v1.3.2"></a>

## [v1.3.2](https://github.com/rhysd/actionlint/releases/tag/v1.3.2) - 2021-07-04

- [actionlint playground] was implemented thanks to WebAssembly. actionlint is now available on browser without installing anything. The playground does not send user's workflow content to any remote server.
- Some margins are added to code snippets in error message. See below examples. I believe it's easier to recognize code in bunch of error messages than before.
- Line number is parsed from YAML syntax error. Since errors from [go-yaml/go] don't have position information, previously YAML syntax errors are reported at line:0, col:0. Now line number is parsed from error message and set correctly (if error message includes line number).
- Code snippet is shown in error message even if column number of the error position is unknown.
- Fix error message on detecting duplicate of step IDs.
- Fix and improve validating arguments of `format()` calls.
- All rule documents have links to actionlint playground with example code.
- `man` manual covers usage of actionlint on CI services.

Error message until v1.3.1:

```text
test.yaml:4:13: invalid CRON format "0 */3 * *" in schedule event: Expected exactly 5 fields, found 4: 0 */3 * * [events]
4|     - cron: '0 */3 * *'
 |             ^~
```

Error message at v1.3.2:

```text
test.yaml:4:13: invalid CRON format "0 */3 * *" in schedule event: Expected exactly 5 fields, found 4: 0 */3 * * [events]
  |
4 |     - cron: '0 */3 * *'
  |             ^~
```

[Changes][v1.3.2]

<a id="v1.3.1"></a>

## [v1.3.1](https://github.com/rhysd/actionlint/releases/tag/v1.3.1) - 2021-06-30

- Files are checked in parallel. This made actionlint around 1.3x faster with 3 workflow files in my environment
- Manual for `man` command was added. `actionlint.1` is included in released archives. If you installed actionlint via Homebrew, the manual is also installed automatically
- `-version` now reports how the binary was built (Go version, arch, os, ...)
- Added [`Command`] struct to manage entire command lifecycle
- Order of checked files is now stable. When all the workflows in the current repository are checked, the order is sorted by file names
- Added internal/development/tests/integration/fuzz target for rule checkers

[Changes][v1.3.1]

<a id="v1.3.0"></a>

## [v1.3.0](https://github.com/rhysd/actionlint/releases/tag/v1.3.0) - 2021-06-26

- `-version` now outputs how the executable was installed.
- Fix errors output to stdout was not colorful on Windows.
- Add new `-color` flag to force to enable colorful outputs. This is useful when running actionlint on GitHub Actions since scripts at `run:` don't enable colors.
- `Linter.LintFiles` and `Linter.LintFile` methods take `project` parameter to explicitly specify what project the files belong to. Leaving it `nil` automatically detects projects from their file paths.
- `LintOptions.NoColor` is replaced by `LintOptions.Color`.

Example of `-version` output:

```sh
$ brew install actionlint
$ actionlint -version
1.3.0
downloaded from release page

$ go install github.com/rhysd/actionlint/cmd/actionlint@v1.3.0
go: downloading github.com/rhysd/actionlint v1.3.0
$ actionlint -version
v1.3.0
built from source
```

Example of running actionlint on GitHub Actions forcing to enable color output:

```yaml
- name: Check workflow files
  run: |
    bash <(curl https://raw.githubusercontent.com/rhysd/actionlint/main/scripts/download-actionlint.bash)
    ./actionlint -color
  shell: bash
```

[Changes][v1.3.0]

<a id="v1.2.0"></a>

## [v1.2.0](https://github.com/rhysd/actionlint/releases/tag/v1.2.0) - 2021-06-25

- [pyflakes] integration was added. If `pyflakes` is installed on your system, actionlint checks Python scripts in `run:` (when `shell: python`) with it. See [the rule document][the rule document-2] for more details.
- Error handling while running rule checkers was improved. When some internal error occurs while applying rules, actionlint stops correctly due to the error. Previously, such errors were only shown in debug logs and actionlint continued checks.
- Fixed sanitizing `${{ }}` expressions in scripts before passing them to shellcheck or pyflakes. Previously expressions were not correctly sanitized when `}}` came before `${{`.

[Changes][v1.2.0]

<a id="v1.1.2"></a>

## [v1.1.2](https://github.com/rhysd/actionlint/releases/tag/v1.1.2) - 2021-06-21

- Run `shellcheck` command for scripts at `run:` in parallel. Since executing an external process is heavy and running shellcheck was bottleneck of actionlint, this brought better performance. In my environment, it was **more than 3x faster** than before.
- Sort errors by their positions in the source file.

[Changes][v1.1.2]

<a id="v1.1.1"></a>

## [v1.1.1](https://github.com/rhysd/actionlint/releases/tag/v1.1.1) - 2021-06-20

- [`download-actionlint.yaml`] now sets `executable` output when it is run in GitHub Actions environment. Please see [instruction in 'Install' document] for the usage.
- Redundant type `ArrayDerefType` was removed. Instead, [`Deref` field] is now provided in `ArrayType`.
- Fix crash on broken YAML input.
- `actionlint -version` returns correct version string even if the `actionlint` command was installed via `go install`.

[Changes][v1.1.1]

<a id="v1.1.0"></a>

## [v1.1.0](https://github.com/rhysd/actionlint/releases/tag/v1.1.0) - 2021-06-19

- Ignore [SC1091] and [SC2194] on running shellcheck. These are reported as false positives due to sanitization of `${{ ... }}`. See [the check doc] to know the sanitization.
- actionlint replaces `${{ }}` in `run:` scripts before passing them to shellcheck. v1.0.0 replaced `${{ }}` with whitespaces, but it caused syntax errors in some scripts (e.g. `if ${{ ... }}; then ...`). Instead, v1.1.0 replaces `${{ }}` with underscores. For example, `${{ matrix.os }}` is replaced with `________________`.
- Add [`download-actionlint.bash`] script to download pre-built binaries easily on CI services. See [installation document] for the usage.
- Better error message on lexing `"` in `${{ }}` expression since double quote is usually misused for string delimiters
- `-ignore` option can now be specified multiple times.
- Fix `github.repositoryUrl` was not correctly resolved in `${{ }}` expression
- Reports an error when `if:` condition does not use `${{ }}` but the expression contains any operators. [The official document][The official document-7] prohibits this explicitly to avoid conflicts with YAML syntax.
- Clarify that the version of this repository is for `actionlint` CLI tool, not for library. It means that the APIs may have breaking changes on minor or patch version bumps.
- Add more tests and refactor some code. Enumerating quoted items in error message is now done more efficiently and in deterministic order.

[Changes][v1.1.0]

<a id="v1.0.0"></a>

## [v1.0.0](https://github.com/rhysd/actionlint/releases/tag/v1.0.0) - 2021-06-16

First release :tada:

See documentation for more details:

- [Installation]
- [Usage]
- [Checks done by actionlint]

[Changes][v1.0.0]

<!-- comparison links -->

[v1.17.0]: https://github.com/kjanat/actionlint/compare/v1.16.1...v1.17.0
[v1.16.1]: https://github.com/kjanat/actionlint/compare/v1.16.0...v1.16.1
[v1.16.0]: https://github.com/kjanat/actionlint/compare/v1.15.1...v1.16.0
[v1.15.1]: https://github.com/kjanat/actionlint/compare/v1.15.0...v1.15.1
[v1.15.0]: https://github.com/kjanat/actionlint/compare/v1.14.0...v1.15.0
[v1.14.0]: https://github.com/kjanat/actionlint/compare/v1.13.0...v1.14.0
[v1.13.0]: https://github.com/kjanat/actionlint/compare/v1.12.0...v1.13.0
[v1.12.0]: https://github.com/kjanat/actionlint/compare/v1.11.0...v1.12.0
[v1.11.0]: https://github.com/kjanat/actionlint/compare/v1.10.0...v1.11.0
[v1.10.0]: https://github.com/kjanat/actionlint/compare/v1.9.0...v1.10.0
[v1.9.0]: https://github.com/kjanat/actionlint/compare/v1.8.0...v1.9.0
[v1.8.0]: https://github.com/kjanat/actionlint/compare/914e7df21a07ef503a81201c76d2b11c789d3fca...v1.8.0

<!-- upstream tags -->

<!-- Generated by https://github.com/rhysd/changelog-from-release v3.9.1 -->

[v1.7.12]: https://github.com/rhysd/actionlint/compare/v1.7.11...v1.7.12
[v1.7.11]: https://github.com/rhysd/actionlint/compare/v1.7.10...v1.7.11
[v1.7.10]: https://github.com/rhysd/actionlint/compare/v1.7.9...v1.7.10
[v1.7.9]: https://github.com/rhysd/actionlint/compare/v1.7.8...v1.7.9
[v1.7.8]: https://github.com/rhysd/actionlint/compare/v1.7.7...v1.7.8
[v1.7.7]: https://github.com/rhysd/actionlint/compare/v1.7.6...v1.7.7
[v1.7.6]: https://github.com/rhysd/actionlint/compare/v1.7.5...v1.7.6
[v1.7.5]: https://github.com/rhysd/actionlint/compare/v1.7.4...v1.7.5
[v1.7.4]: https://github.com/rhysd/actionlint/compare/v1.7.3...v1.7.4
[v1.7.3]: https://github.com/rhysd/actionlint/compare/v1.7.2...v1.7.3
[v1.7.2]: https://github.com/rhysd/actionlint/compare/v1.7.1...v1.7.2
[v1.7.1]: https://github.com/rhysd/actionlint/compare/v1.7.0...v1.7.1
[v1.7.0]: https://github.com/rhysd/actionlint/compare/v1.6.27...v1.7.0
[v1.6.27]: https://github.com/rhysd/actionlint/compare/v1.6.26...v1.6.27
[v1.6.26]: https://github.com/rhysd/actionlint/compare/v1.6.25...v1.6.26
[v1.6.25]: https://github.com/rhysd/actionlint/compare/v1.6.24...v1.6.25
[v1.6.24]: https://github.com/rhysd/actionlint/compare/v1.6.23...v1.6.24
[v1.6.23]: https://github.com/rhysd/actionlint/compare/v1.6.22...v1.6.23
[v1.6.22]: https://github.com/rhysd/actionlint/compare/v1.6.21...v1.6.22
[v1.6.21]: https://github.com/rhysd/actionlint/compare/v1.6.20...v1.6.21
[v1.6.20]: https://github.com/rhysd/actionlint/compare/v1.6.19...v1.6.20
[v1.6.19]: https://github.com/rhysd/actionlint/compare/v1.6.18...v1.6.19
[v1.6.18]: https://github.com/rhysd/actionlint/compare/v1.6.17...v1.6.18
[v1.6.17]: https://github.com/rhysd/actionlint/compare/v1.6.16...v1.6.17
[v1.6.16]: https://github.com/rhysd/actionlint/compare/v1.6.15...v1.6.16
[v1.6.15]: https://github.com/rhysd/actionlint/compare/v1.6.14...v1.6.15
[v1.6.14]: https://github.com/rhysd/actionlint/compare/v1.6.13...v1.6.14
[v1.6.13]: https://github.com/rhysd/actionlint/compare/v1.6.12...v1.6.13
[v1.6.12]: https://github.com/rhysd/actionlint/compare/v1.6.11...v1.6.12
[v1.6.11]: https://github.com/rhysd/actionlint/compare/v1.6.10...v1.6.11
[v1.6.10]: https://github.com/rhysd/actionlint/compare/v1.6.9...v1.6.10
[v1.6.9]: https://github.com/rhysd/actionlint/compare/v1.6.8...v1.6.9
[v1.6.8]: https://github.com/rhysd/actionlint/compare/v1.6.7...v1.6.8
[v1.6.7]: https://github.com/rhysd/actionlint/compare/v1.6.6...v1.6.7
[v1.6.6]: https://github.com/rhysd/actionlint/compare/v1.6.5...v1.6.6
[v1.6.5]: https://github.com/rhysd/actionlint/compare/v1.6.4...v1.6.5
[v1.6.4]: https://github.com/rhysd/actionlint/compare/v1.6.3...v1.6.4
[v1.6.3]: https://github.com/rhysd/actionlint/compare/v1.6.2...v1.6.3
[v1.6.2]: https://github.com/rhysd/actionlint/compare/v1.6.1...v1.6.2
[v1.6.1]: https://github.com/rhysd/actionlint/compare/v1.6.0...v1.6.1
[v1.6.0]: https://github.com/rhysd/actionlint/compare/v1.5.3...v1.6.0
[v1.5.3]: https://github.com/rhysd/actionlint/compare/v1.5.2...v1.5.3
[v1.5.2]: https://github.com/rhysd/actionlint/compare/v1.5.1...v1.5.2
[v1.5.1]: https://github.com/rhysd/actionlint/compare/v1.5.0...v1.5.1
[v1.5.0]: https://github.com/rhysd/actionlint/compare/v1.4.3...v1.5.0
[v1.4.3]: https://github.com/rhysd/actionlint/compare/v1.4.2...v1.4.3
[v1.4.2]: https://github.com/rhysd/actionlint/compare/v1.4.1...v1.4.2
[v1.4.1]: https://github.com/rhysd/actionlint/compare/v1.4.0...v1.4.1
[v1.4.0]: https://github.com/rhysd/actionlint/compare/v1.3.2...v1.4.0
[v1.3.2]: https://github.com/rhysd/actionlint/compare/v1.3.1...v1.3.2
[v1.3.1]: https://github.com/rhysd/actionlint/compare/v1.3.0...v1.3.1
[v1.3.0]: https://github.com/rhysd/actionlint/compare/v1.2.0...v1.3.0
[v1.2.0]: https://github.com/rhysd/actionlint/compare/v1.1.2...v1.2.0
[v1.1.2]: https://github.com/rhysd/actionlint/compare/v1.1.1...v1.1.2
[v1.1.1]: https://github.com/rhysd/actionlint/compare/v1.1.0...v1.1.1
[v1.1.0]: https://github.com/rhysd/actionlint/compare/v1.0.0...v1.1.0
[v1.0.0]: https://github.com/rhysd/actionlint/tree/v1.0.0

<!-- contributors -->

[@alexaandru]: https://github.com/alexaandru
[@alexandear]: https://github.com/alexandear
[@anuraaga]: https://github.com/anuraaga
[@arahatashun]: https://github.com/arahatashun
[@asml-mdroogle]: https://github.com/asml-mdroogle
[@azu]: https://github.com/azu
[@bdehamer]: https://github.com/bdehamer
[@bflad]: https://github.com/bflad
[@bitcoin-tools]: https://github.com/bitcoin-tools
[@carlcsaposs-canonical]: https://github.com/carlcsaposs-canonical
[@cclauss]: https://github.com/cclauss
[@cestorer]: https://github.com/cestorer
[@cmmarslender]: https://github.com/cmmarslender
[@corneliusroemer]: https://github.com/corneliusroemer
[@crazy-matt]: https://github.com/crazy-matt
[@dapirian]: https://github.com/dapirian
[@dihmandrake]: https://github.com/dihmandrake
[@diohabara]: https://github.com/diohabara
[@dokempf]: https://github.com/dokempf
[@eifinger]: https://github.com/eifinger
[@equal-l2]: https://github.com/equal-l2
[@ericcornelissen]: https://github.com/ericcornelissen
[@fornwall]: https://github.com/fornwall
[@Freed-Wu]: https://github.com/Freed-Wu
[@gmacario]: https://github.com/gmacario
[@gotmax23]: https://github.com/gotmax23
[@Haegi]: https://github.com/Haegi
[@harryzcy]: https://github.com/harryzcy
[@heppu]: https://github.com/heppu
[@holtkampjs]: https://github.com/holtkampjs
[@hugo-syn]: https://github.com/hugo-syn
[@hugovk]: https://github.com/hugovk
[@IlyaGulya]: https://github.com/IlyaGulya
[@ioanrogers]: https://github.com/ioanrogers
[@jbergstroem]: https://github.com/jbergstroem
[@jmarshall]: https://github.com/jmarshall
[@jsok]: https://github.com/jsok
[@jylenhof]: https://github.com/jylenhof
[@kishaningithub]: https://github.com/kishaningithub
[@maikelvdh]: https://github.com/maikelvdh
[@martincostello]: https://github.com/martincostello
[@mateiidavid]: https://github.com/mateiidavid
[@mi-wada]: https://github.com/mi-wada
[@michaelgruenewald]: https://github.com/michaelgruenewald
[@mkj-is]: https://github.com/mkj-is
[@Mrtenz]: https://github.com/Mrtenz
[@mschuchard]: https://github.com/mschuchard
[@muzimuzhi]: https://github.com/muzimuzhi
[@naglis]: https://github.com/naglis
[@norwd]: https://github.com/norwd
[@ohkinozomu]: https://github.com/ohkinozomu
[@oppara]: https://github.com/oppara
[@peaceiris]: https://github.com/peaceiris
[@per-oestergaard]: https://github.com/per-oestergaard
[@politician]: https://github.com/politician
[@rasa]: https://github.com/rasa
[@ReinAchten-TomTom]: https://github.com/ReinAchten-TomTom
[@risu729]: https://github.com/risu729
[@saansh45]: https://github.com/saansh45
[@salmanmkc]: https://github.com/salmanmkc
[@sethvargo]: https://github.com/sethvargo
[@shogo82148]: https://github.com/shogo82148
[@sitiom]: https://github.com/sitiom
[@sksat]: https://github.com/sksat
[@sorairolake]: https://github.com/sorairolake
[@springmeyer]: https://github.com/springmeyer
[@srz-zumix]: https://github.com/srz-zumix
[@stefreak]: https://github.com/stefreak
[@suzuki-shunsuke]: https://github.com/suzuki-shunsuke
[@takaidohigasi]: https://github.com/takaidohigasi
[@takaram]: https://github.com/takaram
[@therealdwright]: https://github.com/therealdwright
[@tirimia]: https://github.com/tirimia
[@trim21]: https://github.com/trim21
[@vedantmgoyal9]: https://github.com/vedantmgoyal9
[@woa7]: https://github.com/woa7
[@xsc27]: https://github.com/xsc27
[@ybiquitous]: https://github.com/ybiquitous
[@zkoppert]: https://github.com/zkoppert

<!-- general link definitions -->

['Checks' document]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md
['Context availability' table]: https://docs.github.com/en/actions/writing-workflows/choosing-what-your-workflow-does/accessing-contextual-information-about-workflow-runs#context-availability
['Variables' feature]: https://docs.github.com/en/actions/learn-github-actions/variables
[AUR]: https://aur.archlinux.org/
[Apple Silicon support]: https://github.blog/changelog/2024-01-30-github-actions-macos-14-sonoma-is-now-available/
[Artifact attestations]: https://docs.github.com/en/actions/concepts/security/artifact-attestations
[Azure/functions-action]: https://github.com/Azure/functions-action
[CONTRIBUTING.md]: https://github.com/rhysd/actionlint/blob/main/CONTRIBUTING.md
[Check contexts availability]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#ctx-spfunc-availability
[Check special functions availability]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#ctx-spfunc-availability
[Checks done by actionlint]: https://github.com/rhysd/actionlint#checks
[Chocolatey]: https://chocolatey.org/
[Custom images]: https://docs.github.com/en/actions/how-tos/manage-runners/larger-runners/use-custom-images
[Docker image for linux/arm64]: https://hub.docker.com/layers/rhysd/actionlint/1.6.15/images/sha256-f63ee59f1846abce86ca9de1d41a1fc22bc7148d14b788cb455a9594d83e73f7?context=repo
[Documentation-3]: https://github.com/rhysd/actionlint/tree/v1.7.4/docs
[Documentation-4]: https://github.com/rhysd/actionlint/blob/v1.7.3/docs/checks.md
[GitHub CodeQL]: https://codeql.github.com/
[GitHub introduced recently]: https://github.blog/changelog/2022-09-26-github-actions-dynamic-names-for-workflow-runs/
[GitHub's announce]: https://github.blog/changelog/2026-02-05-github-actions-early-february-2026-updates/
[Go iterators]: https://pkg.go.dev/iter#hdr-Iterators
[Go template syntax]: https://pkg.go.dev/text/template
[GoReleaser no longer supports Homebrew formula update]: https://goreleaser.com/deprecations/#brews
[Homebrew cask]: https://github.com/rhysd/actionlint/blob/main/Casks/actionlint.rb
[Homebrew formula in this repository]: https://github.com/rhysd/actionlint/blob/main/HomebrewFormula/actionlint.rb
[Installation]: https://github.com/rhysd/actionlint#install
[Linux arm64 hosted runners]: https://github.blog/changelog/2025-01-16-linux-arm64-hosted-runners-now-available-for-free-in-public-repositories-public-preview/
[New `branch_protection_rule` event]: https://docs.github.com/en/developers/webhooks-and-events/webhooks/webhook-events-and-payloads#branch_protection_rule
[Nova.app]: https://nova.app
[Playground-2]: https://rhysd.github.io/actionlint#eJyFj0EKwjAQRfc9xV8I1UJbcJmVK+8xDYOpqUlwEkVq725apYgbV8PMe/Dne6cQkpiiOPtOVAFEljhP4Jqc1D4LqUsupnqgmS1IIgd5W0CNJCwKpGPvnbSatOHDbf/BwL2PRq0bYPmR9efXBdiMIwyJOfYDy7asqrZqBq9tucM0/TWXyF81UI5F0wbSlk4s67u5mMKFLL8A+h9EEw==
[Playground-3]: https://rhysd.github.io/actionlint#eJyNTksKwjAQ3fcUbyFUC0nBZVauvIakMZjY0gRnokjp3W3TUl26Gt53XugVYiJXFPfQkCoAtsTzBR6pJxEmQ2pSz0l0etayRGwjLS5AIJElBW3Yh55qo42zp+dxlQF/Vcjkxrw8O7UhoLVvhd0wwGlyZ99Z2pdVVVeyC6YtDxjHH3PUUxiyjtq0+mZpmzENVrDGhVyVN8r8V4bEMfGKhPP8bfw7dlliH1xHWso=
[Playground-4]: https://rhysd.github.io/actionlint/#eJxNjd0NwyAMhN89xS3AAmwDxBK0FCOMlfUDiVr16aTv/qR5dNNM1Hl8imqRph7nKJOJXhLVEzBZ51ZgWFMnq2TR2jRXw/Zu63/gBkDKnN7ftQethPF6GByOEOuDdXL/ldw+8eCUBZlrlQvntjLp
[Problem Matchers]: https://github.com/actions/toolkit/blob/master/docs/problem-matchers.md
[RE2]: https://github.com/google/re2/wiki/Syntax
[README.md]: https://github.com/rhysd/actionlint/blob/main/README.md
[SC1091]: https://github.com/koalaman/shellcheck/wiki/SC1091
[SC2050]: https://github.com/koalaman/shellcheck/wiki/SC2050
[SC2154]: https://github.com/koalaman/shellcheck/wiki/SC2154
[SC2157]: https://github.com/koalaman/shellcheck/wiki/SC2157
[SC2194]: https://github.com/koalaman/shellcheck/wiki/SC2194
[Super-Linter]: https://github.com/github/super-linter
[The download script-2]: https://github.com/rhysd/actionlint/blob/main/docs/install.md#download-script
[The official document-6]: https://docs.github.com/en/actions/reference/workflow-syntax-for-github-actions#jobsjob_idif
[The official document-7]: https://docs.github.com/en/actions/reference/workflow-syntax-for-github-actions#jobsjob_idstepsif
[The playground]: https://rhysd.github.io/actionlint/
[The table]: https://github.com/rhysd/actionlint/blob/main/all_webhooks.go
[Untrusted inputs]: https://docs.github.com/en/actions/security-guides/security-hardening-for-github-actions
[Usage]: https://github.com/rhysd/actionlint#usage
[VS Code extension for actionlint]: https://marketplace.visualstudio.com/items?itemName=arahata.linter-actionlint
[Webhooks supported by GitHub Actions]: https://docs.github.com/en/actions/reference/events-that-trigger-workflows#webhook-events
[YAML anchors and aliases]: https://yaml.org/spec/1.2.2/#71-alias-nodes
[YAML merge key]: https://yaml.org/type/merge.html
[`.github/actionlint-matcher.json`]: https://github.com/rhysd/actionlint/blob/main/.github/actionlint-matcher.json
[`Command`]: https://pkg.go.dev/github.com/rhysd/actionlint#Command
[`Deref` field]: https://pkg.go.dev/github.com/rhysd/actionlint#ArrayType
[`Linter.LintStdin`]: https://pkg.go.dev/github.com/rhysd/actionlint#Linter.LintStdin
[`LinterOptions`]: https://pkg.go.dev/github.com/rhysd/actionlint#LinterOptions
[`Project`]: https://pkg.go.dev/github.com/rhysd/actionlint#Project
[`README.md`]: https://github.com/rhysd/actionlint/blob/main/README.md
[`RuleBase`]: https://pkg.go.dev/github.com/rhysd/actionlint#RuleBase
[`SC2043`]: https://www.shellcheck.net/wiki/SC2043
[`WorkingDir` field of `LinterOptions` struct]: https://pkg.go.dev/github.com/rhysd/actionlint#LinterOptions
[`actionlint.AllContexts` map constant]: https://pkg.go.dev/github.com/rhysd/actionlint#pkg-variables
[`actionlint.ContainsExpression`]: https://pkg.go.dev/github.com/rhysd/actionlint#ContainsExpression
[`actionlint.Permissions`]: https://pkg.go.dev/github.com/rhysd/actionlint#Permissions
[`actionlint.RuleBase.Config`]: https://pkg.go.dev/github.com/rhysd/actionlint#RuleBase.Config
[`actionlint.WorkflowKeyAvailability()`]: https://pkg.go.dev/github.com/rhysd/actionlint#WorkflowKeyAvailability
[`actions/cache/restore`]: https://github.com/actions/cache/tree/main/restore
[`actions/cache/save`]: https://github.com/actions/cache/tree/main/save
[`artifact-metadata` permission]: https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#defining-access-for-the-github_token-scopes
[`case()` function]: https://docs.github.com/en/actions/reference/workflows-and-actions/expressions#case
[`check-checks` script]: https://github.com/rhysd/actionlint/tree/main/internal/rulecatalog/check-docs
[`deprecationMessage` property]: https://docs.github.com/en/actions/reference/workflows-and-actions/metadata-syntax#inputsinput_iddeprecationmessage
[`deprecationMessage`]: https://docs.github.com/en/actions/reference/workflows-and-actions/metadata-syntax#inputsinput_iddeprecationmessage
[`discussion` and `discussion_comment`]: https://docs.github.com/en/actions/reference/events-that-trigger-workflows#discussion
[`doc/api.md`]: https://github.com/rhysd/actionlint/tree/main/docs/api.md
[`doc/reference.md`]: https://github.com/rhysd/actionlint/tree/main/docs/reference.md
[`docs/checks.md`]: https://github.com/rhysd/actionlint/tree/main/docs/checks.md
[`docs/config.md`]: https://github.com/rhysd/actionlint/tree/main/docs/config.md
[`docs/install.md`]: https://github.com/rhysd/actionlint/tree/main/docs/install.md
[`docs/usage.md`]: https://github.com/rhysd/actionlint/tree/main/docs/usage.md
[`download-actionlint.bash`]: https://github.com/rhysd/actionlint/blob/main/distribution/install/download-actionlint.bash
[`download-actionlint.yaml`]: https://github.com/rhysd/actionlint/blob/main/distribution/install/download-actionlint.bash
[`exec.LookPath`]: https://pkg.go.dev/os/exec#LookPath
[`execabs.LookPath`]: https://pkg.go.dev/golang.org/x/sys/execabs#LookPath
[`generate-availability` script]: https://github.com/rhysd/actionlint/tree/main/internal/workflow/context/generate
[`gh` command]: https://cli.github.com/
[`github` context]: https://docs.github.com/en/actions/learn-github-actions/contexts#github-context
[`go-yaml/yaml@v3`]: https://github.com/go-yaml/yaml
[`image_version` workflow trigger]: https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#image_version
[`job.check_run_id` property]: https://docs.github.com/en/actions/reference/workflows-and-actions/contexts#job-context
[`jobs.<job_id>.snapshot` syntax]: https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#jobsjob_idsnapshot
[`jobs.<job_name>.environment.deployment` configuration]: https://docs.github.com/en/actions/how-tos/deploy/configure-and-manage-deployments/control-deployments#using-environments-without-deployments
[`macos-12` runner]: https://github.blog/changelog/2022-04-25-github-actions-public-beta-of-macos-12-for-github-hosted-runners-is-now-available/
[`macos-15`]: https://github.blog/changelog/2025-09-19-github-actions-macos-13-runner-image-is-closing-down/#what-you-need-to-do
[`macos-26-intel` runner label]: https://github.blog/changelog/2026-02-26-macos-26-is-now-generally-available-for-github-hosted-runners/
[`macos-26` and `macos-26-xlarge`]: https://github.blog/changelog/2025-09-11-actions-macos-26-image-now-in-public-preview/
[`merge_group` event]: https://docs.github.com/en/actions/writing-workflows/choosing-when-your-workflow-runs/events-that-trigger-workflows#merge_group
[`merge_group` workflow trigger]: https://github.blog/changelog/2022-08-18-merge-group-webhook-event-and-github-actions-workflow-trigger/
[`queue` configuration in workflow- and job-level `concurrency`]: https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#concurrency
[`runner.arch` context value]: https://docs.github.com/en/actions/learn-github-actions/contexts#runner-context
[`secrets: inherit` in reusable workflow]: https://docs.github.com/en/actions/using-workflows/workflow-syntax-for-github-actions#onworkflow_callsecretsinherit
[`self-hosted-runner.labels` config]: https://github.com/rhysd/actionlint/blob/main/docs/config.md
[`set-output` or `save-state`]: https://github.blog/changelog/2022-10-11-github-actions-deprecating-save-state-and-set-output-commands/
[`timezone` configuration in `on.schedule`]: https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#onschedule
[`ubuntu-20.04`]: https://github.com/actions/runner-images/issues/11101
[`ubuntu-22.04` runner]: https://github.blog/changelog/2022-05-10-github-actions-beta-of-ubuntu-22-04-for-github-hosted-runners-is-now-available/
[`ubuntu-slim` runner]: https://github.blog/changelog/2025-10-28-1-vcpu-linux-runner-now-available-in-github-actions-in-public-preview/
[`vars` context]: https://docs.github.com/en/actions/learn-github-actions/contexts#vars-context
[`windows-11-arm` runner]: https://github.blog/changelog/2025-04-14-windows-arm64-hosted-runners-now-available-in-public-preview/
[`windows-2019`]: https://github.blog/changelog/2025-04-15-upcoming-breaking-changes-and-releases-for-github-actions/#windows-server-2019-is-closing-down
[`yaml/go-yaml@v4`]: https://github.com/yaml/go-yaml
[a document]: https://github.com/rhysd/actionlint/blob/main/docs/install.md#asdf
[a script injection vulnerability]: https://securitylab.github.com/research/github-actions-untrusted-input/
[action metadata]: https://docs.github.com/en/actions/reference/workflows-and-actions/metadata-syntax
[actionlint playground]: https://rhysd.github.io/actionlint
[actions/dependency-review-action]: https://github.com/actions/dependency-review-action
[actions/github-script]: https://github.com/actions/github-script
[an official Docker image]: https://hub.docker.com/repository/docker/rhysd/actionlint
[an official package of Homebrew]: https://formulae.brew.sh/formula/actionlint
[asdf]: https://asdf-vm.com/
[calling reusable workflows in local directories]: https://docs.github.com/en/actions/using-workflows/reusing-workflows#calling-a-reusable-workflow
[cask package]: https://github.com/rhysd/actionlint/blob/main/Casks/actionlint.rb
[configuration variables]: https://docs.github.com/en/actions/learn-github-actions/variables
[document-2]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#if-cond-constant
[document-3]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#contexts-and-built-in-functions
[document-4]: https://github.com/rhysd/actionlint/blob/v1.7.4/docs/config.md
[document-5]: https://github.com/rhysd/actionlint/blob/main/internal/rulecatalog/check-docs/README.md
[document]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#yaml-anchors
[documentation-2]: https://github.com/rhysd/actionlint/blob/main/docs/install.md#homebrew
[documentation-5]: https://github.com/rhysd/actionlint#check-glob-pattern
[documentation]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#check-cron-syntax-and-timezone
[dorny/paths-filter]: https://github.com/dorny/paths-filter
[dropped on Dec 4, 2025]: https://github.blog/changelog/2025-09-19-github-actions-macos-13-runner-image-is-closing-down/
[dropped-2]: https://github.com/actions/runner-images/issues/10721
[dropped]: https://github.blog/changelog/2024-08-19-notice-of-upcoming-deprecations-and-breaking-changes-in-github-actions-runners/
[dtolnay/rust-toolchain]: https://github.com/dtolnay/rust-toolchain
[getsentry/paths-filter]: https://github.com/getsentry/paths-filter
[github/docs@179a6d3]: https://github.com/github/docs/commit/179a6d334e92b9ade8626ef42a546dae66b49951
[glob pattern syntax]: https://docs.github.com/en/actions/reference/workflow-syntax-for-github-actions#filter-pattern-cheat-sheet
[go-shellcheck]: https://github.com/wasilibs/go-shellcheck/
[go-yaml/go]: https://github.com/go-yaml/yaml
[here-2]: https://github.com/rhysd/actionlint/blob/main/internal/actioncatalog/generate/main.go#L51
[here]: https://github.com/rhysd/actionlint/releases/download/v1.7.3/actionlint_1.7.3_checksums.txt
[how to install actionlint with Nix package manager]: https://github.com/rhysd/actionlint/blob/main/docs/install.md#nix
[how to install actionlint with winget]: https://github.com/rhysd/actionlint/blob/main/docs/install.md#winget
[how to install specific version of `actionlint` binary with the download script]: https://github.com/rhysd/actionlint/blob/main/docs/install.md#download-script
[how to integrate actionlint to trunk.io]: https://github.com/rhysd/actionlint/blob/main/docs/usage.md#trunk
[input type of `workflow_dispatch` event]: https://docs.github.com/en/actions/learn-github-actions/contexts#inputs-context
[installation document]: https://github.com/rhysd/actionlint#on-ci
[instruction in 'Install' document]: https://github.com/rhysd/actionlint#ci-services
[integrate actionlint to Pulsar Edit]: https://web.pulsar-edit.dev/packages/linter-github-actions
[it is no longer supported]: https://github.blog/changelog/2022-08-09-github-actions-the-ubuntu-18-04-actions-runner-image-is-being-deprecated-and-will-be-removed-by-12-1-22/
[limits the interval to once every 5 minutes]: https://github.blog/changelog/2019-11-01-github-actions-scheduled-jobs-maximum-frequency-is-changing/
[macOS 11 runner was dropped on 6/28/2024]: https://github.blog/changelog/2024-05-20-actions-upcoming-changes-to-github-hosted-macos-runners/#macos-11-deprecation-and-removal
[mise package manager]: https://mise.jdx.dev/getting-started.html
[new `ref` and `commit` outputs]: https://github.com/actions/checkout/pull/1180
[no-hyperlinks convention]: https://no-hyperlinks.org/spec
[not allowed]: https://docs.github.com/en/actions/learn-github-actions/reusing-workflows#limitations
[octokit/request-action]: https://github.com/octokit/request-action
[officially dropped about 2 years ago-2]: https://github.blog/changelog/2021-10-19-github-actions-the-windows-2016-runner-image-will-be-removed-from-github-hosted-runners-on-march-15-2022/
[officially dropped about 2 years ago]: https://github.blog/changelog/2022-07-20-github-actions-the-macos-10-15-actions-runner-image-is-being-deprecated-and-will-be-removed-by-8-30-22/
[outputs in JSON format]: https://github.com/rhysd/actionlint/blob/main/docs/usage.md#format-error-messages
[permission scopes]: https://docs.github.com/en/actions/reference/authentication-in-a-workflow#permissions-for-the-github_token
[playground page]: https://rhysd.github.io/actionlint/
[playground]: https://rhysd.github.io/actionlint/
[popular]: https://github.com/search?q=fromJSON%28%27+lang%3Ayaml&type=code
[pre-commit]: https://pre-commit.com/
[public beta]: https://github.com/actions/virtual-environments/issues/3949
[public preview]: https://github.blog/changelog/2024-12-19-windows-server-2025-is-now-in-public-preview/
[pyflakes]: https://github.com/PyCQA/pyflakes
[recently added to GitHub Actions as beta]: https://docs.github.com/en/actions/security-guides/using-artifact-attestations-to-establish-provenance-for-builds
[recently introduced as beta]: https://github.blog/changelog/2024-05-14-github-hosted-runners-public-beta-of-ubuntu-24-04-is-now-available/
[removed from GitHub Actions at the end of September]: https://github.com/actions/virtual-environments/issues/3287
[reusable workflows]: https://docs.github.com/en/actions/learn-github-actions/reusing-workflows
[reviewdog]: https://github.com/reviewdog/reviewdog
[rhysd/actionlint]: https://github.com/rhysd/actionlint
[rule document-2]: https://github.com/rhysd/actionlint/blob/v1.7.4/docs/checks.md#untrusted-inputs
[rule document-3]: https://github.com/rhysd/actionlint/blob/v1.7.4/docs/checks.md#check-shellcheck-integ
[rule document]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#if-cond-constant
[rust-cache]: https://github.com/Swatinem/rust-cache
[scoop]: https://scoop.sh/
[script to scrape the table]: https://github.com/rhysd/actionlint/tree/main/internal/webhook/generate
[script-2]: https://github.com/rhysd/actionlint/tree/main/internal/webhook/generate
[script]: https://github.com/rhysd/actionlint/tree/main/tools/matcher
[shellcheck rule document]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#check-shellcheck-integ
[table of webhook activity types]: https://github.com/rhysd/actionlint/blob/main/all_webhooks.go
[the CI workflow]: https://github.com/rhysd/actionlint/actions/workflows/generate.yaml
[the Docker image-2]: https://github.com/rhysd/actionlint/blob/main/docs/usage.md#docker
[the Docker image]: https://hub.docker.com/r/rhysd/actionlint
[the SARIF format]: https://docs.oasis-open.org/sarif/sarif/v2.1.0/sarif-v2.1.0.html
[the actionlint extension]: https://extensions.panic.com/extensions/org.netwrk/org.netwrk.actionlint/
[the check doc]: https://github.com/rhysd/actionlint#check-shellcheck-integ
[the check document-2]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#if-cond-always-true
[the check document-3]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#check-type-check-expression
[the check document]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#check-comparison-types
[the code example]: https://pkg.go.dev/github.com/rhysd/actionlint/#example_Linter_yourOwnRule
[the contexts document]: https://docs.github.com/en/actions/learn-github-actions/contexts#github-context
[the document-10]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#id-naming-convention
[the document-11]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#workflow-dispatch-event-validation
[the document-12]: https://github.com/rhysd/actionlint/blob/main/docs/usage.md#vs-code
[the document-13]: https://github.com/rhysd/actionlint/blob/main/docs/usage.md#use-actionlint-on-github-actions
[the document-14]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#webhook-events-validation
[the document-15]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#check-types-of-inputs-and-secrets-in-reusable-workflow
[the document-16]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#check-outputs-of-reusable-workflow
[the document-17]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#job-id-naming-convention
[the document-18]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#untrusted-inputs
[the document-19]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#check-workflow-dispatch-events
[the document-20]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#check-reusable-workflows
[the document-21]: https://github.com/rhysd/actionlint/blob/main/docs/usage.md#problem-matchers
[the document-22]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#check-runner-labels
[the document-23]: https://github.com/rhysd/actionlint#check-popular-action-inputs
[the document-24]: https://github.com/rhysd/actionlint#check-contextual-step-object
[the document-25]: https://github.com/rhysd/actionlint#permissions
[the document-2]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#detect-outdated-popular-actions
[the document-3]: https://github.com/rhysd/actionlint/blob/main/docs/usage.md#pulsar-edit
[the document-4]: https://github.com/rhysd/actionlint/blob/main/docs/usage.md#format-error-messages
[the document-5]: https://github.com/rhysd/actionlint/blob/main/docs/usage.md#pre-commit
[the document-6]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#check-deprecated-workflow-commands
[the document-7]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#check-inputs-and-secrets-in-workflow-call
[the document-8]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#check-workflow-call-syntax
[the document-9]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#check-outputs-of-workflow-call-in-downstream-jobs
[the document]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#deprecated-inputs-usage
[the download script]: https://github.com/rhysd/actionlint/blob/main/distribution/install/download-actionlint.bash
[the example Go template]: https://github.com/rhysd/actionlint/blob/main/testdata/format/sarif_template.txt
[the installation document]: https://github.com/rhysd/actionlint/blob/main/docs/install.md
[the instruction]: https://github.com/rhysd/actionlint#homebrew-on-macos
[the issue form]: https://github.com/rhysd/actionlint/issues/new
[the new input type syntax for `workflow_dispatch` event]: https://github.blog/changelog/2021-11-10-github-actions-input-types-for-manual-workflows/
[the official announcement]: https://github.blog/changelog/2022-08-22-github-actions-improvements-to-reusable-workflows-2/
[the official contexts document]: https://docs.github.com/en/actions/learn-github-actions/contexts#github-context
[the official document-2]: https://docs.github.com/en/actions/using-github-hosted-runners/using-larger-runners#running-jobs-on-your-runner
[the official document-3]: https://docs.github.com/en/actions/learn-github-actions/contexts#context-availability
[the official document-4]: https://docs.github.com/en/actions/using-workflows/workflow-syntax-for-github-actions#run-name
[the official document-5]: https://docs.github.com/en/actions/using-workflows/reusing-workflows#using-outputs-from-a-reusable-workflow
[the official document]: https://docs.github.com/en/actions/learn-github-actions/expressions#operators
[the pre-commit document]: https://github.com/rhysd/actionlint/blob/main/docs/usage.md#pre-commit
[the recent change of GitHub Actions]: https://github.blog/changelog/2022-06-10-github-actions-inputs-unified-across-manual-and-reusable-workflows/
[the replacement of `${{ }}`]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#shellcheck-integration-for-run
[the rule document-2]: https://github.com/rhysd/actionlint#check-pyflakes-integ
[the rule document]: https://github.com/rhysd/actionlint/blob/main/docs/checks.md#untrusted-inputs
[the shellcheck's official document]: https://github.com/koalaman/shellcheck/wiki/Integration#environment-variables
[the usage document-2]: https://github.com/rhysd/actionlint/blob/main/docs/usage.md#pre-commit
[the usage document-3]: https://github.com/rhysd/actionlint/blob/main/docs/usage.md#docker
[the usage document-4]: https://github.com/rhysd/actionlint/blob/main/docs/usage.md#format
[the usage document]: https://github.com/rhysd/actionlint/blob/main/docs/usage.md#nova
[they are available in beta]: https://github.com/actions/runner-images?tab=readme-ov-file#available-images
[virtual-environments#4856]: https://github.com/actions/virtual-environments/issues/4856
[was recently relaxed]: https://github.blog/changelog/2025-12-04-actions-workflow-dispatch-workflows-now-support-25-inputs/
[will reach the end of life on November 12]: https://github.blog/changelog/2024-09-25-end-of-life-for-actions-node16/
[you need to configure your variables in your repository]: https://github.com/rhysd/actionlint/blob/main/docs/config.md
