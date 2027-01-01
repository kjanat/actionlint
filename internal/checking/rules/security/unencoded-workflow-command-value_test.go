package security

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	shellsyntax "mvdan.cc/sh/v3/syntax"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
)

func TestUnencodedWorkflowCommandValuesOfBoundSteps(t *testing.T) {
	t.Parallel()
	text := func(value string) *definition.String { return &definition.String{Value: value} }
	untrusted := func(name string) *definition.Env {
		return &definition.Env{Vars: map[string]*definition.EnvVar{"title": {Name: text(name), Value: text("${{ github.event.issue.title }}")}}}
	}
	runPosition := &sourcetext.Position{Line: 7, Column: 14}
	for _, tc := range []struct {
		name                         string
		script, shell                string
		stepEnvironment, workflowEnv *definition.Env
		want                         int
	}{
		{name: "step environment", script: `echo "::warning::$TITLE"`, shell: "bash", stepEnvironment: untrusted("TITLE"), want: 1},
		{name: "workflow environment", script: `echo "::warning::$TITLE"`, shell: "sh", workflowEnv: untrusted("TITLE"), want: 1},
		{name: "step overrides workflow", script: `echo "::warning::$TITLE"`, shell: "bash", stepEnvironment: &definition.Env{Vars: map[string]*definition.EnvVar{"title": {Name: text("TITLE"), Value: text("${{ github.sha }}")}}}, workflowEnv: untrusted("TITLE"), want: 0},
		{name: "undeclared variable", script: `echo "::warning::$OTHER"`, shell: "bash", stepEnvironment: untrusted("TITLE"), workflowEnv: untrusted("BODY"), want: 0},
		{name: "different case", script: `echo "::warning::$TITLE"`, shell: "bash", stepEnvironment: untrusted("Title"), want: 0},
		{name: "missing value", script: `echo "::warning::$TITLE"`, shell: "bash", stepEnvironment: &definition.Env{Vars: map[string]*definition.EnvVar{"title": {Name: text("TITLE")}}}, want: 0},
		{name: "invalid value expression", script: `echo "::warning::$TITLE"`, shell: "bash", stepEnvironment: &definition.Env{Vars: map[string]*definition.EnvVar{"title": {Name: text("TITLE"), Value: text("${{ github.event. }}")}}}, want: 0},
		{name: "environment expression", script: `echo "::warning::$TITLE"`, shell: "bash", stepEnvironment: &definition.Env{Expression: text("${{ fromJSON(inputs.env) }}")}, workflowEnv: untrusted("TITLE"), want: 0},
		{name: "environment insertion", script: `echo "::warning::$TITLE"`, shell: "bash", stepEnvironment: &definition.Env{Vars: map[string]*definition.EnvVar{}, Insertions: []*definition.Env{{}}}, workflowEnv: untrusted("TITLE"), want: 0},
		{name: "powershell", script: `echo "::warning::$TITLE"`, shell: "pwsh", stepEnvironment: untrusted("TITLE"), want: 0},
		{name: "no workflow command", script: `echo "$TITLE"`, shell: "bash", stepEnvironment: untrusted("TITLE"), want: 0},
		{name: "escaped command separators", script: `echo \:\:warning\:\:"$TITLE"`, shell: "bash", stepEnvironment: untrusted("TITLE"), want: 1},
		{name: "deserialized environment value", script: `echo "::warning::$TITLE"`, shell: "bash", stepEnvironment: &definition.Env{Vars: map[string]*definition.EnvVar{"title": {Name: text("TITLE"), Value: text("${{ fromJSON(toJSON(github.event.issue.title)) }}")}}}, want: 1},
		{name: "serialized environment value", script: `echo "::warning::$TITLE"`, shell: "bash", stepEnvironment: &definition.Env{Vars: map[string]*definition.EnvVar{"title": {Name: text("TITLE"), Value: text("${{ toJSON(github.event.issue.title) }}")}}}, want: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			step := &definition.Step{Env: tc.stepEnvironment, Exec: &definition.ExecRun{Run: &definition.String{Value: tc.script, Pos: runPosition}, Shell: text(tc.shell)}}
			workflow := workflows.Bind("unencoded-workflow-command", "", &definition.Workflow{Env: tc.workflowEnv, Jobs: map[string]*definition.Job{"test": {Steps: []*definition.Step{step}}}}, false, "").Workflow()
			job, _ := workflow.Job("test")
			var findings int
			for bound := range job.Steps() {
				for _, item := range UnencodedWorkflowCommandValues(bound, nil) {
					findings++
					if item.Start != *runPosition || item.End != (sourcetext.Position{}) || item.Message == "" || !item.Step.Present() {
						t.Fatalf("unmapped value lost the run position: %+v", item)
					}
				}
			}
			if findings != tc.want {
				t.Fatalf("got %d findings, want %d", findings, tc.want)
			}
		})
	}
	if findings := UnencodedWorkflowCommandValues(workflows.BoundStep{}, nil); findings != nil {
		t.Fatalf("absent step: %+v", findings)
	}
}

