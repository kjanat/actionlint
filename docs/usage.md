# Usage

## `actionlint` command

With no arguments inside a Git repository, `actionlint` checks the repository's workflows and
`action.yml`/`action.yaml` manifests. Outside a repository, it prints help and exits 0.
`actionlint check` reports an error outside a repository. If discovery finds no inputs, the check exits 3.

```sh
actionlint check
```

Pass workflow paths to check only those files.

```sh
actionlint path/to/workflow1.yaml path/to/workflow2.yaml
```

A directory argument is a search root. actionlint finds action manifests and YAML files below
`.github/workflows`, including in nested repositories. Each repository uses its own Git ignore rules,
configuration and plugins.

Directories and globs respect configured file filters and Git ignore rules. A file named literally
overrides both. Use `--no-ignore` to scan ignored files. Quote globs so actionlint expands them the
same way in every shell.

```sh
actionlint .
actionlint .github/
actionlint check .github/workflows/ .github/actions/
actionlint '~/projects/*'
actionlint ~/projects --no-ignore
```

Use `-C DIR` to run from another directory. Repeated relative `-C` values build on the previous one:

```sh
actionlint -C path/to/repository .github/
actionlint -C path/to/repository -C testdata .
```

You can mix workflows and actions in one invocation:

```sh
actionlint .github/workflows/ci.yml .github/actions/build/action.yml
```

Use [file exclusions](config.md) to omit fixtures or generated actions.

Pass `-` to read workflow source from stdin.

```sh
cat path/to/workflow.yaml | actionlint -
```

`actionlint --help` lists common options. `actionlint check --help` lists all checking options. See
[the online command manual][cmd-manual] for the full reference.

### Commands and compatibility

Options may come before or after filenames. Legacy single-dash names such as `-format` still work.
Use `--` to treat every remaining argument as a filename.

```sh
actionlint
actionlint workflow.yml
actionlint check workflow.yml --output-format=json
actionlint check --stdin-filename=.github/workflows/ci.yml -
actionlint config show --origin
actionlint rules expression
actionlint doctor
actionlint version
```

Use `--stdin-filename=action.yml` to check action metadata from stdin. `--stdin-filename` requires
`-` among the inputs. Without `-`, actionlint exits with status 2 and prints the corrected command.

```sh
actionlint -- --workflow.yml
actionlint ./version
actionlint check version --json
```

`--help-legacy` lists the old option names.

`check --color=auto|always|never` controls color. Bare `--color` means `always`.

Pretty diagnostics make URLs clickable through OSC 8 terminal hyperlinks.
`--hyperlinks=auto|always|never` controls them.

```sh
actionlint --hyperlinks=always --help
actionlint check --hyperlinks=never --help
actionlint doctor --hyperlinks=always
```

Put root color and hyperlink flags before `--help`.

Through npm, these forms pass the help flag to actionlint:

```sh
npx @kjanat/actionlint --help
npm exec --package=@kjanat/actionlint -- actionlint --help
```

### Output and machine-readable metadata

```sh
actionlint check --json
actionlint check --output-format=jsonl
actionlint check --output-format=sarif --output-file=actionlint.sarif
actionlint check --output-format=github
actionlint check --output-format=gcc
actionlint check --template-file=report.tmpl
actionlint check --help --json
actionlint version --json
```

`--output-format` accepts `text`, `pretty`, `oneline`, `gcc`, `json`, `jsonl`, `sarif` and `github`.
`pretty` is the default. Repeat `--output-format` to render several formats in order.

Set `output.formats`, `output.log-level`, `output.summary`, `output.network-stats` and `output.quiet`
in the configuration file to change the defaults. CLI flags override environment settings, which
override configured defaults.

