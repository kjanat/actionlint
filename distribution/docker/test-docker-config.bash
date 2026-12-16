#!/usr/bin/env bash
set -euo pipefail

if [[ $# -lt 1 || $# -gt 2 ]]; then
	echo "Usage: $0 IMAGE [PLATFORM]" >&2
	exit 2
fi

image="$1"
platform="${2:-linux/amd64}"
work="$(mktemp -d)"
trap 'chmod -R u+rwX "${work}" && rm -rf "${work}"' EXIT
umask 022

repository() {
	mkdir -p "$1/.github/workflows"
	git -C "$1" init --quiet
	printf 'on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo hi\n' >"$1/.github/workflows/ci.yml"
}

configured="${work}/configured"
repository "${configured}"
printf 'lint:\n  rules:\n    disable: [missing-permissions]\n' >"${configured}/.github/actionlint.yaml"

unconfigured="${work}/unconfigured"
repository "${unconfigured}"

broken="${work}/broken"
repository "${broken}"
printf 'lint: [\n' >"${broken}/.github/actionlint.yaml"

private="${work}/private"
repository "${private}"
cp "${configured}/.github/actionlint.yaml" "${private}/.github/actionlint.yaml"
chmod 600 "${private}/.github/actionlint.yaml"
chmod 700 "${private}/.github" "${private}/.github/workflows"

worktree="${work}/worktree"
mkdir -p "${worktree}/.github/workflows"
cp "${configured}/.github/workflows/ci.yml" "${worktree}/.github/workflows/ci.yml"
cp "${configured}/.github/actionlint.yaml" "${worktree}/.github/actionlint.yaml"
printf 'gitdir: %s/.git/worktrees/worktree\n' "${configured}" >"${worktree}/.git"

expect() {
	local name="$1" want_status="$2" want_text="$3" input="$4"
	shift 4
	local output status=0
	output="$(docker run --rm -i --platform "${platform}" --network "${network}" "$@" <"${input}" 2>&1)" || status=$?
	if [[ "${status}" != "${want_status}" || "${output}" != *"${want_text}"* ]]; then
		printf '%s: want exit %s with %q, got exit %s:\n%s\n' "${name}" "${want_status}" "${want_text}" "${status}" "${output}" >&2
		exit 1
	fi
}

workflow="${configured}/.github/workflows/ci.yml"
check=(--no-tools -oneline)
network=none
host_uid="$(id -u)"
host_gid="$(id -g)"
host_user="${host_uid}:${host_gid}"

expect 'repository at /w' 0 'All clear' /dev/null \
	-v "${configured}:/w" "${image}" "${check[@]}"
expect 'repository without configuration' 1 '.github/workflows/ci.yml:3:3:' /dev/null \
	-v "${unconfigured}:/w" "${image}" "${check[@]}"
expect 'repository at /w, read-only' 0 'All clear' /dev/null \
	-v "${configured}:/w:ro" "${image}" "${check[@]}"
expect 'working directory below /w' 0 'All clear' /dev/null \
	-v "${configured}:/w" -w /w/.github/workflows "${image}" "${check[@]}"
expect 'repository outside /w' 3 'no project was found in any parent directories of "/w"' /dev/null \
	-v "${configured}:/src" "${image}" "${check[@]}"
expect 'repository outside /w with -w' 0 'All clear' /dev/null \
	-v "${configured}:/src" -w /src "${image}" "${check[@]}"
expect 'path below the mount point' 0 'All clear' /dev/null \
	-v "${configured}:/src" "${image}" "${check[@]}" /src/.github/workflows/ci.yml
expect 'workflows directory without .git' 1 '/workflows/ci.yml:3:3:' /dev/null \
	-v "${configured}/.github/workflows:/workflows" "${image}" "${check[@]}" /workflows/ci.yml
expect 'workflows directory with --config' 0 'All clear' /dev/null \
	-v "${configured}/.github:/cfg:ro" "${image}" "${check[@]}" --config /cfg/actionlint.yaml /cfg/workflows/ci.yml
expect 'stdin without a filename' 1 '<stdin>:3:3:' "${workflow}" \
	-v "${configured}:/w" "${image}" "${check[@]}" -
expect 'stdin with an existing filename' 0 'All clear' "${workflow}" \
	-v "${configured}:/w" "${image}" "${check[@]}" --stdin-filename .github/workflows/ci.yml -
expect 'configuration error path' 3 'could not parse config file "/w/.github/actionlint.yaml"' /dev/null \
	-v "${broken}:/w" "${image}" "${check[@]}"
network=bridge expect 'config init on a read-only mount' 3 'read-only file system' /dev/null \
	-v "${unconfigured}:/w:ro" "${image}" config init
expect 'owner-only files' 3 'permission denied' /dev/null \
	-v "${private}:/w" "${image}" "${check[@]}"
expect 'owner-only files as the host user' 0 'All clear' /dev/null \
	--user "${host_user}" -e HOME=/tmp -v "${private}:/w" "${image}" "${check[@]}"
expect 'worktree .git file' 3 'could not apply Git ignore rules in "/w"' /dev/null \
	-v "${worktree}:/w" "${image}" "${check[@]}"
expect 'worktree .git file with --no-ignore' 0 'Git index could not be read' /dev/null \
	-v "${worktree}:/w" "${image}" "${check[@]}" --no-ignore

echo 'Docker configuration discovery checks passed.'