func TestUnencodedWorkflowCommandValues(t *testing.T) {
	t.Parallel()
	untrusted := func(name string) lineBreakTaint {
		switch name {
		case "TITLE", "BODY":
			return untrustedTaint("${{ github.event.issue.title }}")
		case "SERIALIZED":
			return lineBreakTaint{source: "${{ toJSON(github.event.issue.title) }}", backslash: true}
		}
		return lineBreakTaint{}
	}
	for _, tc := range []struct {
		name, script string
		posix        bool
		want         []string
	}{
		{"double-quoted variable", `echo "::warning::Version '${TITLE}' is old"`, false, []string{"warning ${TITLE}"}},
		{"short variable", `echo "::error::$TITLE"`, false, []string{"error $TITLE"}},
		{"unquoted variable", `echo ::notice:: $TITLE`, false, []string{"notice $TITLE"}},
		{"properties", `echo "::error title=$TITLE::message"`, false, []string{"error $TITLE"}},
		{"separate arguments", `echo -n "::warning::" "$TITLE"`, false, []string{"warning $TITLE"}},
		{"two variables", `echo "::notice::$TITLE $BODY"`, false, []string{"notice $TITLE", "notice $BODY"}},
		{"uppercase command", `echo "::WARNING::$TITLE"`, false, []string{"warning $TITLE"}},
		{"leading whitespace", `echo "  ::debug::$TITLE"`, false, []string{"debug $TITLE"}},
		{"untrusted expression", `echo "::warning::${{ github.event.issue.title }}"`, false, []string{"warning ${{ github.event.issue.title }}"}},
		{"single-quoted expression", `echo '::warning::${{ github.event.issue.body }}'`, false, []string{"warning ${{ github.event.issue.body }}"}},
		{"expression after literal", `echo "::add-mask::x${{ github.event.comment.body }}y"`, false, []string{"add-mask ${{ github.event.comment.body }}"}},
		{"stderr", `echo "::warning::$TITLE" >&2`, false, []string{"warning $TITLE"}},
		{"stderr redirect only", `echo "::warning::$TITLE" 2>/dev/null`, false, []string{"warning $TITLE"}},
		{"input redirect", `echo "::warning::$TITLE" </dev/null`, false, []string{"warning $TITLE"}},
		{"inside condition", "if true; then\n  echo \"::warning::$TITLE\"\nfi", false, []string{"warning $TITLE"}},
		{"posix shell", `echo "::warning::$TITLE"`, true, []string{"warning $TITLE"}},
		{"command after unknown value", `echo "::notice::$(date) $TITLE"`, false, []string{"notice $TITLE"}},
		{"line after literal break", "echo \"note\n::warning::$TITLE\"", false, []string{"warning $TITLE"}},
		{"escaped quotes", `echo "::error::Title \"${TITLE}\" is invalid"`, false, []string{"error ${TITLE}"}},
		{"escaped quotes in sh", `echo "::error::Title \"${TITLE}\" is invalid"`, true, []string{"error ${TITLE}"}},
		{"escaped space", `echo ::notice::\ $TITLE`, false, []string{"notice $TITLE"}},
		{"literal backslash escape in bash", `echo "::notice::\t${TITLE}"`, false, []string{"notice ${TITLE}"}},
		{"single-quoted newline escape", `echo '::warning::\n' "$TITLE"`, true, []string{"warning $TITLE"}},
		{"hexadecimal escape in sh", `echo "::notice::\x0a$TITLE"`, true, []string{"notice $TITLE"}},
		{"ansi-c quoting", `echo $'::warning::' "$TITLE"`, false, []string{"warning $TITLE"}},
		{"locale quoting", `echo $"::warning::$TITLE"`, false, []string{"warning $TITLE"}},
		{"default value", `echo "::warning::${TITLE:-none}"`, false, []string{"warning ${TITLE:-none}"}},
		{"substring", `echo "::warning::${TITLE:0:200}"`, false, []string{"warning ${TITLE:0:200}"}},
		{"uppercase", `echo "::warning::${TITLE^^}"`, false, []string{"warning ${TITLE^^}"}},
		{"suffix removal", `echo "::warning::${TITLE%:*}"`, false, []string{"warning ${TITLE%:*}"}},
		{"escape expansion", `echo "::warning::${TITLE@E}"`, false, []string{"warning ${TITLE@E}"}},
		{"line feed replacement keeps carriage return", `echo "::warning::${TITLE//$'\n'/%0A}"`, false, []string{"warning ${TITLE//$'\\n'/%0A}"}},
		{"first match replacement", `echo "::warning::${TITLE/[$'\r\n']/ }"`, false, []string{"warning ${TITLE/[$'\\r\\n']/ }"}},
		{"negated bracket replacement", `echo "::warning::${TITLE//[!$'\r\n']/ }"`, false, []string{"warning ${TITLE//[!$'\\r\\n']/ }"}},
		{"tainted replacement", `echo "::warning::${OTHER//a/$TITLE}"`, false, []string{"warning ${OTHER//a/$TITLE}"}},
		{"default assignment", ": \"${TITLE:=x}\"\necho \"::warning::$TITLE\"", false, []string{"warning $TITLE"}},
		{"percent encoding only", "TITLE=\"${TITLE//%/%25}\"\necho \"::warning::$TITLE\"", false, []string{"warning $TITLE"}},
		{"assignment after echo", "echo \"::notice::${TITLE}\"\nTITLE=\"${TITLE//[$'\\r\\n']/ }\"", false, []string{"notice ${TITLE}"}},
		{"unencoded reassignment", "TITLE=\"Issue: ${TITLE}\"\necho \"::notice::${TITLE}\"", false, []string{"notice ${TITLE}"}},
		{"copied variable", "COPY=\"$TITLE\"\necho \"::notice::$COPY\"", false, []string{"notice $COPY"}},
		{"appended variable", "TITLE+=x\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"exported name", "export TITLE\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"stdout restored to stderr", `echo "::warning::$TITLE" >/dev/null >&2`, false, []string{"warning $TITLE"}},
		{"stdout duplicated before stderr moves", `echo "::warning::$TITLE" >&2 2>/dev/null`, false, []string{"warning $TITLE"}},
		{"literal stop token", "token=abc\necho \"::stop-commands::$token\"\necho \"::notice::$TITLE\"\necho \"::$token::\"", false, []string{"notice $TITLE"}},
		{"stop token from environment", "echo \"::stop-commands::$OTHER\"\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"output after resume", "token=\"$(uuidgen)\"\necho \"::stop-commands::$token\"\necho \"::warning::$BODY\"\necho \"::$token::\"\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"stop in one branch", "token=\"$(uuidgen)\"\nif test -n x; then echo \"::stop-commands::$token\"; fi\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"serialized expression with escaping echo", `echo -e "::notice::${{ toJSON(github.event.issue.title) }}"`, false, []string{"notice ${{ toJSON(github.event.issue.title) }}"}},
		{"serialized expression in sh", `echo "::notice::${{ toJSON(github.event.issue.title) }}"`, true, []string{"notice ${{ toJSON(github.event.issue.title) }}"}},
		{"serialized variable with xpg_echo", "shopt -s xpg_echo\necho \"::notice::${SERIALIZED}\"", false, []string{"notice ${SERIALIZED}"}},
		{"xpg_echo quiet set", "shopt -qs xpg_echo\necho \"::notice::$SERIALIZED\"", false, []string{"notice $SERIALIZED"}},
		{"function argument", "notice() { echo \"::notice::$1\"; }\nnotice \"$TITLE\"", false, []string{"notice $TITLE"}},
		{"function argument list", "notice() { echo \"::notice::$*\"; }\nnotice ok \"${TITLE}\"", false, []string{"notice ${TITLE}"}},
		{"function argument expression", "notice() { echo \"::notice::$@\"; }\nnotice \"${{ github.event.issue.body }}\"", false, []string{"notice ${{ github.event.issue.body }}"}},
		{"nested function argument", "inner() { echo \"::notice::$1\"; }\nouter() { inner \"$2\"; }\nouter ok \"$TITLE\"", false, []string{"notice $TITLE"}},
		{"builtin shopt inside a shadowing function", "shopt() { builtin shopt -s xpg_echo; }\nshopt -u xpg_echo\necho \"::notice::$SERIALIZED\"", false, []string{"notice $SERIALIZED"}},
		{"builtin shopt", "builtin shopt -s xpg_echo\necho \"::notice::$SERIALIZED\"", false, []string{"notice $SERIALIZED"}},
		{"command shopt", "command -p shopt -s xpg_echo\necho \"::notice::$SERIALIZED\"", false, []string{"notice $SERIALIZED"}},
		{"arithmetic for loop", "for ((i = 0; i < 1; i++)); do echo \"::notice::$TITLE\"; done", false, []string{"notice $TITLE"}},
		{"tenth function argument", "notice() { echo \"::notice::$@\"; }\nnotice 1 2 3 4 5 6 7 8 9 \"$TITLE\"", false, []string{"notice $TITLE"}},
		{"unset -v keeps the function", "enable_xpg() { shopt -s xpg_echo; }\nunset -v enable_xpg\nenable_xpg\necho \"::notice::$SERIALIZED\"", false, []string{"notice $SERIALIZED"}},
		{"command without a name", "command -p\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"builtin echo", `builtin echo "::notice::$TITLE"`, false, []string{"notice $TITLE"}},
		{"shift drops the first argument", "notice() { shift; echo \"::notice::$1\"; }\nnotice safe \"$TITLE\"", false, []string{"notice $TITLE"}},
		{"shift by a count", "notice() { shift 2; echo \"::notice::$1\"; }\nnotice a b \"$TITLE\"", false, []string{"notice $TITLE"}},
		{"shift count beyond the arguments", "notice() { shift 3; echo \"::notice::$1\"; }\nnotice \"$TITLE\" ok", false, []string{"notice $TITLE"}},
		{"shift by an unknown count", "notice() { shift \"$N\"; echo \"::notice::$1\"; }\nnotice safe \"$TITLE\"", false, []string{"notice $TITLE"}},
		{"shift in one branch", "notice() { if test -n x; then shift; fi; echo \"::notice::$1\"; }\nnotice safe \"$TITLE\"", false, []string{"notice $TITLE"}},
		{"set -- binds positional parameters", "set -- \"$TITLE\"\necho \"::notice::$1\"", false, []string{"notice $TITLE"}},
		{"set - binds positional parameters", "set - safe \"$TITLE\"\necho \"::notice::$2\"", false, []string{"notice $TITLE"}},
		{"set binds arguments after options", "set -eo pipefail \"$TITLE\"\necho \"::notice::$1\"", false, []string{"notice $TITLE"}},
		{"set -- in a function keeps the caller's parameters", "reset() { set -- safe; }\nset -- \"$TITLE\"\nreset\necho \"::notice::$1\"", false, []string{"notice $TITLE"}},
		{"tenth function argument by number", "notice() { echo \"::notice::${10}\"; }\nnotice 1 2 3 4 5 6 7 8 9 \"$TITLE\"", false, []string{"notice $TITLE"}},
		{"loop over function arguments", "notice() { for message; do echo \"::notice::$message\"; done; }\nnotice ok \"$TITLE\"", false, []string{"notice $TITLE"}},
		{"exec echo", `exec echo "::notice::$TITLE"`, false, []string{"notice $TITLE"}},
		{"exec echo with an argument zero", `exec -a name echo "::notice::$TITLE"`, false, []string{"notice $TITLE"}},
		{"exec echo with clustered options", `exec -ca name echo "::notice::$TITLE"`, false, []string{"notice $TITLE"}},
		{"exec echo with escapes", `exec echo -e "::notice::$SERIALIZED"`, true, []string{"notice $SERIALIZED"}},
		{"exec skips a shadowing function", "echo() { :; }\nexec echo \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"exec moves stdout to stderr", "exec 1>&2\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"exec keeps stdout on another descriptor", "exec 3>&1 >/dev/null\necho \"::notice::$TITLE\" >&3", false, []string{"notice $TITLE"}},
		{"exec redirection in a subshell", "( exec >/dev/null )\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"exec redirection in one branch", "if test -n x; then exec >/dev/null; fi\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"exec redirection in the background", "exec >/dev/null &\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"echo by path", `/usr/bin/echo "::notice::$TITLE"`, false, []string{"notice $TITLE"}},
		{"exec into a tee process substitution", "exec > >(tee -a build.log)\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"echo into a cat process substitution", `echo "::notice::$TITLE" > >(cat)`, false, []string{"notice $TITLE"}},
		{"echo with both streams into a tee process substitution", `echo "::notice::$TITLE" &> >(tee)`, false, []string{"notice $TITLE"}},
		{"echo into a tee and cat pipeline process substitution", `echo "::notice::$TITLE" > >(tee -a build.log | cat)`, false, []string{"notice $TITLE"}},
		{"echo into a cat and tee pipeline with stderr process substitution", `echo "::notice::$TITLE" > >(cat |& tee)`, false, []string{"notice $TITLE"}},
		{"echo to /dev/stderr", `echo "::notice::$TITLE" >/dev/stderr`, false, []string{"notice $TITLE"}},
		{"echo to /dev/fd/2", `echo "::notice::$TITLE" >/dev/fd/2`, false, []string{"notice $TITLE"}},
		{"echo to /proc/self/fd/1", `echo "::notice::$TITLE" >/proc/self/fd/1`, false, []string{"notice $TITLE"}},
		{"echo to a saved descriptor path", `echo "::notice::$TITLE" 3>&1 >/dev/null >/dev/fd/3`, false, []string{"notice $TITLE"}},
		{"echo with both streams to /dev/stderr", `echo "::notice::$TITLE" &>/dev/stderr`, false, []string{"notice $TITLE"}},
		{"exec stdout to /dev/stderr", "exec >/dev/stderr\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"tee to /dev/stderr", `echo "::notice::$TITLE" | tee /dev/stderr >/dev/null`, false, []string{"notice $TITLE"}},
		{"tee to a cat process substitution", `echo "::notice::$TITLE" | tee >(cat) >/dev/null`, false, []string{"notice $TITLE"}},
		{"cat with standard input among files", `echo "::notice::$TITLE" | cat - /dev/null`, false, []string{"notice $TITLE"}},
		{"cat with options and standard input", `echo "::notice::$TITLE" | cat -u -- -`, false, []string{"notice $TITLE"}},
		{"pipe into a function that wraps tee", "log() { tee -a build.log; }\necho \"::notice::$TITLE\" | log", false, []string{"notice $TITLE"}},
		{"pipe into a function that wraps tee to stderr", "log() { tee /dev/fd/2 >/dev/null; }\necho \"::notice::$TITLE\" | log", false, []string{"notice $TITLE"}},
		{"pipe into a function that wraps a pipeline", "log() { tee -a build.log | cat; }\necho \"::notice::$TITLE\" | log", false, []string{"notice $TITLE"}},
		{"pipe into a function defined in one branch", "if test -n x; then log() { cat; }; else log() { :; }; fi\necho \"::notice::$TITLE\" | log", false, []string{"notice $TITLE"}},
		{"pipe into a function that declares a local first", "log() { local file=build.log; tee -a \"$file\"; }\necho \"::notice::$TITLE\" | log", false, []string{"notice $TITLE"}},
		{"pipe into a function that echoes first", "log() { echo \"log start\"; cat; }\necho \"::notice::$TITLE\" | log", false, []string{"notice $TITLE"}},
		{"pipe into a function that creates a directory first", "log() { mkdir -p logs; tee -a logs/build.log; }\necho \"::notice::$TITLE\" | log", false, []string{"notice $TITLE"}},
		{"pipe into a function with tests and assignments first", "log() { [[ -n x ]]; (( 1 )); FILE=build.log; tee -a \"$FILE\"; }\necho \"::notice::$TITLE\" | log", false, []string{"notice $TITLE"}},
		{"pipe into a function whose first command reads a file", "log() { grep x </dev/null; cat; }\necho \"::notice::$TITLE\" | log", false, []string{"notice $TITLE"}},
		{"pipe into a function whose first command reads and writes a file", "log() { grep x <>/dev/null >/dev/null; cat; }\necho \"::notice::$TITLE\" | log", false, []string{"notice $TITLE"}},
		{"pipe into a function with a background command first", "log() { sleep 0 & cat; }\necho \"::notice::$TITLE\" | log", false, []string{"notice $TITLE"}},
		{"pipe into a subshell with several statements", `echo "::notice::$TITLE" | ( mkdir -p logs; cat )`, false, []string{"notice $TITLE"}},
		{"pipe into a function with an if", "log() { if [ -n \"${LOG_FILE:-}\" ]; then tee -a \"$LOG_FILE\"; else cat; fi; }\necho \"::notice::$TITLE\" | log", false, []string{"notice $TITLE"}},
		{"pipe into a function with an elif", "log() { if [ -n \"${A:-}\" ]; then :; elif [ -n \"${B:-}\" ]; then :; else cat; fi; }\necho \"::notice::$TITLE\" | log", false, []string{"notice $TITLE"}},
		{"pipe into a function with a case", "log() { case \"${LOG_MODE:-plain}\" in plain) cat ;; *) tee -a build.log ;; esac; }\necho \"::notice::$TITLE\" | log", false, []string{"notice $TITLE"}},
		{"pipe into a function with an if before cat", "log() { if [ -n \"${V:-}\" ]; then echo verbose; fi; cat; }\necho \"::notice::$TITLE\" | log", false, []string{"notice $TITLE"}},
		{"pipe into a function with a case before cat", "log() { case x in x) echo start ;; esac; cat; }\necho \"::notice::$TITLE\" | log", false, []string{"notice $TITLE"}},
		{"pipe into a function with a group before cat", "log() { { echo a; echo b; }; ( : ); cat; }\necho \"::notice::$TITLE\" | log", false, []string{"notice $TITLE"}},
		{"pipe into a read and cat", `echo "::notice::$TITLE" | { read -r first; cat; }`, false, []string{"notice $TITLE"}},
		{"pipe into a read with options and cat", `echo "::notice::$TITLE" | { read -r -n 4 -p prompt -t 1 first; cat; }`, false, []string{"notice $TITLE"}},
		{"pipe into a function with an or list first", "log() { mkdir -p logs || true; tee -a logs/build.log; }\necho \"::notice::$TITLE\" | log", false, []string{"notice $TITLE"}},
		{"pipe into a read in an or list and cat", `echo "::notice::$TITLE" | { read -r first || true; cat; }`, false, []string{"notice $TITLE"}},
		{"pipe into an and list before cat", `echo "::notice::$TITLE" | { [ -n "${CI:-}" ] && echo "ci" >&2; cat; }`, false, []string{"notice $TITLE"}},
		{"pipe into a for loop before cat", `echo "::notice::$TITLE" | { for i in 1; do :; done; cat; }`, false, []string{"notice $TITLE"}},
		{"pipe into a while loop before cat", `echo "::notice::$TITLE" | { while false; do :; done; cat; }`, false, []string{"notice $TITLE"}},
		{"pipe into a read from another descriptor and cat", `echo "::notice::$TITLE" | { read -r -u 3 x 3</dev/null || true; cat; }`, false, []string{"notice $TITLE"}},
		{"pipe into a pipeline before cat", `echo "::notice::$TITLE" | { echo a | wc -l; cat; }`, false, []string{"notice $TITLE"}},
		{"pipe into tee or true", `echo "::notice::$TITLE" | { tee -a build.log || true; }`, false, []string{"notice $TITLE"}},
		{"pipe into a function ending in tee or true", "log() { mkdir -p logs; tee -a logs/build.log || true; }\necho \"::notice::$TITLE\" | log", false, []string{"notice $TITLE"}},
		{"pipe into a while loop around cat", `echo "::notice::$TITLE" | { while true; do cat; break; done; }`, false, []string{"notice $TITLE"}},
		{"pipe into a while loop that reads a line and cats the rest", `echo "::notice::$TITLE" | { while read -r line; do cat; done; }`, false, []string{"notice $TITLE"}},
		{"pipe into a for loop that reads once before cat", `echo "::notice::$TITLE" | { for i in 1; do read -r first; done; cat; }`, false, []string{"notice $TITLE"}},
		{"pipe into a for loop that reads a fixed number of lines before cat", `echo "::notice::$TITLE" | { for i in 1 2 3; do read -r line || true; done; cat; }`, false, []string{"notice $TITLE"}},
		{"pipe into an until read loop before cat", `echo "::notice::$TITLE" | { until read -r first; do :; done; cat; }`, false, []string{"notice $TITLE"}},
		{"pipe into a while read loop that breaks before cat", `echo "::notice::$TITLE" | { while read -r line; do break; done; cat; }`, false, []string{"notice $TITLE"}},
		{"pipe into an arithmetic loop that breaks before cat", `echo "::notice::$TITLE" | { for ((;;)); do read -r line; break; done; cat; }`, false, []string{"notice $TITLE"}},
		{"pipe into a subshell that exits before cat", `echo "::notice::$TITLE" | { ( exit 0 ); cat; }`, false, []string{"notice $TITLE"}},
		{"pipe into a subshell that echoes and exits before cat", `echo "::notice::$TITLE" | { ( echo start; exit 0; cat >/dev/null ); cat; }`, false, []string{"notice $TITLE"}},
		{"pipe into a subshell whose block exits before cat", `echo "::notice::$TITLE" | { ( { exit 0; } ); cat; }`, false, []string{"notice $TITLE"}},
		{"pipe into a subshell whose function exits before cat", "stop() { exit 0; }\necho \"::notice::$TITLE\" | { ( stop ); cat; }", false, []string{"notice $TITLE"}},
		{"pipe into a cat that reads a file before cat", `echo "::notice::$TITLE" | { cat </dev/null; cat; }`, false, []string{"notice $TITLE"}},
		{"pipe into a cat of a file before cat", `echo "::notice::$TITLE" | { cat /dev/null; cat; }`, false, []string{"notice $TITLE"}},
		{"pipe into a case that may match nothing before cat", `echo "::notice::$TITLE" | { case x in y) exit 0 ;; esac; cat; }`, false, []string{"notice $TITLE"}},
		{"pipe into a function that returns before cat", "log() { return; }\necho \"::notice::$TITLE\" | { log; cat; }", false, []string{"notice $TITLE"}},
		{"pipe into a timed cat", `echo "::notice::$TITLE" | { time cat; } 2>/dev/null`, false, []string{"notice $TITLE"}},
		{"pipe into a block that defines a function before cat", `echo "::notice::$TITLE" | { f() { :; }; cat; }`, false, []string{"notice $TITLE"}},
		{"pipe into a pipeline that exits before cat", `echo "::notice::$TITLE" | { exit 0 | true; cat; }`, false, []string{"notice $TITLE"}},
		{"pipe into a block", `echo "::notice::$TITLE" | { tee -a build.log; }`, false, []string{"notice $TITLE"}},
		{"quoted value with escaping echo", `echo -e "::notice::${TITLE@Q}"`, false, []string{"notice ${TITLE@Q}"}},
		{"stderr inside a block with discarded stdout", `{ echo "::notice::$TITLE" >&2; } >/dev/null`, false, []string{"notice $TITLE"}},
		{"stderr of a stage before a counting stage", `echo "::notice::$TITLE" >&2 | wc -l`, false, []string{"notice $TITLE"}},
		{"array element", "messages=(\"$TITLE\")\necho \"::notice::${messages[0]}\"", false, []string{"notice ${messages[0]}"}},
		{"array element assignment", "messages=(safe)\nmessages[1]=\"$TITLE\"\necho \"::notice::${messages[1]}\"", false, []string{"notice ${messages[1]}"}},
		{"loop-carried copy over three iterations", "a=\nb=\nfor i in 1 2 3; do echo \"::notice::$a\"; a=\"$b\"; b=\"$TITLE\"; done", false, []string{"notice $a"}},
		{"loop-carried copy chain", "a=\"$TITLE\"\nfor i in 1 2 3; do echo \"::notice::$c\"; c=$b; b=$a; done", false, []string{"notice $c"}},
		{"case that may keep the value", "case \"$RUNNER_OS\" in Linux) TITLE=linux ;; esac\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"printf string into a variable", "printf -v COPY '%s' \"$TITLE\"\necho \"::notice::$COPY\"", false, []string{"notice $TITLE"}},
		{"printf quoting into a variable with escaping echo", "printf -v COPY '%q' \"$TITLE\"\necho -e \"::notice::$COPY\"", false, []string{"notice $TITLE"}},
		{"printf escapes into a variable", "printf -v COPY '%b' \"$SERIALIZED\"\necho \"::notice::$COPY\"", false, []string{"notice $SERIALIZED"}},
		{"printf with a variable format", "printf -v COPY \"$FORMAT\" \"$TITLE\"\necho \"::notice::$COPY\"", false, []string{"notice $TITLE"}},
		{"deserialized expression", `echo "::notice::${{ fromJSON(toJSON(github.event.issue.title)) }}"`, false, []string{"notice ${{ fromJSON(toJSON(github.event.issue.title)) }}"}},
		{"replacement of line-break pairs", "TITLE=\"${TITLE//[$'\\r\\n'][$'\\r\\n']/ }\"\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"replacement that inserts a line break", "TITLE=\"${TITLE//[$'\\r\\n']/$'\\n'}\"\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"local variable restored after a call", "f() { local TITLE=x; }\nf\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"local variable inside the function", "f() { local COPY=\"$TITLE\"; echo \"::notice::$COPY\"; }\nf", false, []string{"notice $COPY"}},
		{"global declaration inside a function", "f() { declare -g COPY=\"$TITLE\"; }\nf\necho \"::notice::$COPY\"", false, []string{"notice $COPY"}},
		{"assignment before a function call", "notice() { echo \"::notice::$COPY\"; }\nCOPY=\"$TITLE\" notice", false, []string{"notice $COPY"}},
		{"unicode escapes in the command prefix", "echo -e '\\" + "u003a\\" + "u003anotice::'\"$TITLE\"", false, []string{"notice $TITLE"}},
		{"read prompt is not a destination", "read -p TITLE COPY <<< ok\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"read from an untrusted here-string", "read -r COPY <<< \"$TITLE\"\necho \"::notice::$COPY\"", false, []string{"notice $COPY"}},
		{"read into an array from an untrusted here-string", "read -r -a WORDS <<< \"$TITLE\"\necho \"::notice::${WORDS[*]}\"", false, []string{"notice ${WORDS[*]}"}},
		{"mapfile from an untrusted here-string", "mapfile -t LINES <<< \"$TITLE\"\necho \"::notice::${LINES[*]}\"", false, []string{"notice ${LINES[*]}"}},
		{"getopts option argument", "getopts 'a:' option \"$TITLE\"\necho \"::notice::$OPTARG\"", false, []string{"notice $TITLE"}},
		{"stop token from a constant substitution", "token=\"$(echo known)\"\necho \"::stop-commands::$token\"\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"quoted echo command word", `"echo" "::notice::$TITLE"`, false, []string{"notice $TITLE"}},
		{"forwarded positional parameters", "notice() { echo \"::notice::$2\"; }\nset -- safe \"$TITLE\"\nnotice \"$@\"", false, []string{"notice $TITLE"}},
		{"assignment by parameter expansion", "DUMMY=\"${COPY:=$TITLE}\"\necho \"::notice::$COPY\"", false, []string{"notice $COPY"}},
		{"early return skips the sanitizer", "sanitize() { if test -z \"$READY\"; then return; fi; TITLE=safe; }\nsanitize\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"escaped command separators", `echo \:\:notice\:\:"$TITLE"`, false, []string{"notice $TITLE"}},
		{"stop token resumed by printf", "token=$(uuidgen)\necho \"::stop-commands::$token\"\nprintf '::%s::\\n' \"$token\"\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"escape split across adjacent literals", `echo -e '\x3''a:notice::'"$TITLE"`, false, []string{"notice $TITLE"}},
		{"stderr line between stdout writes", "echo -n \"::notice::\"\necho status >&2\necho \"$TITLE\"", false, []string{"notice $TITLE"}},
		{"prefix and value on the same branch", "if [ -n x ]; then echo -n \"::notice::\"; COPY=\"$TITLE\"; fi\necho \"$COPY\"", false, []string{"notice $COPY"}},
		{"cat that squeezes blank lines", `echo "::notice::$TITLE" | cat -s`, false, []string{"notice $TITLE"}},
		{"pipe into a subshell", `echo "::notice::$TITLE" | ( cat )`, false, []string{"notice $TITLE"}},
		{"echo through a three-stage pipeline", `echo "::notice::$TITLE" | tee -a build.log | cat`, false, []string{"notice $TITLE"}},
		{"builtin command with a path", `builtin command /bin/echo "::notice::$TITLE"`, false, []string{"notice $TITLE"}},
		{"echo by path with escapes", `exec /bin/echo -e "::notice::$SERIALIZED"`, false, []string{"notice $SERIALIZED"}},
		{"env echo", `env echo "::notice::$TITLE"`, false, []string{"notice $TITLE"}},
		{"env echo after options and assignments", `env -i -u HOME --unset=PATH --chdir / -- LANG=C echo "::notice::$TITLE"`, false, []string{"notice $TITLE"}},
		{"env echo after an attached option argument", `env -C/ echo "::notice::$TITLE"`, false, []string{"notice $TITLE"}},
		{"env echo after an empty environment", `env - echo "::notice::$TITLE"`, false, []string{"notice $TITLE"}},
		{"env skips a shadowing function", "echo() { :; }\nenv echo \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"env echo by path", `env A=b /usr/bin/echo "::notice::$TITLE"`, false, []string{"notice $TITLE"}},
		{"function defined per branch", "if test -n x; then toggle() { shopt -s xpg_echo; }; else toggle() { :; }; fi\ntoggle\necho \"::notice::$SERIALIZED\"", false, []string{"notice $SERIALIZED"}},
		{"function defined in one branch", "if test -n x; then enable_xpg() { shopt -s xpg_echo; }; fi\nenable_xpg\necho \"::notice::$SERIALIZED\"", false, []string{"notice $SERIALIZED"}},
		{"xpg_echo in a called function", "enable_xpg() { shopt -s xpg_echo; }\nenable_xpg\necho \"::notice::$SERIALIZED\"", false, []string{"notice $SERIALIZED"}},
		{"assignment in a called function", "load() { COPY=\"$TITLE\"; }\nload\necho \"::notice::$COPY\"", false, []string{"notice $COPY"}},
		{"xpg_echo status query", "shopt -s xpg_echo\nshopt xpg_echo\necho \"::notice::$SERIALIZED\"", false, []string{"notice $SERIALIZED"}},
		{"xpg_echo in one branch", "if test -n x; then shopt -s xpg_echo; fi\necho \"::notice::$SERIALIZED\"", false, []string{"notice $SERIALIZED"}},
		{"serialized variable with escaping echo", `echo -e "::notice::$SERIALIZED"`, false, []string{"notice $SERIALIZED"}},
		{"loop over untrusted value", "for message in \"$TITLE\"; do echo \"::notice::$message\"; done", false, []string{"notice $message"}},
		{"quoted echo option", `echo '-n' "::notice::"` + "\necho \"$TITLE\"", false, []string{"notice $TITLE"}},
		{"double-quoted echo option", `echo "-n" "::notice::$TITLE"`, false, []string{"notice $TITLE"}},
		{"echo prints name", "echo TITLE\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"command reads name", "printenv TITLE > /dev/null\necho \"::notice::${TITLE}\"", false, []string{"notice ${TITLE}"}},
		{"assignment in one branch", "if test -n x; then TITLE=x; fi\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"escapes disabled again", `echo -eE "::notice::\n$TITLE"`, false, []string{"notice $TITLE"}},
		{"double-quoted line continuation", "echo \"::notice::a\\\n$TITLE\"", false, []string{"notice $TITLE"}},
		{"unquoted line continuation", "echo ::notice::a\\\n$TITLE", false, []string{"notice $TITLE"}},
		{"backslash removed before escaping echo", "TITLE=\"${TITLE//[$'\\r\\n']/ }\"\nTITLE=\"${TITLE//\\\\/x}\"\necho -e \"::notice::$TITLE\"", false, nil},
		{"test command keeps the line", "echo -n \"::notice::\"\n[[ -n x ]]\necho \"$TITLE\"", false, []string{"notice $TITLE"}},
		{"unknown command resets the line", "echo -n \"::notice::\"\nhostname\necho \"$TITLE\"", false, nil},
		{"assignment in elif branches", "if test -n x; then TITLE=x; elif test -n y; then TITLE=y; fi\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"assignment in and list", "true && TITLE=x\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"assignment in case item", "case x in a) TITLE=x;; esac\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"assignment in subshell", "( TITLE=x )\necho \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},
		{"assignment later in loop", "while test -n x; do\n  echo \"::notice::$TITLE\"\n  TITLE=x\ndone", false, []string{"notice $TITLE"}},
		{"function body", "f() { echo \"::notice::$TITLE\"; }", false, []string{"notice $TITLE"}},
		{"background", `echo "::notice::$TITLE" &`, false, []string{"notice $TITLE"}},
		{"timed", `time echo "::notice::$TITLE"`, false, []string{"notice $TITLE"}},
		{"piped to tee", `echo "::warning::$TITLE" | tee -a "$GITHUB_STEP_SUMMARY"`, false, []string{"warning $TITLE"}},
		{"piped to cat", `echo "::warning::$TITLE" | cat -`, false, []string{"warning $TITLE"}},
		{"prefix from earlier echo", "echo -n \"::notice::\"\necho \"${TITLE}\"", false, []string{"notice ${TITLE}"}},
		{"echo stopped by escape", "echo -e \"::notice::\\c\"\necho \"$TITLE\"", false, []string{"notice $TITLE"}},
		{"escapes after line breaks are removed", "TITLE=\"${TITLE//[$'\\r\\n']/ }\"\necho -e \"::notice::$TITLE\"", false, []string{"notice $TITLE"}},

		{"trusted variable", `echo "::warning::$OTHER"`, false, nil},
		{"trusted expression", `echo "::warning::${{ github.sha }}"`, false, nil},
		{"branch name expression", `echo "::notice::${{ github.head_ref }}"`, false, nil},
		{"workflow run branch", `echo "::notice::${{ github.event.workflow_run.pull_requests[0].head.ref }}"`, false, nil},
		{"serialized expression", `echo "::notice::${{ toJSON(github.event.issue.title) }}"`, false, nil},
		{"serialized variable", `echo "::notice::$SERIALIZED"`, false, nil},
		{"xpg_echo unset again", "shopt -s xpg_echo\nshopt -u xpg_echo\necho \"::notice::$SERIALIZED\"", false, nil},
		{"xpg_echo with escapes disabled", "shopt -s xpg_echo\necho -E \"::notice::$SERIALIZED\"", false, nil},
		{"other shell option", "shopt -s extglob\necho \"::notice::$SERIALIZED\"", false, nil},
		{"set option namespace", "shopt -so xpg_echo\necho \"::notice::$SERIALIZED\"", false, nil},
		{"xpg_echo in an uncalled function", "enable_xpg() { shopt -s xpg_echo; }\necho \"::notice::$SERIALIZED\"", false, nil},
		{"function called before its definition", "enable_xpg\nenable_xpg() { shopt -s xpg_echo; }\necho \"::notice::$SERIALIZED\"", false, nil},
		{"recursive function", "again() { again; }\nagain\necho \"::notice::$SERIALIZED\"", false, nil},
		{"function defined in a subshell", "( enable_xpg() { shopt -s xpg_echo; } )\nenable_xpg || true\necho \"::notice::$SERIALIZED\"", false, nil},
		{"function redefined before the call", "enable_xpg() { shopt -s xpg_echo; }\nenable_xpg() { :; }\nenable_xpg\necho \"::notice::$SERIALIZED\"", false, nil},
		{"function argument without untrusted value", "notice() { echo \"::notice::$1\"; }\nnotice ok", false, nil},
		{"positional parameters restored after a call", "keep() { :; }\nkeep \"$TITLE\"\necho \"::notice::$1\"", false, nil},
		{"function removed with unset -f", "enable_xpg() { shopt -s xpg_echo; }\nunset -f enable_xpg\nenable_xpg 2>/dev/null || true\necho \"::notice::$SERIALIZED\"", false, nil},
		{"function removed with plain unset", "enable_xpg() { shopt -s xpg_echo; }\nunset enable_xpg\nenable_xpg 2>/dev/null || true\necho \"::notice::$SERIALIZED\"", false, nil},
		{"command skips a shadowing function", "shopt() { builtin shopt -s xpg_echo; }\ncommand shopt -u xpg_echo\necho \"::notice::$SERIALIZED\"", false, nil},
		{"command lookup", "enable_xpg() { shopt -s xpg_echo; }\ncommand -v enable_xpg\necho \"::notice::$SERIALIZED\"", false, nil},
		{"shift drops the untrusted argument", "notice() { shift; echo \"::notice::$1\"; }\nnotice \"$TITLE\" safe", false, nil},
		{"set -- replaces positional parameters", "set -- \"$TITLE\"\nset -- safe\necho \"::notice::$1\"", false, nil},
		{"set with only options keeps positional parameters", "notice() { set -eo pipefail; echo \"::notice::$1\"; }\nnotice safe \"$TITLE\"", false, nil},
		{"exec echo ignores xpg_echo", "shopt -s xpg_echo\nexec echo \"::notice::$SERIALIZED\"", false, nil},
		{"exec echo in sh", `exec echo "::notice::$SERIALIZED"`, true, nil},
		{"exec printf", `exec printf '%s\n' "::notice::$TITLE"`, false, nil},
		{"exec discards stdout", "exec >/dev/null\necho \"::notice::$TITLE\"", false, nil},
		{"exec discards stdout and stderr", "exec 2>/dev/null 1>&2\necho \"::notice::$TITLE\"", false, nil},
		{"exec discards stdout before a pipe", "exec >/dev/null\necho \"::notice::$TITLE\" | tee", false, nil},
		{"exec discards stdout with an option", "exec -c >/dev/null\necho \"::notice::$TITLE\"", false, nil},
		{"echo into a discarding process substitution", `echo "::notice::$TITLE" > >(cat >/dev/null)`, false, nil},
		{"echo into a process substitution after stdout is discarded", "exec >/dev/null\necho \"::notice::$TITLE\" 2>&1 > >(tee)", false, nil},
		{"echo into a pipeline process substitution that discards stdout", `echo "::notice::$TITLE" > >(tee -a build.log | cat >/dev/null)`, false, nil},
		{"echo into a pipeline process substitution whose first stage discards stdout", `echo "::notice::$TITLE" > >(tee >/dev/null | cat)`, false, nil},
		{"echo into a counting pipeline process substitution", `echo "::notice::$TITLE" > >(tee | wc -l)`, false, nil},
		{"echo to /dev/stderr after stderr is discarded", `echo "::notice::$TITLE" 2>/dev/null >/dev/stderr`, false, nil},
		{"echo to a closed descriptor path", `echo "::notice::$TITLE" >/dev/fd/3`, false, nil},
		{"echo to /dev/stdin", `echo "::notice::$TITLE" >/dev/stdin`, false, nil},
		{"echo to a regular file", `echo "::notice::$TITLE" >build.log`, false, nil},
		{"echo to a process substitution after stdout is discarded", `echo "::notice::$TITLE" >/dev/null > >(cat)`, false, nil},
		{"tee to /dev/stdout after stdout is discarded", `echo "::notice::$TITLE" | tee /dev/stdout >/dev/null`, false, nil},
		{"tee to a regular file", `echo "::notice::$TITLE" | tee build.log >/dev/null`, false, nil},
		{"tee to a discarding process substitution", `echo "::notice::$TITLE" | tee >(cat >/dev/null) >/dev/null`, false, nil},
		{"cat with files only", `echo "::notice::$TITLE" | cat /dev/null`, false, nil},
		{"cat with standard input and stdout discarded", `echo "::notice::$TITLE" | cat - >/dev/null`, false, nil},
		{"pipe into a function that discards its input", "quiet() { cat >/dev/null; }\necho \"::notice::$TITLE\" | quiet", false, nil},
		{"pipe into a function that shadows tee", "tee() { cat >/dev/null; }\necho \"::notice::$TITLE\" | tee", false, nil},
		{"pipe into a recursive function", "log() { log; }\necho \"::notice::$TITLE\" | log", false, nil},
		{"pipe into a function whose first command consumes the input", "log() { wc -l; cat; }\necho \"::notice::$TITLE\" | log", false, nil},
		{"pipe into a function whose substitution consumes the input", "log() { local first=$(cat); tee; }\necho \"::notice::$TITLE\" | log", false, nil},
		{"pipe into a function whose helper function consumes the input", "drain() { cat >/dev/null; }\nlog() { drain; tee; }\necho \"::notice::$TITLE\" | log", false, nil},
		{"pipe into a function that shadows echo before tee", "echo() { cat >/dev/null; }\nlog() { echo start; tee; }\nbuiltin echo \"::notice::$TITLE\" | log", false, nil},
		{"pipe into a function with an if that drains the input", "log() { if [ -n x ]; then cat >/dev/null; fi; cat; }\necho \"::notice::$TITLE\" | log", false, nil},
		{"pipe into a function with an if whose condition drains the input", "log() { if cat >/dev/null; then cat; fi; }\necho \"::notice::$TITLE\" | log", false, nil},
		{"pipe into a function with a case word that drains the input", "log() { case \"$(cat)\" in *) cat ;; esac; }\necho \"::notice::$TITLE\" | log", false, nil},
		{"pipe into a function with a case pattern that drains the input", "log() { case x in $(cat)) : ;; *) cat ;; esac; }\necho \"::notice::$TITLE\" | log", false, nil},
		{"pipe into a function with a case that drains the input", "log() { case x in x) cat >/dev/null ;; esac; cat; }\necho \"::notice::$TITLE\" | log", false, nil},
		{"pipe into a function with an if that discards both branches", "log() { if [ -n x ]; then cat >/dev/null; else :; fi; }\necho \"::notice::$TITLE\" | log", false, nil},
		{"pipe into a read to a NUL delimiter and cat", `echo "::notice::$TITLE" | { read -r -d '' all; cat; }`, false, nil},
		{"pipe into a read to a delimiter and cat", `echo "::notice::$TITLE" | { read -r -d : prefix; cat; }`, false, []string{"notice $TITLE"}},
		{"pipe into a read of a fixed count and cat", `echo "::notice::$TITLE" | { read -r -N 100 prefix; cat; }`, false, []string{"notice $TITLE"}},
		{"pipe into a shadowed read and cat", "read() { cat >/dev/null; }\necho \"::notice::$TITLE\" | { read -r first; cat; }", false, nil},
		{"pipe into an or list that drains the input before cat", `echo "::notice::$TITLE" | { cat >/dev/null || true; cat; }`, false, nil},
		{"pipe into a while loop that drains the input before cat", `echo "::notice::$TITLE" | { while read -r line; do :; done; cat; }`, false, nil},
		{"pipe into a loop that reads until a conditional break before cat", `echo "::notice::$TITLE" | { while true; do read -r line || break; done; cat; }`, false, nil},
		{"pipe into an arithmetic loop that reads before cat", `echo "::notice::$TITLE" | { for ((;;)); do read -r line || break; done; cat; }`, false, nil},
		{"pipe into a loop that breaks before cat", `echo "::notice::$TITLE" | { while true; do break; cat; done; }`, false, nil},
		{"pipe into a function that returns before cat", "log() { return; cat; }\necho \"::notice::$TITLE\" | log", false, nil},
		{"pipe into a block that exits before cat", `echo "::notice::$TITLE" | { ( exit 0 ); exit 0; cat; }`, false, nil},
		{"pipe into a subshell that exits before its cat", `echo "::notice::$TITLE" | ( exit 0; cat )`, false, nil},
		{"pipe into a function that exits before cat", "stop() { exit 0; }\necho \"::notice::$TITLE\" | { stop; cat; }", false, nil},
		{"pipe into a subshell that drains the input before exit and cat", `echo "::notice::$TITLE" | { ( cat >/dev/null; exit 0 ); cat; }`, false, nil},
		{"pipe into a cat that reads a file", `echo "::notice::$TITLE" | cat </dev/null`, false, nil},
		{"pipe into a case that always exits before cat", `echo "::notice::$TITLE" | { case x in *) exit 0 ;; esac; cat; }`, false, nil},
		{"pipe into an if whose branches exit before cat", `echo "::notice::$TITLE" | { if [ -n x ]; then exit 0; else exit 1; fi; cat; }`, false, nil},
		{"pipe into a loop that exits before cat", `echo "::notice::$TITLE" | { while true; do exit 0; done; cat; }`, false, nil},
		{"pipe into a here-document whose substitution drains the input before cat", "echo \"::notice::$TITLE\" | { cat >/dev/null <<EOF\n$(cat)\nEOF\ncat; }", false, nil},
		{"pipe into a redirection whose substitution drains the input before cat", `echo "::notice::$TITLE" | { : >"$(cat >/dev/null)/dev/null"; cat; }`, false, nil},
		{"pipe into an until loop that reads in its body before cat", `echo "::notice::$TITLE" | { until false; do read -r line || break; done; cat; }`, false, nil},
		{"pipe into a for loop over a substitution before cat", `echo "::notice::$TITLE" | { for i in $(cat); do :; done; cat; }`, false, nil},
		{"pipe into a pipeline that drains the input before cat", `echo "::notice::$TITLE" | { cat | wc -l; cat; }`, false, nil},
		{"pipe into a block with several statements", `echo "::notice::$TITLE" | { read -r line; cat >/dev/null; }`, false, nil},
		{"echo into an input process substitution", `echo "::notice::$TITLE" > <(cat)`, false, nil},
		{"builtin with a path", `builtin /bin/echo "::notice::$TITLE" || true`, false, nil},
		{"builtin env", `builtin env echo "::notice::$TITLE" || true`, false, nil},
		{"echo by path ignores xpg_echo", "shopt -s xpg_echo\n/bin/echo \"::notice::$SERIALIZED\"", false, nil},
		{"env unsets a variable named echo", `env -u echo printf '%s\n' "::notice::$TITLE"`, false, nil},
		{"env unsets a variable named echo with a long option", `env --unset echo printf '%s\n' "::notice::$TITLE"`, false, nil},
		{"env passes echo as argument zero", `env -a echo printf '%s\n' "::notice::$TITLE"`, false, nil},
		{"env splits a string", "echo -n \"::notice::\"\nenv -S echo\necho \"$TITLE\"", false, nil},
		{"env splits a string with a long option", "echo -n \"::notice::\"\nenv --split-string=echo\necho \"$TITLE\"", false, nil},
		{"loop over literal words", "for message in a b; do echo \"::notice::$message\"; done", false, nil},
		{"loop over positional parameters", "for TITLE; do echo \"::notice::$TITLE\"; done", false, nil},
		{"formatted serialized expression", `echo "::notice::${{ format('{0}', toJSON(github.event.issue.body)) }}"`, false, nil},
		{"not a command line", `echo "Version $TITLE"`, false, nil},
		{"value before command", `echo "$TITLE ::warning::"`, false, nil},
		{"literal break ends command", "echo \"::warning::text\n$TITLE\"", false, nil},
		{"unknown command", `echo "::warn::$TITLE"`, false, nil},
		{"unclosed name", `echo "::warning:$TITLE"`, false, nil},
		{"pending name", `echo "::warning$TITLE"`, false, nil},
		{"pending colon", `echo "::warning:" "$TITLE"`, false, nil},
		{"pending prefix", `echo ":$TITLE"`, false, nil},
		{"dynamic command name", `echo "::${{ inputs.level }}::$TITLE"`, false, nil},
		{"escaped line break", `echo -e "::warning::\n$TITLE"`, false, nil},
		{"octal line break", `echo -e "::warning::\0012$TITLE"`, false, nil},
		{"hexadecimal line break", `echo -e "::warning::\x0a$TITLE"`, false, nil},
		{"line break removed", `echo "::warning::${TITLE//[$'\r\n']/ }"`, false, nil},
		{"space class removed", `echo "::warning::${TITLE//[[:space:]]/ }"`, false, nil},
		{"control range removed", `echo "::warning::${TITLE//[$'\x01'-$'\x1f']/}"`, false, nil},
		{"each line break removed", "TITLE=\"${TITLE//'%'/'%25'}\"\nTITLE=\"${TITLE//$'\\r'/'%0D'}\"\nTITLE=\"${TITLE//$'\\n'/'%0A'}\"\necho \"::warning::${TITLE}\"", false, nil},
		{"shell quoting", `echo "::warning::${TITLE@Q}"`, false, nil},
		{"length", `echo "::warning::${#TITLE}"`, false, nil},
		{"indirection", `echo "::warning::${!TITLE}"`, false, nil},
		{"alternate value", `echo "::warning::${TITLE:+set}"`, false, nil},
		{"assignment in both branches", "if test -n x; then TITLE=x; else TITLE=y; fi\necho \"::notice::$TITLE\"", false, nil},
		{"declared value", "declare TITLE=x\necho \"::notice::$TITLE\"", false, nil},
		{"array assignment", "TITLE=(x)\necho \"::notice::$TITLE\"", false, nil},
		{"read into variable", "read -r TITLE\necho \"::warning::$TITLE\"", false, nil},
		{"unset variable", "unset TITLE\necho \"::warning::$TITLE\"", false, nil},
		{"printf into variable", "printf -v TITLE '%s' x\necho \"::warning::$TITLE\"", false, nil},
		{"loop variable", "for TITLE in a b; do echo \"::warning::$TITLE\"; done", false, nil},
		{"read loop", "while read -r line; do echo \"::notice::$line\"; done", false, nil},
		{"encoding command", `echo "::warning::$(encode "$TITLE")"`, false, nil},
		{"captured", `message=$(echo "::warning::$TITLE")`, false, nil},
		{"piped to transforming command", `echo "::warning::$TITLE" | sed 's/x/y/'`, false, nil},
		{"tee output discarded", `echo "::warning::$TITLE" | tee log > /dev/null`, false, nil},
		{"cat of a file", `echo "::warning::$TITLE" | cat file`, false, nil},
		{"file", `echo "::warning::$TITLE" >> "$GITHUB_OUTPUT"`, false, nil},
		{"overwrite file", `echo "::warning::$TITLE" > log`, false, nil},
		{"all streams to file", `echo "::warning::$TITLE" &> log`, false, nil},
		{"stdout to other descriptor", `echo "::warning::$TITLE" 1>&3`, false, nil},
		{"stderr joins stdout before stdout moves", `echo "::warning::$TITLE" 2>&1 >/dev/null`, false, nil},
		{"stdout closed", `echo "::warning::$TITLE" >&-`, false, nil},
		{"quoted value", `echo "::notice::${TITLE@Q}"`, false, nil},
		{"attributes of a value", `echo -e "::notice::${TITLE@a}"`, false, nil},
		{"block with discarded stdout", `{ echo "::notice::$TITLE"; } >/dev/null`, false, nil},
		{"stderr inside a block with discarded stderr", `{ echo "::notice::$TITLE" >&2; } 2>/dev/null`, false, nil},
		{"cat that numbers lines", `echo "::notice::$TITLE" | cat -n`, false, nil},
		{"cat that numbers nonblank lines", `echo "::notice::$TITLE" | cat -b`, false, nil},
		{"cat that numbers lines with a long option", `echo "::notice::$TITLE" | cat --number`, false, nil},
		{"array replaced by literals", "messages=(\"$TITLE\")\nmessages=(safe)\necho \"::notice::${messages[0]}\"", false, nil},
		{"exhaustive case replaces the value", "case \"$RUNNER_OS\" in Linux) TITLE=linux ;; *) TITLE=other ;; esac\necho \"::notice::$TITLE\"", false, nil},
		{"printf quoting into a variable", "printf -v COPY '%q' \"$TITLE\"\necho \"::notice::$COPY\"", false, nil},
		{"printf number into a variable", "printf -v COPY '%d' \"$TITLE\"\necho \"::notice::$COPY\"", false, nil},
		{"printf format without conversions", "printf -v COPY safe \"$TITLE\"\necho \"::notice::$COPY\"", false, nil},
		{"serialized deserialized expression", `echo "::notice::${{ toJSON(fromJSON(toJSON(github.event.issue.title))) }}"`, false, nil},
		{"global assignment inside a function", "f() { TITLE=x; }\nf\necho \"::notice::$TITLE\"", false, nil},
		{"local variable restored to its literal", "f() { local COPY; COPY=\"$TITLE\"; }\nCOPY=safe\nf\necho \"::notice::$COPY\"", false, nil},
		{"local declaration without a value", "f() { local TITLE; echo \"::notice::$TITLE\"; }\nf", false, nil},
		{"assignment before a function call ends with the call", "notice() { :; }\nCOPY=\"$TITLE\" notice\necho \"::notice::$COPY\"", false, nil},
		{"read from a literal here-string", "read -r COPY <<< safe\necho \"::notice::$COPY\"", false, nil},
		{"forwarded positional parameters keep their positions", "notice() { echo \"::notice::$1\"; }\nset -- safe \"$TITLE\"\nnotice \"$@\"", false, nil},
		{"sanitizer without an early return", "sanitize() { TITLE=safe; return; }\nsanitize\necho \"::notice::$TITLE\"", false, nil},
		{"stop token from openssl", "token=$(openssl rand -hex 16)\necho \"::stop-commands::$token\"\necho \"::notice::$TITLE\"", false, nil},
		{"stop token from urandom", "token=$(head -c 16 /dev/urandom | base64)\necho \"::stop-commands::$token\"\necho \"::notice::$TITLE\"", false, nil},
		{"stop token kept by unrelated printf", "token=$(uuidgen)\necho \"::stop-commands::$token\"\nprintf 'x\\n'\necho \"::notice::$TITLE\"", false, nil},
		{"stdout line between stdout writes", "echo -n \"::notice::\"\necho status\necho \"$TITLE\"", false, nil},
		{"prefix and value on different branches", "if [ -n x ]; then echo -n \"::notice::\"; else echo -n \"plain \"; COPY=\"$TITLE\"; fi\necho \"$COPY\"", false, nil},
		{"unpredictable stop token", "token=\"$(uuidgen)\"\necho \"::stop-commands::${token}\"\necho \"::notice::$TITLE\"\necho \"::${token}::\"", false, nil},
		{"stop token reused", "token=$(uuidgen)\necho \"::stop-commands::$token\"\necho \"::notice::$TITLE\"\necho \"::other::\"\necho \"::notice::$BODY\"", false, nil},
		{"block output discarded", `{ echo "::warning::$TITLE"; } > /dev/null`, false, nil},
		{"discarded prefix", "echo -n \"::notice::\" > /dev/null\necho \"$TITLE\"", false, nil},
		{"other command between writes", "echo -n \"::notice::\"\ndate\necho \"$TITLE\"", false, nil},
		{"printf", `printf '::warning::%s\n' "$TITLE"`, false, nil},
		{"echo without arguments", `echo`, false, nil},
		{"shell syntax error", `echo "::warning::$TITLE`, false, nil},
		{"expression syntax error", `echo "::warning::${{ github.event. }}"`, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			variant := shellsyntax.LangBash
			if tc.posix {
				variant = shellsyntax.LangPOSIX
			}
			var got []string
			for _, value := range unencodedWorkflowCommandValues(tc.script, variant, false, untrusted) {
				got = append(got, value.command+" "+tc.script[value.first:value.last])
				if value.source == "" {
					t.Fatalf("value without source: %+v", value)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestWorkflowCommandShellTextDecoding(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, got, want string
	}{
		{name: "ansi-c escapes", got: ansiCQuotedText(`n\nr\rt\tv\vf\fa\ab\be\eE\Ex\x41o\101q\q\`), want: "n\nr\rt\tv\vf\fa\ab\be\x1bE\x1bxAoAqq\\"},
		{name: "unquoted text", got: unquotedShellText("a\\ b\\\nc\\"), want: "a bc\\"},
		{name: "double-quoted text", got: doubleQuotedShellText("\\\"\\$\\`\\\\\\\n\\t\\"), want: "\"$`\\\\t\\"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, tc.got, tc.want)
		}
	}
	for _, tc := range []struct {
		text                 string
		hexadecimal, unicode bool
		want                 string
		stopped              bool
	}{
		{`n\nr\rt\tv\vf\f\\`, true, true, "n\nr\rt\tv\vf\f\\", false},
		{`o\0101z\0x`, true, true, "oAz\x00x", false},
		{`h\x41\xg\x`, true, true, "hA\\xg\\x", false},
		{`h\x41`, false, false, "h\\x41", false},
		{`q\q\`, true, true, "q\\q\\", false},
		{`a\cb`, true, true, "a", true},
		{`\` + `u003a\` + `U0000003Ab`, true, true, "::b", false},
		{`\` + `u00e9\ug`, true, true, "\xc3\xa9\\ug", false},
		{`\` + `u003a`, false, false, `\` + `u003a`, false},
	} {
		got, stopped := echoEscapes(tc.text, tc.hexadecimal, tc.unicode)
		if got != tc.want || stopped != tc.stopped {
			t.Errorf("echoEscapes(%q, %v, %v) = %q, %v, want %q, %v", tc.text, tc.hexadecimal, tc.unicode, got, stopped, tc.want, tc.stopped)
		}
	}
}

func TestWorkflowCommandOutputLineJoin(t *testing.T) {
	t.Parallel()
	known := outputLine{state: commandLineKnown, command: "notice"}
	pending := outputLine{prefix: ":"}
	for _, tc := range []struct {
		left, right, want outputLine
	}{
		{pending, pending, pending},
		{known, pending, known},
		{pending, known, known},
		{pending, outputLine{}, outputLine{state: commandLineOther}},
	} {
		if got := tc.left.join(tc.right); got != tc.want {
			t.Errorf("%+v.join(%+v) = %+v, want %+v", tc.left, tc.right, got, tc.want)
		}
	}
}

func TestWorkflowCommandPatternCharacters(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		pattern, want string
	}{
		{`$'\n'`, "\n"},
		{`'%'`, "%"},
		{`x`, "x"},
		{`\*`, "*"},
		{`"\""`, `"`},
		{`[$'\r\n']`, "\n\r"},
		{`[[:space:]]`, "\n\r"},
		{`[[:cntrl:]]`, "\n\r"},
		{`[[:punct:]]`, `\`},
		{`[[:alpha:]]`, ""},
		{`[$'\r\n'][$'\r\n']`, ""},
		{`[[:space:]]x`, ""},
		{`[]x]`, "]x"},
		{`[a-c]`, "abc"},
		{`[\\]`, `\`},
		{`*`, ""},
		{`??`, ""},
		{`[!x]`, ""},
		{`[^x]`, ""},
		{`"$X"`, ""},
		{`$X`, ""},
	} {
		file, err := shellsyntax.NewParser().Parse(strings.NewReader(`: "${V//`+tc.pattern+`/}"`), "")
		if err != nil {
			t.Fatalf("%s: %v", tc.pattern, err)
		}
		var expansion *shellsyntax.ParamExp
		shellsyntax.Walk(file, func(node shellsyntax.Node) bool {
			if found, ok := node.(*shellsyntax.ParamExp); ok && expansion == nil {
				expansion = found
			}
			return true
		})
		var got []byte
		for character := range patternCharacters(expansion.Repl.Orig) {
			got = append(got, character)
		}
		slices.Sort(got)
		want := []byte(tc.want)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("pattern %s: got %q, want %q", tc.pattern, got, want)
		}
	}
}

func TestUnencodedWorkflowCommandValuesOfNestedFunctionCalls(t *testing.T) {
	t.Parallel()
	var script strings.Builder
	script.WriteString("f0() { echo \"::notice::$TITLE\"; }\n")
	for level := 1; level <= 30; level++ {
		fmt.Fprintf(&script, "f%d() { f%d; f%d; }\n", level, level-1, level-1)
	}
	done := make(chan []workflowCommandValue, 1)
	go func() {
		done <- unencodedWorkflowCommandValues(script.String(), shellsyntax.LangBash, false, func(name string) lineBreakTaint {
			if name == "TITLE" {
				return untrustedTaint("${{ github.event.issue.title }}")
			}
			return lineBreakTaint{}
		})
	}()
	select {
	case values := <-done:
		if len(values) != 1 {
			t.Fatalf("got %d values, want 1", len(values))
		}
	case <-time.After(30 * time.Second):
		t.Fatal("analysis of 30 nested function definitions did not finish within 30 seconds")
	}
}

func TestWorkflowCommandShellLineXPGEcho(t *testing.T) {
	t.Parallel()
	for shell, want := range map[string]bool{
		"bash":                                                 false,
		"bash -O xpg_echo {0}":                                 true,
		"bash --noprofile -O xpg_echo -e {0}":                  true,
		"bash -O xpg_echo +O xpg_echo {0}":                     false,
		"bash +O xpg_echo -O xpg_echo {0}":                     true,
		"bash -O extglob {0}":                                  false,
		"bash {0} -O xpg_echo":                                 false,
		"bash -- -O xpg_echo":                                  false,
		"bash --rcfile -O -O xpg_echo {0}":                     true,
		"bash -O":                                              false,
		"/usr/bin/bash -e -O xpg_echo -o pipefail {0}":         true,
		"bash --noprofile --norc -eo pipefail -O xpg_echo {0}": true,
		"bash -eO xpg_echo {0}":                                true,
		"bash -oO pipefail xpg_echo {0}":                       true,
		"bash --noprofile --norc -eo pipefail {0} -O xpg_echo": false,
	} {
		if got := shellLineXPGEcho(shell); got != want {
			t.Errorf("shellLineXPGEcho(%q) = %v, want %v", shell, got, want)
		}
	}
}
