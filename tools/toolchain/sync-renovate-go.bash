#!/usr/bin/env bash
set -euo pipefail

version="$(sed -n 's/^toolchain //p' go.mod)"
previous="$(git show "$1:go.mod" | sed -n 's/^toolchain //p')"
docker="$(sed -n 's/^ARG GOLANG_VER=//p' distribution/docker/Dockerfile)"
[[ "${version}" =~ ^go[0-9]+\.[0-9]+\.[0-9]+$ ]]
[[ "${docker}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]
if [[ "${version}" == "${previous}" || "${version}" != "go${docker}" ]]; then
	echo "::notice::Waiting for Renovate to update go.mod and Docker to the same new Go version."
	exit 0
fi
node tools/toolchain/update-go-toolchain.mjs "${version}" --allow-pending-nix
MISE_ENABLE_TOOLS=go mise lock go
MISE_ENABLE_TOOLS=go mise lock --check go
echo "version=${version}" >>"${GITHUB_OUTPUT}"
