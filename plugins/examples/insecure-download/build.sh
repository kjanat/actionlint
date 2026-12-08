#!/usr/bin/env bash
# Usage: build.sh [output.wasm]
# Requires tinygo, wasm-tools and go.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")"
output="${1:-insecure-download.wasm}"
contract="${ACTIONLINT_WIT:-../../protocol/wit}"
tinygo_root="$(tinygo env TINYGOROOT)"

compose="$(mktemp -d)"
trap 'rm -rf "${compose}"' EXIT
mkdir -p "${compose}/deps/actionlint"
cp "${contract}"/*.wit "${compose}/deps/actionlint/"
cp -R "${contract}"/deps/. "${compose}/deps/"
cp -R "${tinygo_root}"/lib/wasi-libc/wasi/p2/wit/deps/. "${compose}/deps/"
cat >"${compose}/world.wit" <<'WIT'
package example:insecure-download;

world insecure-download {
    include wasi:cli/imports@0.2.12;
    include kjanat:actionlint/plugin@0.2.0;
}
WIT

tinygo build -target=wasip2 -trimpath -buildvcs=false -wit-package "${compose}" -wit-world insecure-download -o "${compose}/component.wasm" .
go run . "${compose}/component.wasm" "${compose}/package"
wasm-tools validate "${compose}/package/plugin.wasm"
cp "${compose}/package/plugin.wasm" "${output}"
chmod 644 "${output}"
