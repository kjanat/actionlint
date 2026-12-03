#!/usr/bin/env bash
set -euo pipefail

fixture=$(cd "$(dirname "$0")" && pwd)
scratch=$(git rev-parse --show-toplevel)/.review-artifacts
runner_bin=$(realpath "${1:?usage: capture.sh <runner-layout-directory>}/bin")
(cd "${runner_bin}" && sha256sum --check "${fixture}/runner-assemblies.sha256")
mkdir -p "${scratch}"
work=$(mktemp -d "${scratch}/action-invocation.XXXXXX")
cp "${fixture}"/ActionInvocationCapture.{cs,csproj} "${work}/"
cd "${work}"
export DOTNET_PROCESSOR_COUNT=2
dotnet build ActionInvocationCapture.csproj -p:RunnerBin="${runner_bin}" \
    -m:1 -p:UseSharedCompilation=false --output "${work}/driver"
env -i PATH=/usr/bin:/bin DOTNET_CLI_HOME="${work}" dotnet "${work}/driver/ActionInvocationCapture.dll" "${runner_bin}" > reference.json
cp reference.json "${fixture}/reference.json"
