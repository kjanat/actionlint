# Action invocation capture

`reference.json` contains the driver's stdout for six action manifests. The driver loads the shipped assemblies from the official Linux x64 package built at [actions/runner commit a5af204a857807848fd3e6c2a52da83ede3095d9](https://github.com/actions/runner/commit/a5af204a857807848fd3e6c2a52da83ede3095d9). The package comes from [CI run 46630374064, artifact 15479062396](https://github.com/actions/runner/actions/runs/46630374064/artifacts/15479062396).

On Linux with the .NET 10 SDK, run these commands from the repository root to download the runner package, extract it, and regenerate `reference.json`.

```sh
runner_package_dir=.review-artifacts/action-invocation-runner-15479062396
mkdir -p "$runner_package_dir/layout"
gh run download 46630374064 --repo actions/runner --name runner-package-linux-x64 --dir "$runner_package_dir"
tar -xzf "$runner_package_dir/actions-runner-linux-x64-2.338.0.tar.gz" -C "$runner_package_dir/layout"
TMPDIR=/var/tmp /home/kjanat/.local/bin/dev-launch bash internal/development/tests/conformance/testdata/action-invocation/capture.sh "$runner_package_dir/layout"
```

The script verifies the four runner assembly hashes and builds only the driver. Each manifest goes through `ActionManifestManagerWrapper.Load` and its default `ActionManifestManagerLegacy.Load` path. The driver reads `HasPre` directly from the resulting Node or Docker execution data.

For each Docker manifest, `ContainerActionHandler.RunAsync(Main)` receives the recorded caller inputs. The runner evaluates manifest argument sequences with `EvaluateContainerArguments`. A local substitute for `IContainerHookManager.RunContainerStepAsync` records the resulting executable and argument string before container execution. Node cases record null for both container fields. The pre-hook flag records declaration only.