`gcc` emits one `file:line:column: severity: message [code]` line per finding. `--template`, its
alias `--format`, and `--template-file` render [Go templates](#format-error-messages). A template
cannot be combined with a built-in output format.

```sh
actionlint check --output-format=pretty --diagnostic-width=80 --color=auto
```

`--diagnostic-width` accepts 40 to 400 columns and requires `pretty`. The default is 100. Each
`pretty` diagnostic shows its rule's configuration path. `actionlint rules RULE` explains the rule.

JSON returns a versioned document. Positions use one-based Unicode character columns, and the end
position is exclusive.

The CLI and the Action share [one result contract](results.md). JSON Lines emits one diagnostic per
line and nothing for a clean result.

Check results go to stdout or to `--output-file PATH`. actionlint replaces a report only after analysis completes. Logs and errors go to
stderr.

```sh
actionlint --strict
actionlint --experimental
actionlint check --strict --experimental
```

`--strict` enables stable `correctness`, `security` and `suspicious` rules. `--experimental`
enables nursery rules. Explicit rule exceptions in configuration still apply.
`lint.experimental: true` enables nursery rules in configuration.

To check matrix jobs whose sibling legs can cancel each other through a shared concurrency key, enable the nursery
rule `suspicious.matrix-concurrency-collision`. The check requires a known matrix, `cancel-in-progress: true`, and
nonempty shared keys on the job's reachable events. Explicit queue policies, `max-parallel: 1`, and unresolved values
are left alone. Enable only this rule with:

```yaml
lint:
  rules:
    suspicious:
      matrix-concurrency-collision: warn
```

Use workflow-level concurrency when the intent is to cancel superseded runs. For job-level cancellation, include the
matrix values needed to distinguish sibling jobs. See [GitHub's concurrency documentation](https://docs.github.com/en/actions/how-tos/write-workflows/choose-when-workflows-run/control-workflow-concurrency).

`--log-level` selects the messages that actionlint prints on stderr about its own run. Findings print
at every level, and the level never changes the exit status.

| Level            | Prints on stderr                                                                        |
| ---------------- | --------------------------------------------------------------------------------------- |
| `info` (default) | The summary, the files `fix` wrote, actionlint's warnings and errors that stop the run. |
| `warn`           | actionlint's warnings and errors that stop the run.                                     |
| `error`          | Errors that stop the run.                                                               |
| `silent`         | Only the messages that print at every level.                                            |

`--quiet` is the same as `--log-level=warn`. When both are set, the quieter level applies.
`--summary=false` hides the summary at `info`.

These messages print at every level:

- Errors in the command line.
- The warning that an offline run could not complete. That run exits with status 0.
- The output of `--verbose`, `--debug` and `--network-stats`.

When `fix` fails after it wrote files, it names them at `info`, `warn` and `error`. `silent` hides
them.

`--log-level=none` and `--log-level=debug` are invalid. Use `silent` and `--debug`. In JSON modes,
stderr carries newline-delimited JSON records under the same rules. At `silent`, a JSON check that
fails after it found findings still writes its failure record with those findings.
Check the exit status before you
treat empty stdout as success.

Findings from remote actions carry `origin: "dependency"` in JSON and a `dependency:` prefix in
pretty output, such as `info[dependency:shellcheck] SC2086`. By default, pretty output prints one
`dependency:` line per remote action with its finding counts. Under that line, each `used by` line
names a step that uses the action, with the step's position and its `uses:` value.
`--dependency-findings=full` shows each finding in full.

`--help --json` describes commands, flags and exit codes. `version --json` prints build metadata.
`actionlint --quiet --version` and `actionlint --quiet version` print only the version number.

`--verbose` prints the run details as `verbose:` lines. `--debug` prints actionlint's internal debugging
output. Each works without the other and without a log level, so `--verbose --log-level=error` prints
the run details and only errors that stop the run. `--quiet` on the command line turns both off.
The run details show the inputs and settings behind the findings. Each `rules at` line
groups the rules that ran by maturity, effective level and the setting that chose the level.
`default` marks the built-in selection. It keeps recommended stable rules at their declared level
and sets nursery rules and stable rules outside the recommended set to `off`. Without
`--experimental`, the `experimental` line shows the effective nursery selection, such as
`experimental: unset (effective true from lint.experimental)`. Compare these lines when two runs
disagree:

```text
verbose: repository: /src/app at HEAD 4addf20f4554 (dirty, 2 changed paths)
verbose:   uncommitted linted file: .github/workflows/ci.yml
verbose: file: .github/workflows/ci.yml sha256:734e62c28dc1
verbose: config: .github/actionlint.yaml for project /src/app
verbose:   config file: .github/actionlint.yaml sha256:0f4983a108b9
verbose:   setting: /lint/rules/security/unpinned-reference/level = "error" (.github/actionlint.yaml:4)
verbose: ignore: --ignore unpinned-reference
verbose: ignore: config rule=shellcheck file=.github/workflows/ci.yml (.github/actionlint.yaml:6)
verbose: ignore: inline script-injection (.github/workflows/ci.yml:9)
verbose: plugin: github.com/kjanat/actionlint-plugin-shellcheck v0.3.1 sha256:6c5ec0746a00 active
verbose: tool: ruff inactive (disabled in configuration)
verbose: network: online
verbose: GitHub token: from GH_TOKEN
verbose: cache: /home/me/.cache/actionlint
verbose: network requests: 2
verbose: failed network requests: 0
verbose: metadata cache hits: 37
verbose: metadata cache misses: 2
verbose: resolver cache hits: 0
verbose: remote metadata: 39 available
verbose: strict: true
verbose: experimental: true
verbose: no-ignore: false
verbose: rules run: 41
verbose: rules at on from --strict (stable): expression, id, script-injection
verbose: rules at error from lint.rules.security.unpinned-reference (stable): unpinned-reference
verbose: rules at warn from --experimental=true (nursery): errexit-status
verbose: rule script-injection: 1 collected, 0 reported
verbose: rule unpinned-reference: 2 collected, 0 reported
```

A `rule` line counts the findings that the rule collected and the diagnostics that remain after
suppressions, levels and ignores. Suppression evaluation adds `inline-suppression`,
`forbidden-suppression` and `unused-suppression` findings, and their lines count these findings
separately:

```text
verbose: rule inline-suppression: 0 collected, 1 added during suppression evaluation, 1 reported
```

JSON results list the plugins and tools in `providers` and every rule that ran in `rules`. See [analyzer coverage](results.md#analyzer-coverage).

`--offline` blocks network requests for every command. Download dependencies before you disconnect:

```sh
actionlint cache warm .github/workflows
actionlint check --offline .github/workflows
```

`cache warm` downloads plugins and remote action metadata and prints the cache directory to save in
CI.

```sh
actionlint cache dir
actionlint cache list --json
actionlint cache prune --older-than 168h --dry-run
actionlint cache prune --older-than 168h
actionlint cache clean --dry-run
actionlint cache clean
```

`cache prune` removes downloads older than 30 days by default. `cache clean` removes everything
except plugin revocation records.

Offline checks warn about missing dependencies. A missing required config or plugin produces a
warning and exit status 0, except `config init --offline`, which exits with status 3 when default
plugins are not cached so no config file is created.
The verbose metadata summary counts verified Dockerfile-only actions as unavailable with the reason `dockerfile-only` because they lack a YAML manifest. The default GitHub resolver warns when matching upstream refs resolve to different targets. See [remote action metadata](remote-actions.md) for lookup order and resolver configuration.

### Network accounting

`--network-stats` writes grouped network statistics as a final JSON record on stderr:

```sh
actionlint check --network-stats --output=json .github
```

Each group names the host, request kind, purpose and priority. `credentials` is `provided`,
`absent` or `unknown`. The field does not show whether the server accepted them. Reports exclude
credential values, request paths and query strings.

`attempts` counts transport attempts, including retries and redirects. `failures` counts transport
errors and HTTP error responses. `failure_causes` splits `failures` by cause: an HTTP status such as
`HTTP 502`, or `timeout`, `canceled`, `DNS lookup failed`, `TLS handshake failed`,
`connection closed`, `response too large` or `transport error`. `quota_rejections` counts rejections before transport
for observed limits or reservations.

External resolvers can add a `network` request report to their response:

```json
{
  "network": {
    "all_requests_reported": true,
    "requests": [
      {
        "host": "github.com",
        "request_kind": "git",
        "credentials": "unknown",
        "attempts": 1,
        "failures": 0
      },
      {
        "host": "api.github.com",
        "request_kind": "rest",
        "credentials": "provided",
        "attempts": 2,
        "failures": 0
      }
    ]
  }
}
```

Set `all_requests_reported` only when the report includes every attempt. Supported kinds are
`http`, `rest`, `graphql`, `git` and `oci`. Without the field, actionlint counts the resolver's
calls under `unreported_resolver_calls`.

### Configuration inspection

```sh
actionlint check --config=other.yml workflow.yml
actionlint check --no-config workflow.yml
actionlint config init
actionlint config init --toml
actionlint config init --jsonc
actionlint config path
actionlint config show --origin
actionlint config validate
actionlint config schema
```

Repository discovery looks for `.github/actionlint.yaml`, `.github/actionlint.yml`,
`.github/actionlint.json`, `.github/actionlint.jsonc`, then `.github/actionlint.toml`.
[Configuration file discovery](config.md#configuration-file-discovery) defines the search, errors,
symbolic links and file name case. `--no-config` skips project configuration but still loads
[shared network policies](config.md#shared-defaults-and-restrictions).

When checking the current repository, actionlint looks for workflows under a linked `.github` directory. The link
may point inside the checkout or outside all repositories. Discovery skips the linked workflows directory or
individual files within it if they point into another checkout. Other local files remain eligible. Automatic
plugin selection separately [checks configuration links](config.md#symbolic-links) and stops the check if
`.github` points into another checkout. Use `--no-config` to skip project configuration.

`config show --origin` adds the source of each value. `config validate` runs the same validation as
analysis and skips the stricter JSON Schema checks. `config schema` includes tool providers from
plugins.

`config init` creates `.github/actionlint.yaml`. `--json`, `--jsonc`, `--toml` or `--yml` selects
another format. The command refuses to run when a config file exists.

`rules` lists checks, and `rules NAME` explains one. `doctor` reports the selected config and
resolves tool commands without running them.

### Runner support

`runner-support` warns when a runner is deprecated or unsupported on the selected service. A
GitHub.com retirement does not apply to GHES.

In GitHub Actions, actionlint reads the service from `GITHUB_SERVER_URL`. For local checks, set
`repository.service` in configuration or pass it:

```sh
actionlint check --runner-service github.com workflow.yml
actionlint check --runner-service ghes --runner-service-version 3.19 workflow.yml
```

`--runner-service` overrides `GITHUB_SERVER_URL`. With the flag set, actionlint leaves the variable
unread.

`--as-of YYYY-MM-DD` evaluates lifecycle events on a fixed UTC date. Unknown support data never
produces a violation. See [dated runner support](plugins.md#dated-runner-support).

### Action inputs and pre-hooks

Local and remote Docker actions accept `args` and `entrypoint` case-insensitively alongside their declared inputs. A confirmed Dockerfile-only action accepts those two names and reports other inputs. A direct `docker://` step accepts additional input names. Its `with.args` and `with.entrypoint` values must be scalars. An empty `with.entrypoint` keeps the image's default executable.

In a Docker action manifest, `runs.entrypoint` must be nonempty when present. It selects the executable for the main command. A `runs.args` sequence supplies the arguments after expression evaluation, even when the sequence is empty. When the manifest omits either field, the runner uses the corresponding caller input. The `container-action-override-precedence` rule reports this precedence at info level when the caller supplies the same field. An action can still read caller inputs in its argument templates or environment. Declaring an ordinary input named `entrypoint` or `args` suppresses the corresponding advisory.

GitHub's workflow syntax reference says that JavaScript actions with no inputs can use `with.entrypoint`. The runner warns about an undeclared `entrypoint` even when the manifest declares zero inputs. JavaScript actions can declare it as an ordinary input and read `INPUT_ENTRYPOINT`. The runner starts the script named by `runs.main`. [Workflow syntax](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#jobsjob_idstepswithentrypoint) and [runner input validation](https://github.com/actions/runner/blob/a5af204a857807848fd3e6c2a52da83ede3095d9/src/Runner.Worker/ActionRunner.cs).

Supplying a deprecated action input produces `deprecated-input` even when the action requires it. Omitting a required input without a default produces `required-input`.

The `local-action-pre-hook` warning identifies a `uses: ./path` call whose pre-stage the runner skips. This includes JavaScript `runs.pre`, Docker `runs.pre-entrypoint`, and composite actions with a resolved repository step that has a pre-stage. A pre-condition controls a registered hook. A post-hook alone does not create a pre-stage.

### Lifecycle notification policies

Named policies decide when a known support deadline produces information, a warning or an error.

```toml
[repository]
service = "github.com"

[[lint.lifecycle.policies]]
id          = "prepare-for-support-removal"
description = "Give teams time to migrate before support ends."

[lint.lifecycle.policies.match]
subjects = ["runners", "action-runtimes", "language-runtimes"]
events   = ["support-ends"]
services = ["github.com", "github-data-residency"]

[[lint.lifecycle.policies.notifications]]
starts   = { before = "180d" }
severity = "info"

[[lint.lifecycle.policies.notifications]]
starts   = { before = "90d" }
severity = "warning"

[[lint.lifecycle.policies.notifications]]
starts   = { on = "effective-date" }
severity = "error"
```

With this policy, notifications start 180 UTC days before the deadline. They become warnings at 90
days and errors on the date itself. Boundaries are inclusive.

The events are `support-ends`, `support-starts` and `runtime-replaced`. `before` takes whole days
such as `30d`. `on` accepts `effective-date`. The highest severity wins when several policies match.

A policy with the same ID replaces the inherited one through `extends`. File overrides can require
an earlier migration for some workflows:

```toml
[[overrides]]
includes = [".github/workflows/release.yml"]

[[overrides.lint.lifecycle.policies]]
id          = "release-workflows-must-migrate-early"
description = "Require release workflows to migrate at least 30 days early."

[overrides.lint.lifecycle.policies.match]
subjects = ["runners", "action-runtimes", "language-runtimes"]
events   = ["support-ends"]

[[overrides.lint.lifecycle.policies.notifications]]
starts   = { before = "30d" }
severity = "error"
```

An explicit rule severity such as `runner-support = "error"` applies to every optional
notification from that rule. `off` disables them.

### Required lifecycle policies in CI

A CI administrator can require policies that project settings cannot weaken:

```sh
actionlint check --enforce-policy https://example.org/actionlint/required.toml
```

The file accepts only `lint.lifecycle.policies` and `extends`. Repeat `--enforce-policy` for several
files. A project may raise a required severity but cannot lower or suppress it.

Cache required policies before an offline check:

```sh
actionlint cache warm --enforce-policy https://example.org/actionlint/required.toml
actionlint check --offline --enforce-policy https://example.org/actionlint/required.toml
```

A missing or invalid required policy is an error.

### Shell completion

`completion <shell>` prints a completion script for `bash`, `fish`, `powershell` or `zsh`. `auto`
detects the shell from `$SHELL`. Bash needs `bash-completion`, and Zsh needs `compinit`. Regenerate
saved scripts after upgrading.

```sh
mkdir -p ~/.local/share/bash-completion/completions
actionlint completion bash >~/.local/share/bash-completion/completions/actionlint
```

```sh
mkdir -p ~/.config/fish/completions
actionlint completion fish >~/.config/fish/completions/actionlint.fish
```

Load the PowerShell script from your profile:

```powershell
New-Item -ItemType Directory -Force (Split-Path -Parent $PROFILE) | Out-Null
actionlint completion powershell | Out-File -Append -Encoding utf8 $PROFILE
```

To load it into the current session only:

```powershell
actionlint completion powershell | Out-String | Invoke-Expression
```

### Ignore some errors

Every rule supports [inline suppression comments](config.md#inline-diagnostic-suppressions) with a
rule name, a diagnostic code or a `rule/code` pair and an optional reason. Put the comment on the reported line, or use
`actionlint:ignore-next-line` on the line before. A directive on a YAML block scalar header covers
its body.

```yaml
cache-mode: write # actionlint:ignore cache-write-untrusted -- this job runs reviewed default-branch code only
```

`unused-suppression` reports inline selectors and configured ignores that match no findings.
To audit all configured ignores, check the whole repository. A partial run reports an ignore
only if it covers every file the ignore could select. `actionlint fix` removes unused inline
selectors.

Local actions need their `action.yml` or `action.yaml` at lint time. For generated actions,
[map the runtime path to its source](config.md#local-action-source-mappings) or suppress the
finding:

```yaml
- uses: ./generated-action # actionlint:ignore missing-local-action
```

[Reusable ignores](config.md#reusable-ignores) declare an exception once for matching files, jobs,
steps or action references.

`--ignore` filters findings by rule name or diagnostic code. Use `rule/code` to limit a code to one
rule. Ignored findings do not affect the exit status.

```sh
actionlint check --ignore missing-permissions --ignore SC2086 workflow.yml
actionlint check --ignore shellcheck/SC2086 workflow.yml
actionlint check --ignore syntax-check/unknown-key workflow.yml
```

A selector that names `action` stops the run with exit status 2. Use the rule IDs in
[Action rule split](config-migration.md#action-rule-split).

`--ignore-regex` filters by an [RE2][re2] pattern. The pattern matches the message and
`CODE: message`.

```sh
actionlint --ignore-regex 'SC2086:' --ignore-regex 'label ".+" is unknown'
```

`--tool ID` runs a tool with its command on `PATH`. `--tool ID=COMMAND` sets the command.
`--no-tool ID` disables one tool, and `--no-tools` disables every external linter.

```sh
actionlint --no-tool shellcheck
actionlint --no-tools
actionlint --tool shellcheck='shellcheck -e SC2086'
```

ShellCheck and Ruff run as registry Wasm plugins by default. The first online check downloads them.

Downloads honor `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY`. A proxy receives the hostname of each
download and resolves it. Outside a proxy, repository configuration can select only downloads whose
hostnames resolve to public addresses. A plugin or registry URL on the command line can resolve to
any address. If `plugins.actionlint.kjanat.dev` resolves to a private address on your network, use
this command.

```sh
actionlint check --trust-default-plugin-registry .
```

The flag lets the HTTP client use its normal DNS and TLS settings for the built-in registry when
actionlint selects its default plugins. HTTPS registries declared in repository configuration still
require public addresses outside a proxy.

When no published release of a default plugin loads in this actionlint, the check skips that plugin
and prints a warning. A default plugin's download is checked when the check first needs it. When the
download fails the checks, actionlint records the release as unloadable and selects the next
loadable release. A Ruff engine that fails this way is skipped for the current check.
Use `--tool shellcheck` or `--tool ruff` to run an installed native executable. See
[Ruff configuration](config.md#ruff) for Python checks.

The v1 options `-shellcheck` and `-pyflakes` print deprecation warnings. `-pyflakes` never runs its
command and selects Ruff's `F` rules.

Repository configuration can select native executables through `tools.<name>.backend.process`.
Pass `--allow-config-processes` only when you trust the whole configuration, including inherited
files. The `ACTIONLINT_TOOL_<ID>_*` variables configure
[executables, arguments and environments](env.md#external-linters).

ShellCheck runs in the step's working directory. Write file paths in the `--tool shellcheck` command as absolute paths.
actionlint sets ShellCheck's output format and input. Do not pass `-f`, `--format` or file
arguments.

actionlint passes `--norc` by default. Set [`tools.shellcheck.config`](config.md#shellcheck) to an
inline mapping or an rc file.

### Report only new findings

`actionlint check --new-from-rev REV` reports only the findings that the commit `REV` lacks. Use it
to gate a pull request on the findings it adds.

```sh
actionlint check --new-from-rev origin/main
```

actionlint checks the same files again as they were at `REV`, with the current configuration. Files
that the configuration extends or names, such as tool backends, come from the current checkout. Each finding at `REV` hides one current finding with the same rule,
file, job, step, message subject, line text and column. A step is identified by its `id`, then its
`name`. Steps with neither match any step of the same job. The message subject is the message up
to the end of its first quoted value, with line and column numbers removed. A finding that moves to
another line together with its text stays hidden. actionlint follows files that Git detects as
renamed since `REV`. Files that `REV` lacks report every finding. The exit status counts only the
reported findings. `--verbose` prints how many findings `REV` already has.

`REV` must be a commit in the local repository. A partial clone fetches the missing files of `REV`
from its promisor remote, and `--offline` stops that fetch. In a pull request workflow, fetch the history before
the check:

```yaml
- uses: actions/checkout@v7
  with: { fetch-depth: 0, persist-credentials: false }
- env:
    BASE: ${{ github.event.pull_request.base.sha }}
  run: actionlint check --new-from-rev "$BASE"
```

<a id="format"></a>

### Format error messages

Use `-format` to format error messages with [Go template syntax][go-template].

#### Example: Markdown

````sh
actionlint -format '
{{range $err := .}}### Error at line {{$err.Line}}, col {{$err.Column}} of `{{$err.Filepath}}`

{{$err.Message}}

```plaintext
{{$err.Snippet}}
```

{{end}}
'
````

#### Formatting syntax

In a template, `.` is a sequence of error objects. Iterate over it with `range`:

```text
{{range $err := .}} this part iterates error objects with the iteration variable $err {{end}}
```

The error object has these fields.

<!-- dprint-ignore-start -->

| Field                | Description                                           | Example                                                             |
| -------------------- | ----------------------------------------------------- | ------------------------------------------------------------------- |
| `{{$err.Snippet}}`   | Code snippet to indicate error position               |  <code>          node_version: 16.x\n          ^~~~~~~~~~~~~</code> |
| `{{$err.Kind}}`      | Name of rule the error belongs to                     | `expression`                                                        |
| `{{$err.Code}}`      | Native diagnostic identifier, when supplied           | `SC2086`                                                            |
| `{{$err.Severity}}`  | Diagnostic level; empty means error                   | `info`                                                              |
| `{{$err.Filepath}}`  | Canonical relative file path of the error position    | `.github/workflows/ci.yml`                                          |
| `{{$err.Line}}`      | Line number of the error position (1-based)           | `9`                                                                 |
| `{{$err.Column}}`    | Column number of the error's start position (1-based) | `11`                                                                |
| `{{$err.EndColumn}}` | Column number of the error's end position (1-based)   | `23`                                                                |

<!-- dprint-ignore-end -->

actionlint adds these template actions.

| Action             | Description                                                                      | Example usage                             |
| ------------------ | -------------------------------------------------------------------------------- | ----------------------------------------- |
| `json x`           | Serialize `x` as JSON string followed by newline character                       | `{{json $err}}`                           |
| `escapeData x`     | Escape string `x` for a GitHub Actions command body (`%`, CR, LF)                | `{{$err.Snippet \| escapeData}}`          |
| `escapeProperty x` | Escape string `x` for a GitHub Actions command property (also `:` and `,`)       | `{{$err.Filepath \| escapeProperty}}`     |
| `toPascalCase x`   | Convert `x` into PascalCase (e.g. 'foo-bar' to 'FooBar')                         | `{{toPascalCase $err.Kind}}`              |
| `allKinds`         | Return an array of kind objects. The kind object is explained in the below table | `{{range $ = allKinds}}{{$.Name}}{{end}}` |
| `getVersion`       | Return the version of actionlint as string                                       | `{{getVersion}}`                          |

`allKinds` returns kind objects with these fields.

| Field            | Description      | Example        |
| ---------------- | ---------------- | -------------- |
| `{{$kind.Name}}` | Name of the kind | `syntax-check` |

actionlint unescapes backslash escapes such as `\n` in the format string.

### Exit status

| Exit status | Meaning                                                                                                   |
| ----------- | --------------------------------------------------------------------------------------------------------- |
| `0`         | Completed without findings that affect the exit status, or completed an information/configuration command |
| `1`         | Completed with findings that affect the exit status                                                       |
| `2`         | Invalid CLI arguments or incompatible options                                                             |
| `3`         | Could not initialize or complete, including invalid config, regex or template                             |

Errors fail a check. With `--strict`, warnings also fail it. Informational findings never do.
[`missing-file`](rules.md#missing-file) reports a missing action entry point that the repository's Git ignore rules
match as build output at the `info` level.
Dependency findings fail a check only when [`lint.dependencies`](config.md#findings-in-dependencies)
selects them. Known execution errors in downloaded actions always count.

<a id="on-github-actions"></a>

## Use actionlint on GitHub Actions

See the [Action guide](action.md).

### Manual installation

The download script sets the `executable` output to the downloaded binary's path. Set
`shell: bash` on each step. Windows runners default to `pwsh`.

```yaml
name: Lint GitHub Actions workflows
on: [push, pull_request]

jobs:
  actionlint:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
        with: { persist-credentials: false }
      - name: Download actionlint
        id: get_actionlint
        run: bash <(curl -fsSL https://raw.githubusercontent.com/kjanat/actionlint/662318dd6bbd9c0c120e35b03168bc1be69bf428/scripts/download-actionlint.bash) 2.0.0
        shell: bash
      - name: Check workflow files
        env: { actionlint: "${{ steps.get_actionlint.outputs.executable }}" }
        run: '"${actionlint}" --output github'
        shell: bash
```

To download and run in one step:

```yaml
- name: Check workflow files
  run: |
    bash <(curl -fsSL https://raw.githubusercontent.com/kjanat/actionlint/662318dd6bbd9c0c120e35b03168bc1be69bf428/scripts/download-actionlint.bash) 2.0.0
    ./actionlint --output github
  shell: bash
```

The script takes a version and a download directory.

Or use the [Docker image](#docker):

```yaml
name: Lint GitHub Actions workflows
on: [push, pull_request]

jobs:
  actionlint:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
        with: { persist-credentials: false }
      - name: Check workflow files
        uses: docker://ghcr.io/kjanat/actionlint:latest
        with:
          args: --output github
```

<a id="docker"></a>

## [Docker][docker] image

[![Docker Image Version][docker-badge]][dockerhub]

[Docker images][docker-image] built from this revision contain `actionlint`, ShellCheck and the
native Ruff executable.

The `latest` tag follows the latest stable release. A version tag such as
`ghcr.io/kjanat/actionlint:2.0.0` pins one release. Docker Hub carries the same images as
`kjanat/actionlint`. For byte-for-byte reproducibility, pin the manifest digest as
`ghcr.io/kjanat/actionlint:{version}@sha256:<digest>`.

```sh
docker run --rm ghcr.io/kjanat/actionlint:latest -version
```

To check every workflow in your repository, mount it at `/w`:

```sh
docker run --rm -v "$(git rev-parse --show-toplevel):/w" ghcr.io/kjanat/actionlint:latest -color
```

To check one file, pass its contents through stdin and use `-`:

```sh
cat /path/to/workflow.yml | docker run --rm -i ghcr.io/kjanat/actionlint:latest -color -
```

Or mount the workflows directory and pass the paths:

```sh
docker run --rm -v /path/to/workflows:/workflows ghcr.io/kjanat/actionlint:latest -color /workflows/ci.yml
```

Pass `SHELLCHECK_OPTS` into the container with `-e`:

```sh
docker run --rm -v "$(git rev-parse --show-toplevel):/w" \
  -e SHELLCHECK_OPTS='-e SC2086' ghcr.io/kjanat/actionlint:latest -color
```

### Configuration files in the container

The image entrypoint is `actionlint`, and arguments after the image name go to it. The image runs as user 405
in the working directory `/w`, with `HOME=/home/actionlint`. Git in the image trusts every directory and
accepts a mounted repository with any owner.

actionlint applies [configuration file discovery](config.md#configuration-file-discovery) to container
paths:

- Mount the repository root with its `.git` entry. A run without path arguments starts the search at `/w`.
  To mount the repository elsewhere, pass the mount point with `-w`, or pass paths below it.
- A mount without `.git` has no repository root. The stdin and workflows directory examples above check
  files without the repository's configuration file. A run without path arguments exits with status 3.
  To use a configuration file, mount it and pass `--config`:

  ```sh
  docker run --rm -v "$(git rev-parse --show-toplevel)/.github:/cfg:ro" \
    ghcr.io/kjanat/actionlint:latest --config /cfg/actionlint.yaml /cfg/workflows/ci.yml
  ```

- A Git worktree or submodule has a `.git` file that points to a host path. When Git cannot open that path
  in the container, a run without path arguments exits with status 3. Pass `--no-ignore` or file paths
  instead. The `executable-bit` check then reports that it could not read the Git index.
- Diagnostics show paths below the working directory relative to it. Other paths appear as absolute
  container paths, such as `/src/.github/workflows/ci.yml`. Configuration errors show absolute container
  paths, such as `/w/.github/actionlint.yaml`.
- User 405 must be able to read the mounted files. When the host files allow only their owner, actionlint
  exits with status 3 and the message contains `permission denied`. Run as your own user instead. The
  default `HOME` belongs to user 405. Set `HOME` to a writable directory as well:

  ```sh
  docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp \
    -v "$(git rev-parse --show-toplevel):/w" ghcr.io/kjanat/actionlint:latest
  ```

- Checks work on a read-only mount such as `-v "$PWD:/w:ro"`. `config init` writes
  `.github/actionlint.yaml` and needs a writable mount.
- actionlint keeps downloaded plugins in `$HOME/.cache`. Each new container starts with an empty cache.
  Mount a volume at `/home/actionlint` to keep the cache between runs.

<a id="tools-integ"></a>

## Tools integration

### reviewdog

The [`reviewdog/action-actionlint` action][reviewdog-actionlint] posts [reviewdog][reviewdog]
comments on changed lines and runs this fork with ShellCheck. Use v1.76.2 or newer.

```yaml
name: reviewdog-actionlint
on: [pull_request]
jobs:
  actionlint:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      pull-requests: write
    steps:
      - uses: actions/checkout@v7
        with: { persist-credentials: false }
      - uses: reviewdog/action-actionlint@v1
        with:
          reporter: github-pr-review
          filter_mode: added
          fail_level: any
```

Set `filter_mode: diff_context` to include surrounding lines, or `fail_level: none` to comment
without failing the step. Pass actionlint options through `actionlint_flags`.

<a id="problem-matchers"></a>

### GitHub annotations

The [GitHub Action](action.md) emits annotations by default. With an installed CLI, select GitHub
output:

```yaml
- name: Check workflow files
  run: actionlint check --output github
```

Each annotation title names actionlint, the rule and the code, for example
`actionlint (syntax-check/extra-key)`. A finding in an action that the workflow uses has
`dependency:` in front of the rule, as in `actionlint (dependency:syntax-check/extra-key)`.

### Native Git hooks

[Git 2.54 and newer](https://git-scm.com/docs/git-hook/2.54.0) registers named hooks in its
configuration. [Install actionlint](install.md) on your `PATH`, then run:

```sh
git config set --local hook.actionlint.command 'actionlint pre-commit'
git config set --local hook.actionlint.event pre-commit
```

`actionlint pre-commit` checks discovered workflows and actions in the working tree, including
unstaged edits. It also works for `pre-push`.

Try the hooks before committing:

```sh
git hook list --show-scope pre-commit
git hook run pre-commit
```

To disable the hook and keep its configuration:

```sh
git config set --local hook.actionlint.enabled false
```

### pre-commit

v2 [pre-commit][pre-commit] hooks live in
[kjanat/actionlint-pre-commit](https://github.com/kjanat/actionlint-pre-commit). Replace the placeholder with a published tag:

```yaml
repos:
  - repo: https://github.com/kjanat/actionlint-pre-commit
    rev: <published-v2-tag>
    hooks:
      - id: actionlint
```

The `actionlint` hook installs the `actionlint-kjanat` wheel with the native binary. Every hook checks all repository workflows on every commit.

To migrate from v1, change the `repo:` URL. `pre-commit autoupdate` keeps the old repository. See
[v2 migration](migration-v2.md). Update with:

```sh
pre-commit autoupdate --freeze --repo https://github.com/kjanat/actionlint-pre-commit
```

### VS Code

The [Linter extension][vsc-extension] for [VS Code][vscode] runs the command in
`linter-actionlint.config` and reports errors as you edit workflows.

### Emacs

[MELPA][emacs-melpa] has [flycheck-actionlint][emacs-flycheck-extension] for
[Flycheck][emacs-flycheck] and [flymake-actionlint][emacs-flymake-extension] for
[Flymake][emacs-flymake]. Set `flycheck-actionlint-executable` or `flymake-actionlint-executable`
to use this fork.

### Vim and Neovim

[nvim-lint][nvim-lint] and [ALE][vim-ale] run actionlint as you edit workflows. Override
nvim-lint's command or set `g:ale_yaml_actionlint_executable` to use this fork.

### Pulsar Edit

The [Linter package][pulsar-linter] for [Pulsar Edit][pulsar] runs the executable at
`actionsExecutablePath`.

### Nova

[Actionlint for Nova][nova-extension] shows inline feedback in [Nova.app][nova]. Point
`actionlint.binarypath` at this fork's binary.

## Editor, fixes and remote resolution

`actionlint lsp` serves the Language Server Protocol over stdin and stdout. The client applies
quick-fix edits, and the server never writes editor buffers to disk.

The quick-fix menu offers **Suppress RULE for this declaration** for allowed diagnostics. The
action adds a suppression comment or extends an existing one. Rules under a
`forbidden-suppression` prohibition do not offer it.

`actionlint fix [files...]` writes safe fixes, checks the files again and prints the remaining
findings. Without files, it fixes the current repository. stderr names each written file and lists
each skipped fix with its location, its edits and the reason. A fix that needs review also shows
the commands that preview and apply it. A fix that edits a remote action has no command.

When a repository scan finds a workflow outside the checkout through a linked `.github` directory,
`fix` and `fix --diff` list any fix that touches it as skipped (`shared-workflow`). Independent local
fixes still apply. When several linked names refer to one local workflow, preview and apply combine
their edits under one name. Explicitly selected files still have to pass the repository checks below.
If a later write or the follow-up check fails, stderr still lists completed writes unless you use
`--quiet`.

| Option                | Effect                                                                          |
| --------------------- | ------------------------------------------------------------------------------- |
| `--diff`              | Prints the edits as a unified diff on stdout and writes no files.               |
| `--include-suggested` | Adds fixes that need review. Review them with `--diff` first.                   |
| `--json`              | Prints the remaining findings as JSON and adds a `fix` record to stderr.        |
| `--diff --json`       | Prints the edit plan with its `changes` and `skipped` lists as one JSON record. |

`fix` exits with status 0 when no finding that affects the exit status remains, and 1 when one
remains. With `--diff`, the status describes the files on disk. Conflicting edits or stale sources
abort before any write. A target that resolves outside its Git repository or into a `.git`
directory also aborts the fix with status 3. `--apply` is deprecated and has no effect.

For example, `actionlint fix ci.yml` renames a misspelled workflow key such as `working-dir` to
`working-directory` when the correction is unambiguous. Renames of extra action metadata keys, such
as `outputz` to `outputs`, need `--include-suggested`.

`actionlint plugin search` finds published plugins. `plugin install owner/repo@TAG` adds an exact
version to the config's `plugins` list. Commit that file. `plugin sync` restores exact pins, and
`plugin update` refreshes declared versions. See
[plugin installation](plugins.md#install-from-the-registry).

`plugin install`, `plugin update` and `plugin remove` keep the line layout of a multiline `plugins`
list in a JSON, JSONC or TOML config. An entry that stays keeps the comments above it and beside it.
A comment beside a removed entry leaves with that entry.

`plugin versions owner/repo` marks each published tag `compatible` or `incompatible` with this
actionlint. An incompatible tag shows the reason, such as an unsupported interface or metadata
that declares an interface the component does not export. A tag is `unknown` when the registry
lists no imports and exports for it. For a tag whose lists pass, the command downloads the
component and checks it.

`plugin install` and `plugin update` without an exact tag select the newest stable release that
this actionlint can load. A plugin without a stable release gets its newest loadable prerelease.
A release is loadable when its downloaded component passes the checks that loading runs. The
registry's import and export lists only rule out releases before the download. Install, update
and sync fail on a component that this actionlint cannot load, and install and update then leave
the config unchanged.

`plugin install`, `plugin update` and `plugin remove` accept `--verbose`. It writes the
configuration path, each added, kept, updated or removed declaration, and whether the file
changed to stderr. A declaration with a `registry` shows it after the reference, such as
`(registry https://mirror.example/)`:

```text
verbose: configuration: .github/actionlint.yaml
verbose: updated github.com/kjanat/actionlint-plugin-ruff@v0.1.0 to github.com/kjanat/actionlint-plugin-ruff@v0.2.0
verbose: .github/actionlint.yaml changed
```

`--plugin PATH` loads a WebAssembly plugin or a replacement resolver component. A `.json` path
loads a [local tool provider manifest](plugins.md#local-tool-provider-manifests) that runs a
native command.

`--resolve-with EXECUTABLE` selects a native resolver and enables commit-pin suggestions. Repeat
`--resolver-arg VALUE` to pass literal arguments. See
[remote metadata and reference resolution](remote-actions.md).

---

[Checks](checks.md) | [Installation](install.md) | [Configuration](config.md) | [Integration interfaces](api.md) | [References](reference.md)

[cmd-manual]: https://kjanat.github.io/actionlint/usage.html
[docker-badge]: https://img.shields.io/docker/v/kjanat/actionlint?logo=docker&logoColor=white&label=Docker&labelColor=2496ED&color=black
[dockerhub]: https://hub.docker.com/r/kjanat/actionlint
[docker-image]: https://github.com/kjanat/actionlint/pkgs/container/actionlint
[docker]: https://www.docker.com/
[emacs-flycheck-extension]: https://github.com/tirimia/flycheck-actionlint
[emacs-flycheck]: https://www.flycheck.org/
[emacs-flymake-extension]: https://github.com/ROCKTAKEY/flymake-actionlint
[emacs-flymake]: https://www.gnu.org/software/emacs/manual/html_node/flymake/
[emacs-melpa]: https://melpa.org/
[go-template]: https://pkg.go.dev/text/template
[nova-extension]: https://extensions.panic.com/extensions/org.netwrk/org.netwrk.actionlint/
[nova]: https://nova.app
[nvim-lint]: https://github.com/mfussenegger/nvim-lint
[pre-commit]: https://pre-commit.com
[pulsar-linter]: https://web.pulsar-edit.dev/packages/linter-github-actions
[pulsar]: https://pulsar-edit.dev/
[re2]: https://golang.org/s/re2syntax
[reviewdog-actionlint]: https://github.com/reviewdog/action-actionlint
[reviewdog]: https://github.com/reviewdog/reviewdog
[vim-ale]: https://github.com/dense-analysis/ale
[vsc-extension]: https://marketplace.visualstudio.com/items?itemName=arahata.linter-actionlint
[vscode]: https://code.visualstudio.com/
