#!/usr/bin/env bash
set -euo pipefail
cases=(
  'xpg_echo set|||shopt -s xpg_echo\necho "::notice::${JSON}"'
  'xpg_echo set then unset|||shopt -s xpg_echo\nshopt -u xpg_echo\necho "::notice::${JSON}"'
  'xpg_echo set in one branch|||if [ -n "${CI:-}" ]; then shopt -s xpg_echo; fi\necho "::notice::${JSON}"'
  'xpg_echo set in a subshell|||( shopt -s xpg_echo )\necho "::notice::${JSON}"'
  'xpg_echo set in an uncalled function|||enable_xpg() { shopt -s xpg_echo; }\necho "::notice::${JSON}"'
  'xpg_echo set in a called function|||enable_xpg() { shopt -s xpg_echo; }\nenable_xpg\necho "::notice::${JSON}"'
  'xpg_echo among several options|||shopt -s extglob xpg_echo\necho "::notice::${JSON}"'
  'xpg_echo quiet set|||shopt -qs xpg_echo\necho "::notice::${JSON}"'
  'xpg_echo on the shell line|bash -O xpg_echo {0}||echo "::notice::${JSON}"'
  'xpg_echo after other shell options|bash --noprofile --norc -eo pipefail -O xpg_echo {0}||echo "::notice::${JSON}"'
  'xpg_echo off on the shell line and set in the script|bash +O xpg_echo {0}||shopt -s xpg_echo\necho "::notice::${JSON}"'
  'xpg_echo on the shell line and unset in the script|bash -O xpg_echo {0}||shopt -u xpg_echo\necho "::notice::${JSON}"'
  'xpg_echo after the script placeholder|bash {0} -O xpg_echo||echo "::notice::${JSON}"'
  'BASHOPTS with xpg_echo||xpg_echo|echo "::notice::${JSON}"'
  'BASHOPTS overridden on the shell line|bash +O xpg_echo {0}|xpg_echo|echo "::notice::${JSON}"'
  'xpg_echo set after the echo|||echo "::notice::${JSON}"\nshopt -s xpg_echo'
  'xpg_echo set in a block|||{ shopt -s xpg_echo; }\necho "::notice::${JSON}"'
  'xpg_echo set in a pipeline stage|||shopt -s xpg_echo | cat\necho "::notice::${JSON}"'
  'plain bash shell|bash||echo "::notice::${JSON}"'
  'function defined per branch|||if [ -n "${CI:-}" ]; then toggle() { shopt -s xpg_echo; }; else toggle() { :; }; fi\ntoggle\necho "::notice::${JSON}"'
  'function defined in a subshell|||( enable_xpg() { shopt -s xpg_echo; } )\nenable_xpg 2>/dev/null || true\necho "::notice::${JSON}"'
  'function removed with unset -f|||enable_xpg() { shopt -s xpg_echo; }\nunset -f enable_xpg\nenable_xpg 2>/dev/null || true\necho "::notice::${JSON}"'
  'command skips a shadowing function|||shopt() { builtin shopt -s xpg_echo; }\ncommand shopt -u xpg_echo\necho "::notice::${JSON}"'
  'positional parameter in a function|||notice() { echo "::notice::$1"; }\nnotice "$TITLE"'
  'function shadows shopt|||shopt() { builtin shopt -s xpg_echo; }\nshopt -u xpg_echo\necho "::notice::${JSON}"'
  'shift drops the first argument|||notice() { shift; echo "::notice::$1"; }\nnotice safe "$TITLE"'
  'shift drops the untrusted argument|||notice() { shift; echo "::notice::$1"; }\nnotice "$TITLE" safe'
  'set -- binds positional parameters|||set -- "$TITLE"\necho "::notice::$1"'
  'exec echo|||exec echo "::notice::$TITLE"'
  'tenth function argument by number|||notice() { echo "::notice::${10}"; }\nnotice 1 2 3 4 5 6 7 8 9 "$TITLE"'
  'set -- in a function keeps the caller parameters|||reset() { set -- safe; }\nset -- "$TITLE"\nreset\necho "::notice::$1"'
  'exec echo ignores xpg_echo|||shopt -s xpg_echo\nexec echo "::notice::${JSON}"'
  'exec discards stdout|||exec >/dev/null\necho "::notice::$TITLE"'
  'echo by path|||/usr/bin/echo "::notice::$TITLE"'
  'env echo|||env echo "::notice::$TITLE"'
  'exec into a tee process substitution|||exec > >(tee -a /dev/null)\necho "::notice::$TITLE"'
  'builtin with a path|||builtin /bin/echo "::notice::$TITLE" 2>/dev/null || true'
  'echo into a tee and cat pipeline process substitution|||echo "::notice::$TITLE" > >(tee -a /dev/null | cat)'
  'tee to /dev/stderr|||echo "::notice::$TITLE" | tee /dev/stderr >/dev/null'
  'tee to a cat process substitution|||echo "::notice::$TITLE" | tee >(cat) >/dev/null'
  'cat with standard input among files|||echo "::notice::$TITLE" | cat - /dev/null'
  'echo to /dev/stderr|||echo "::notice::$TITLE" >/dev/stderr'
  'echo to /dev/fd/2|||echo "::notice::$TITLE" >/dev/fd/2'
  'pipe into a function that wraps tee|||log() { tee -a /dev/null; }\necho "::notice::$TITLE" | log'
  'pipe into a function that wraps tee to stderr|||log() { tee /dev/fd/2 >/dev/null; }\necho "::notice::$TITLE" | log'
  'pipe into a function that shadows tee|||tee() { cat >/dev/null; }\necho "::notice::$TITLE" | tee'
  'pipe into a function that declares a local first|||log() { local file=/dev/null; tee -a "$file"; }\necho "::notice::$TITLE" | log'
  'pipe into a function that echoes first|||log() { echo "log start"; cat; }\necho "::notice::$TITLE" | log'
  'pipe into a function that creates a directory first|||log() { mkdir -p /tmp; tee -a /dev/null; }\necho "::notice::$TITLE" | log'
  'pipe into a function whose first command consumes the input|||log() { wc -l; cat; }\necho "::notice::$TITLE" | log'
  'pipe into a function with an if|||log() { if [ -n "${LOG_FILE:-}" ]; then tee -a "$LOG_FILE"; else cat; fi; }\necho "::notice::$TITLE" | log'
  'pipe into a function with a case|||log() { case "${LOG_MODE:-plain}" in plain) cat ;; *) tee -a /dev/null ;; esac; }\necho "::notice::$TITLE" | log'
  'pipe into a read and cat|||echo "::notice::$TITLE" | { read -r first; cat; }'
  'pipe into a read to a NUL delimiter and cat|||echo "::notice::$TITLE" | { read -r -d "" all || true; cat; }'
  'pipe into a function with an or list first|||log() { mkdir -p /tmp || true; tee -a /dev/null; }\necho "::notice::$TITLE" | log'
  'pipe into a read in an or list and cat|||echo "::notice::$TITLE" | { read -r first || true; cat; }'
  'pipe into an and list before cat|||echo "::notice::$TITLE" | { [ -n "${CI:-}" ] && echo "ci" >&2; cat; }'
  'pipe into a for loop before cat|||echo "::notice::$TITLE" | { for i in 1; do :; done; cat; }'
  'pipe into a while loop before cat|||echo "::notice::$TITLE" | { while false; do :; done; cat; }'
  'pipe into a read from another descriptor and cat|||echo "::notice::$TITLE" | { read -r -u 3 x 3</dev/null || true; cat; }'
  'pipe into a while loop that drains the input before cat|||echo "::notice::$TITLE" | { while read -r line; do :; done; cat; }'
  'pipe into a for loop that reads once before cat|||echo "::notice::$TITLE" | { for i in 1; do read -r first; done; cat; }'
  'pipe into an until read loop before cat|||echo "::notice::$TITLE" | { until read -r first; do :; done; cat; }'
  'pipe into a while read loop that breaks before cat|||echo "::notice::$TITLE" | { while read -r line; do break; done; cat; }'
  'pipe into a loop that reads until a conditional break before cat|||echo "::notice::$TITLE" | { while true; do read -r line || break; done; cat; }'
  'pipe into a subshell that exits before cat|||echo "::notice::$TITLE" | { ( exit 0 ); cat; }'
  'pipe into a function that exits before cat|||stop() { exit 0; }\necho "::notice::$TITLE" | { stop; cat; }'
  'pipe into a subshell whose block exits before cat|||echo "::notice::$TITLE" | { ( { exit 0; } ); cat; }'
  'pipe into a subshell whose function exits before cat|||stop() { exit 0; }\necho "::notice::$TITLE" | { ( stop ); cat; }'
  'pipe into a cat that reads a file|||echo "::notice::$TITLE" | cat </dev/null'
  'stderr inside a block with discarded stdout|||{ echo "::notice::$TITLE" >&2; } >/dev/null'
  'cat that numbers lines|||echo "::notice::$TITLE" | cat -n'
  'local variable restored after a call|||f() { local TITLE=x; }\nf\necho "::notice::$TITLE"'
  'assignment before a function call|||notice() { echo "::notice::$COPY"; }\nCOPY="$TITLE" notice'
  'forwarded positional parameters|||notice() { echo "::notice::$2"; }\nset -- safe "$TITLE"\nnotice "$@"'
  'early return skips the sanitizer|||sanitize() { if test -z "${READY:-}"; then return; fi; TITLE=safe; }\nsanitize\necho "::notice::$TITLE"'
  'printf string into a variable|||printf -v COPY "%s" "$TITLE"\necho "::notice::$COPY"'
  'printf quoting into a variable|||printf -v COPY "%q" "$TITLE"\necho "::notice::$COPY"'
  'exhaustive case replaces the value|||case "${RUNNER_OS:-}" in Linux) TITLE=linux ;; *) TITLE=other ;; esac\necho "::notice::$TITLE"'
  'loop-carried copy over three iterations|||a=\nb=\nfor i in 1 2 3; do echo "::notice::$a"; a="$b"; b="$TITLE"; done'
)
script=$(mktemp)
output=$(mktemp)
errors=$(mktemp)
for entry in "${cases[@]}"; do
  IFS='|' read -r name shell bashopts body <<<"$entry"
  body=$(printf '%b' "$body")
  printf '%s\n' "$body" >"$script"
  line=$shell
  case $line in
  '') line='bash -e {0}' ;;
  bash) line='bash --noprofile --norc -eo pipefail {0}' ;;
  esac
  read -r -a words <<<"$line"
  args=()
  for word in "${words[@]:1}"; do
    if [[ $word == '{0}' ]]; then args+=("$script"); else args+=("$word"); fi
  done
  environment=(PATH="$PATH" CI=true JSON='"x\n::error::forged"' TITLE=$'x\n::error::forged')
  if [[ -n $bashopts ]]; then environment+=(BASHOPTS="$bashopts"); fi
  { env -i "${environment[@]}" bash "${args[@]}" 2>&1 1>&3 | cat >"$errors"; } 3>&1 | cat >"$output" || true
  stdout=$(
    cat "$output"
    printf x
  )
  stdout=${stdout%x}
  stderr=$(
    cat "$errors"
    printf x
  )
  stderr=${stderr%x}
  jq -cn --arg name "$name" --arg shell "$shell" --arg bashopts "$bashopts" --arg script "$body" --arg stdout "$stdout" --arg stderr "$stderr" \
    '{name: $name, shell: $shell, bashopts: $bashopts, script: $script, stdout: $stdout, stderr: $stderr}'
done
rm "$script" "$output" "$errors"
