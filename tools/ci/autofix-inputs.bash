#!/usr/bin/env bash
set -euo pipefail

base=$1
head=$2
case "${3:-}" in
	pull_request) base=$(git merge-base "${base}" "${head}") ;;
	push | workflow_dispatch)
		if [[ "${base}" == 0000000000000000000000000000000000000000 ]]; then
			base=$(git hash-object -w -t tree /dev/null)
		elif ! git cat-file -e "${base}^{commit}" 2>/dev/null; then
			# A force push can leave the previous commit outside all fetched refs.
			if ! git fetch --no-tags origin "${base}"; then
				printf 'Previous commit %s is unavailable; selecting all generators.\n' "${base}" >&2
				base=$(git hash-object -w -t tree /dev/null)
			fi
		fi
		;;
	*) ;;
esac

# Use NUL-delimited paths and disable rename detection. A move then lists both names.
git diff --name-only --no-renames -z "${base}" "${head}" -- | {
	tables=false
	readme=false
	nix=false
	forks=false
	fixtures=false
	while IFS= read -r -d '' path; do
		if [[ "${path}" == internal/* || "${path}" == cmd/actionlint/* ]]; then
			readme=true
		fi
		# Imports in root-module sources decide which packages Nix vendors.
		if [[ "${path}" == *.go && "${path}" != plugins/examples/insecure-download/* && "${path}" != plugins/sdk/go/* ]]; then
			nix=true
		fi
		case "${path}" in
			.github/workflows/autofix.yml | tools/ci/autofix-inputs.bash | Cargo.toml | Cargo.lock | rust-toolchain.toml | mise.toml | mise.lock | tasks.toml | go.mod | go.sum | plugins/examples/* | plugins/protocol/* | plugins/sdk/go/* | plugins/sdk/rust/* | internal/plugins/pluginexecution/*/testdata/sources/* | internal/plugins/pluginexecution/*/testdata/wat/*.wat | internal/development/tests/integration/plugins/package-fixture/*)
				fixtures=true
				;;
			*) ;;
		esac
		case "${path}" in
			.github/workflows/autofix.yml | tools/ci/autofix-inputs.bash | go.mod | go.sum | plugins/sdk/go/go.mod | plugins/sdk/go/go.sum | plugins/examples/insecure-download/go.mod | plugins/examples/insecure-download/go.sum | docs/go-forks.md | internal/development/generators/go-forks/*)
				forks=true
				;;
			*) ;;
		esac
		case "${path}" in
			.github/workflows/autofix.yml | tools/ci/autofix-inputs.bash | go.mod | go.sum)
				tables=true
				readme=true
				nix=true
				;;
			flake.nix | flake.lock | distribution/nix/* | tools/ci/update-nix-vendor-hash.bash)
				nix=true
				;;
			internal/model/actionmeta/* | internal/input/references/actions/* | internal/model/contexts/* | internal/development/generators/* | tools/generate/webhook-payloads/* | package.json | bun.lock | internal/checking/executor/expressions/check.go | internal/checking/rule_index.go | internal/checking/rule_registry.go | internal/checking/rules/* | internal/model/rule/* | docs/rules.md)
				tables=true
				;;
			mise.toml | mise.lock | README.md | tools/docs/*)
				readme=true
				;;
			*) ;;
		esac
	done
	printf 'tables=%s\nreadme=%s\nnix=%s\nforks=%s\nfixtures=%s\n' "${tables}" "${readme}" "${nix}" "${forks}" "${fixtures}"
} >>"${GITHUB_OUTPUT:?GITHUB_OUTPUT must name the step output file}"
