package suspicious_test

import (
	"slices"
	"strconv"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking/rules/reporting"
	"actionlint.kjanat.dev/v2/internal/checking/rules/suspicious"
	"actionlint.kjanat.dev/v2/internal/model/runners"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"
)

func TestConcurrentWorkspaceCheckout(t *testing.T) {
	t.Parallel()
	const checkout = "actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1"
	for _, tc := range []struct {
		name, steps string
		lines       []int
	}{
		{"parallel group with a path checkout", `
      - parallel:
          - uses: ` + checkout + `
          - uses: ` + checkout + `
            with: { repository: octo-org/wiki, path: wiki }`, []int{8}},
		{"clean false on both checkouts", `
      - parallel:
          - uses: ` + checkout + `
            with: { clean: false }
          - uses: ` + checkout + `
            with: { clean: false, repository: octo-org/wiki, path: wiki }`, []int{8}},
		{"two workspace checkouts in one group", `
      - parallel:
          - uses: actions/checkout@v6
          - uses: ACTIONS/CHECKOUT@v6
            with: { repository: octo-org/other }`, []int{8, 9}},
		{"dot paths own the workspace", `
      - parallel:
          - uses: actions/checkout@v6
            with: { path: ./ }
          - uses: actions/checkout@v6
            with: { path: "" }
          - uses: actions/checkout@v6
            with: { path: "sub/.." }`, []int{8, 10, 12}},
		{"unknown path writes into the workspace", `
      - parallel:
          - uses: actions/checkout@v6
          - uses: actions/checkout@v6
            with: { path: "${{ inputs.dir }}" }`, []int{8}},
		{"same pair in sequence", `
      - uses: ` + checkout + `
      - uses: ` + checkout + `
        with: { repository: octo-org/wiki, path: wiki }`, nil},
		{"two path checkouts in one group", `
      - parallel:
          - uses: actions/checkout@v6
            with: { path: app }
          - uses: actions/checkout@v6
            with: { repository: octo-org/wiki, path: wiki }`, nil},
		{"unknown path in one group", `
      - parallel:
          - uses: actions/checkout@v6
            with: { path: "${{ inputs.dir }}" }
          - uses: actions/checkout@v6
            with: { repository: octo-org/wiki, path: wiki }`, nil},
		{"unknown inputs in one group", `
      - parallel:
          - uses: actions/checkout@v6
            with: ${{ fromJSON(inputs.checkout) }}
          - uses: actions/checkout@v6
            with: { repository: octo-org/wiki, path: wiki }`, nil},
		{"workspace checkout beside other steps", `
      - parallel:
          - uses: actions/checkout@v6
          - uses: actions/setup-go@v6
          - uses: actions/checkout
          - uses: docker://alpine:3
          - uses: ${{ inputs.action }}
          - run: echo ok > "$RUNNER_TEMP/out"`, nil},
		{"background workspace checkout before a checkout", `
      - id: repository
        uses: actions/checkout@v6
        background: true
      - uses: actions/checkout@v6
        with: { repository: octo-org/wiki, path: wiki }`, []int{8}},
		{"background checkout without ID", `
      - uses: actions/checkout@v6
        background: true
      - uses: actions/checkout@v6
        with: { repository: octo-org/wiki, path: wiki }`, []int{7}},
		{"background path checkout before a workspace checkout", `
      - id: wiki
        uses: actions/checkout@v6
        with: { repository: octo-org/wiki, path: wiki }
        background: true
      - uses: actions/checkout@v6`, []int{11}},
		{"background checkout before a parallel group", `
      - id: wiki
        uses: actions/checkout@v6
        with: { repository: octo-org/wiki, path: wiki }
        background: true
      - parallel:
          - uses: actions/checkout@v6
          - run: echo ok`, []int{12}},
		{"wait for another step", `
      - id: repository
        uses: actions/checkout@v6
        background: true
      - id: server
        run: echo ok
        background: true
      - wait: server
      - uses: actions/checkout@v6
        with: { repository: octo-org/wiki, path: wiki }`, []int{8}},
		{"wait for the checkout", `
      - id: repository
        uses: actions/checkout@v6
        background: true
      - wait: REPOSITORY
      - uses: actions/checkout@v6
        with: { repository: octo-org/wiki, path: wiki }`, nil},
		{"wait-all after the checkout", `
      - uses: actions/checkout@v6
        background: true
      - wait-all: true
      - uses: actions/checkout@v6
        with: { repository: octo-org/wiki, path: wiki }`, nil},
		{"cancel the checkout", `
      - id: repository
        uses: actions/checkout@v6
        background: true
      - cancel: repository
      - uses: actions/checkout@v6
        with: { repository: octo-org/wiki, path: wiki }`, nil},
		{"wait with an unknown name", `
      - id: repository
        uses: actions/checkout@v6
        background: true
      - wait: ${{ inputs.step }}
      - uses: actions/checkout@v6
        with: { repository: octo-org/wiki, path: wiki }`, nil},
		{"background checkout before a run step", `
      - uses: actions/checkout@v6
        background: true
      - run: echo ok > "$RUNNER_TEMP/out"`, nil},
		{"expression background", `
      - id: repository
        uses: actions/checkout@v6
        background: ${{ inputs.background }}
      - uses: actions/checkout@v6
        with: { repository: octo-org/wiki, path: wiki }`, nil},
		{"expression ID", `
      - id: ${{ inputs.id }}
        uses: actions/checkout@v6
        background: true
      - uses: actions/checkout@v6
        with: { repository: octo-org/wiki, path: wiki }`, nil},
		{"github.workspace paths own the workspace", `
      - parallel:
          - uses: actions/checkout@v6
            with: { path: "${{ github.workspace }}" }
          - uses: actions/checkout@v6
            with: { path: "${{ GITHUB.WORKSPACE }}/" }
          - uses: actions/checkout@v6
            with: { path: "${{github.workspace}}/." }`, []int{8, 10, 12}},
		{"github.workspace subdirectory", `
      - parallel:
          - uses: actions/checkout@v6
            with: { path: "${{ github.workspace }}/app" }
          - uses: actions/checkout@v6
            with: { repository: octo-org/wiki, path: wiki }`, nil},
		{"literal GITHUB_WORKSPACE variable", `
      - parallel:
          - uses: actions/checkout@v6
            with: { path: $GITHUB_WORKSPACE }
          - uses: actions/checkout@v6
            with: { repository: octo-org/wiki, path: wiki }`, nil},
		{"constant false checkout in a group", `
      - parallel:
          - uses: actions/checkout@v6
            if: false
          - uses: actions/checkout@v6
            with: { repository: octo-org/wiki, path: wiki }`, nil},
		{"constant false path checkout in a group", `
      - parallel:
          - uses: actions/checkout@v6
          - uses: actions/checkout@v6
            if: ${{ false }}
            with: { repository: octo-org/wiki, path: wiki }`, nil},
		{"constant false background checkout", `
      - uses: actions/checkout@v6
        if: false
        background: true
      - uses: actions/checkout@v6
        with: { repository: octo-org/wiki, path: wiki }`, nil},
		{"dynamic condition", `
      - parallel:
          - uses: actions/checkout@v6
            if: github.event_name == 'push'
          - uses: actions/checkout@v6
            with: { repository: octo-org/wiki, path: wiki }`, []int{8}},
		{"background checkout before a run step writing the workspace", `
      - uses: actions/checkout@v6
        id: repository
        background: true
      - run: echo hi > file.txt`, []int{7}},
		{"run step writing the workspace in one group", `
      - parallel:
          - uses: actions/checkout@v6
          - run: |
              mkdir -p out
              date >> out/log.txt 2>&1`, []int{8}},
		{"background run step before a workspace checkout", `
      - id: build
        run: make &> build.log
        background: true
      - uses: actions/checkout@v6`, []int{10}},
		{"sh run step in a workspace subdirectory", `
      - parallel:
          - uses: actions/checkout@v6
          - run: echo hi >| out.txt
            shell: sh
            working-directory: sub`, []int{8}},
		{"run steps that write elsewhere", `
      - parallel:
          - uses: actions/checkout@v6
          - run: echo hi > /tmp/out.txt
          - run: echo hi > ../out.txt
          - run: echo hi > "$RUNNER_TEMP/out.txt"
          - run: echo hi > ~/out.txt
          - run: echo hi 2>&1 > /dev/null
          - run: cat < input.txt
          - run: echo hi > out.txt
            working-directory: /tmp
          - run: echo hi > out.txt
            working-directory: ${{ runner.temp }}
          - run: echo hi > ../out.txt
            working-directory: sub/..`, nil},
		{"run steps whose directory changes", `
      - parallel:
          - uses: actions/checkout@v6
          - run: cd /tmp && echo hi > out.txt
          - run: |
              pushd /tmp
              echo hi > out.txt
          - run: $COMMAND && echo hi > out.txt`, nil},
		{"run steps in other shells", `
      - parallel:
          - uses: actions/checkout@v6
          - run: echo hi > out.txt
            shell: pwsh
          - run: open('out.txt', 'w')
            shell: python
          - run: echo hi > out.txt
            shell: ${{ inputs.shell }}`, nil},
		{"run steps with unknown scripts", `
      - parallel:
          - uses: actions/checkout@v6
          - run: echo hi > ${{ inputs.file }}
          - run: echo hi > out.txt ${{ inputs.rest }}
          - run: echo hi > "out.txt`, nil},
		{"run steps writing below GITHUB_WORKSPACE", `
      - parallel:
          - uses: actions/checkout@v6
          - run: cd /tmp && echo hi > "$GITHUB_WORKSPACE/out.txt"
            working-directory: /tmp`, []int{8}},
		{"braced GITHUB_WORKSPACE redirect", `
      - parallel:
          - uses: actions/checkout@v6
          - run: echo hi >> ${GITHUB_WORKSPACE}/logs/out.txt`, []int{8}},
		{"quoted GITHUB_WORKSPACE variable with a literal suffix", `
      - parallel:
          - uses: actions/checkout@v6
          - run: echo hi > "$GITHUB_WORKSPACE"/out.txt`, []int{8}},
		{"quoted GITHUB_WORKSPACE variable with a quoted suffix", `
      - parallel:
          - uses: actions/checkout@v6
          - run: echo hi > "${GITHUB_WORKSPACE}""/logs/out.txt"`, []int{8}},
		{"quoted GITHUB_WORKSPACE variable outside the workspace", `
      - parallel:
          - uses: actions/checkout@v6
          - run: echo hi > "$GITHUB_WORKSPACE"/../out.txt
          - run: echo hi > "$GITHUB_WORKSPACE"
          - run: echo hi > "$GITHUB_WORKSPACE""$NAME"`, nil},
		{"GITHUB_WORKSPACE redirects outside the workspace", `
      - parallel:
          - uses: actions/checkout@v6
          - run: echo hi > "$GITHUB_WORKSPACE"
          - run: echo hi > "$GITHUB_WORKSPACE/"
          - run: echo hi > "$GITHUB_WORKSPACE/../out.txt"
          - run: echo hi > "${GITHUB_WORKSPACE}out.txt"
          - run: echo hi > "${GITHUB_WORKSPACE:-/tmp}/out.txt"
          - run: echo hi > "${#GITHUB_WORKSPACE}/out.txt"
          - run: echo hi > "$GITHUB_WORKSPACE/$NAME"
          - run: echo hi > "$HOME/out.txt"`, nil},
		{"reassigned GITHUB_WORKSPACE", `
      - parallel:
          - uses: actions/checkout@v6
          - run: |
              GITHUB_WORKSPACE=/tmp
              echo hi > "$GITHUB_WORKSPACE/out.txt"
          - run: |
              export GITHUB_WORKSPACE=/tmp
              echo hi > "$GITHUB_WORKSPACE/out.txt"`, nil},
		{"redirect in an uncalled function", `
      - parallel:
          - uses: actions/checkout@v6
          - run: 'write_log() { echo hi > out.txt; }; echo done'`, nil},
		{"redirect in a called function", `
      - parallel:
          - uses: actions/checkout@v6
          - run: 'write_log() { echo hi > out.txt; }; write_log'`, []int{8}},
		{"directory change in an uncalled function", `
      - parallel:
          - uses: actions/checkout@v6
          - run: 'leave() { cd /tmp; }; echo hi > out.txt'`, []int{8}},
		{"directory change in a called function", `
      - parallel:
          - uses: actions/checkout@v6
          - run: 'leave() { cd /tmp; }; leave; echo hi > out.txt'`, nil},
		{"Bash redirect of both streams with >&", `
      - parallel:
          - uses: actions/checkout@v6
          - run: make >& build.log`, []int{8}},
		{"descriptor duplication with >&", `
      - parallel:
          - uses: actions/checkout@v6
          - run: echo hi >&2
          - run: echo hi 2>&1
          - run: echo hi >&-
          - run: echo hi >&1-
          - run: echo hi 2>& build.log
          - run: make >& build.log
            shell: sh`, nil},
		{"prefix assignment of GITHUB_WORKSPACE", `
      - parallel:
          - uses: actions/checkout@v6
          - run: GITHUB_WORKSPACE=/tmp true > "$GITHUB_WORKSPACE/out.txt"`, []int{8}},
		{"persistent changes of GITHUB_WORKSPACE", `
      - parallel:
          - uses: actions/checkout@v6
          - run: declare GITHUB_WORKSPACE=/tmp; echo hi > "$GITHUB_WORKSPACE/out.txt"
          - run: readonly GITHUB_WORKSPACE=/tmp; echo hi > "$GITHUB_WORKSPACE/out.txt"
          - run: read -r GITHUB_WORKSPACE; echo hi > "$GITHUB_WORKSPACE/out.txt"
          - run: unset GITHUB_WORKSPACE; echo hi > "$GITHUB_WORKSPACE/out.txt"
          - run: for GITHUB_WORKSPACE in /tmp; do echo hi > "$GITHUB_WORKSPACE/out.txt"; done
          - run: 'f() { local GITHUB_WORKSPACE=/tmp; echo hi > "$GITHUB_WORKSPACE/out.txt"; }; f'`, nil},
		{"read-write open", `
      - parallel:
          - uses: actions/checkout@v6
          - run: exec 3<> out.txt`, []int{8}},
		{"computed command path", `
      - parallel:
          - uses: actions/checkout@v6
          - run: '"$RUNNER_TEMP/tool" > report.txt'`, []int{8}},
		{"computed command name with its own redirect", `
      - parallel:
          - uses: actions/checkout@v6
          - run: '"$TOOL" > report.txt'`, []int{8}},
		{"computed command name before a redirect", `
      - parallel:
          - uses: actions/checkout@v6
          - run: '"$TOOL"; echo hi > report.txt'`, nil},
		{"write before a GITHUB_WORKSPACE assignment", `
      - parallel:
          - uses: actions/checkout@v6
          - run: echo hi > "$GITHUB_WORKSPACE/out.txt"; GITHUB_WORKSPACE=/tmp`, []int{8}},
		{"write before unset", `
      - parallel:
          - uses: actions/checkout@v6
          - run: echo hi > "$GITHUB_WORKSPACE/out.txt"; unset GITHUB_WORKSPACE`, []int{8}},
		{"write before cd", `
      - parallel:
          - uses: actions/checkout@v6
          - run: echo hi > out.txt; cd /tmp`, []int{8}},
		{"redirect of the cd itself", `
      - parallel:
          - uses: actions/checkout@v6
          - run: cd /tmp > out.txt`, []int{8}},
		{"assignment in a subshell", `
      - parallel:
          - uses: actions/checkout@v6
          - run: (GITHUB_WORKSPACE=/tmp); echo hi > "$GITHUB_WORKSPACE/out.txt"`, []int{8}},
		{"cd in a subshell", `
      - parallel:
          - uses: actions/checkout@v6
          - run: (cd /tmp); echo hi > out.txt`, []int{8}},
		{"cd in a command substitution", `
      - parallel:
          - uses: actions/checkout@v6
          - run: dir=$(cd /tmp && pwd); echo hi > out.txt`, []int{8}},
		{"cd early in a pipeline", `
      - parallel:
          - uses: actions/checkout@v6
          - run: cd /tmp | true; echo hi > out.txt`, []int{8}},
		{"cd in the background", `
      - parallel:
          - uses: actions/checkout@v6
          - run: cd /tmp & wait; echo hi > out.txt`, []int{8}},
		{"changes that reach later writes", `
      - parallel:
          - uses: actions/checkout@v6
          - run: '{ cd /tmp; }; echo hi > out.txt'
          - run: if true; then cd /tmp; fi; echo hi > out.txt
          - run: (cd /tmp; echo hi > out.txt)
          - run: export GITHUB_WORKSPACE=/tmp; echo hi > "$GITHUB_WORKSPACE/out.txt"
          - run: for GITHUB_WORKSPACE in /tmp; do :; done; echo hi > "$GITHUB_WORKSPACE/out.txt"`, nil},
		{"cd back into the workspace", `
      - parallel:
          - uses: actions/checkout@v6
          - run: cd "$GITHUB_WORKSPACE"; echo hi > out.txt
            working-directory: /tmp`, []int{8}},
		{"cd into a workspace subdirectory", `
      - parallel:
          - uses: actions/checkout@v6
          - run: cd "$GITHUB_WORKSPACE/sub"; echo hi > out.txt`, []int{8}},
		{"pushd and popd", `
      - parallel:
          - uses: actions/checkout@v6
          - run: pushd /tmp; popd; echo hi > out.txt`, []int{8}},
		{"cd and cd -", `
      - parallel:
          - uses: actions/checkout@v6
          - run: cd /tmp; cd -; echo hi > out.txt`, []int{8}},
		{"directory changes that leave the workspace or lose track", `
      - parallel:
          - uses: actions/checkout@v6
          - run: cd "$GITHUB_WORKSPACE/.."; echo hi > out.txt
          - run: cd "$GITHUB_WORKSPACE/sub"; echo hi > ../../out.txt
          - run: cd "$GITHUB_WORKSPACE"; cd ..; echo hi > out.txt
          - run: cd -; echo hi > out.txt
          - run: popd; echo hi > out.txt
          - run: pushd /tmp; echo hi > out.txt
          - run: pushd /tmp; pushd +1; popd; echo hi > out.txt
          - run: GITHUB_WORKSPACE=/tmp; cd "$GITHUB_WORKSPACE"; echo hi > out.txt
          - run: cd; echo hi > out.txt`, nil},
		{"cd .. from a workspace subdirectory", `
      - parallel:
          - uses: actions/checkout@v6
          - run: cd ..; echo hi > out.txt
            working-directory: sub`, []int{8}},
		{"cd into a dot-relative subdirectory", `
      - parallel:
          - uses: actions/checkout@v6
          - run: cd ./sub; echo hi > out.txt`, []int{8}},
		{"cd ../.. back to the workspace root", `
      - parallel:
          - uses: actions/checkout@v6
          - run: cd "$GITHUB_WORKSPACE/a/b"; cd ../..; echo hi > out.txt`, []int{8}},
		{"relative cd that CDPATH or the parent decides", `
      - parallel:
          - uses: actions/checkout@v6
          - run: cd sub; echo hi > out.txt
          - run: cd ../..; echo hi > out.txt
            working-directory: sub
          - run: cd /tmp; cd ./sub; echo hi > out.txt`, nil},
		{"prefix assignment on a function call", `
      - parallel:
          - uses: actions/checkout@v6
          - run: 'f() { echo hi > "$GITHUB_WORKSPACE/out.txt"; }; GITHUB_WORKSPACE=/tmp f'`, nil},
		{"prefix assignment ends with the function call", `
      - parallel:
          - uses: actions/checkout@v6
          - run: 'f() { :; }; GITHUB_WORKSPACE=/tmp f; echo hi > "$GITHUB_WORKSPACE/out.txt"'`, []int{8}},
		{"function called again in another directory", `
      - parallel:
          - uses: actions/checkout@v6
          - run: 'write_log() { echo hi > out.txt; }; (cd /tmp; write_log); write_log'`, []int{8}},
		{"recursive function", `
      - parallel:
          - uses: actions/checkout@v6
          - run: 'f() { f; }; f; echo hi > out.txt'`, nil},
		{"builtins that run code or change directory indirectly", `
      - parallel:
          - uses: actions/checkout@v6
          - run: eval 'cd /tmp'; echo hi > out.txt
          - run: source ./env.sh; echo hi > out.txt
          - run: . ./env.sh; echo hi > "$GITHUB_WORKSPACE/out.txt"
          - run: command cd /tmp; echo hi > out.txt
          - run: builtin cd /tmp; echo hi > out.txt
          - run: command -p cd /tmp; echo hi > out.txt`, nil},
		{"short-circuit commands that never run", `
      - parallel:
          - uses: actions/checkout@v6
          - run: true || echo hi > out.txt
          - run: false && echo hi > out.txt
          - run: '! true && echo hi > out.txt'
          - run: ': || echo hi > out.txt'`, nil},
		{"short-circuit command that runs", `
      - parallel:
          - uses: actions/checkout@v6
          - run: true && echo hi > out.txt`, []int{8}},
		{"short-circuit cd that may run", `
      - parallel:
          - uses: actions/checkout@v6
          - run: test -d sub || cd /tmp; echo hi > out.txt`, nil},
		{"cd at the end of a pipeline", `
      - parallel:
          - uses: actions/checkout@v6
          - run: true | cd /tmp; echo hi > out.txt`, []int{8}},
		{"cd at the end of a pipeline with lastpipe", `
      - parallel:
          - uses: actions/checkout@v6
          - run: shopt -s lastpipe; true | cd /tmp; echo hi > out.txt`, nil},
		{"cd in an if branch that never runs", `
      - parallel:
          - uses: actions/checkout@v6
          - run: if false; then cd /tmp; fi; echo hi > out.txt`, []int{8}},
		{"if branches that end in different directories", `
      - parallel:
          - uses: actions/checkout@v6
          - run: if test -n "$X"; then cd /tmp; else cd "$GITHUB_WORKSPACE"; fi; echo hi > out.txt
          - run: if test -n "$X"; then cd /tmp; elif test -n "$Y"; then :; fi; echo hi > out.txt
          - run: case "$X" in a) cd /tmp ;; esac; echo hi > out.txt
          - run: while test -n "$X"; do cd /tmp; done; echo hi > out.txt`, nil},
		{"write in a case branch", `
      - parallel:
          - uses: actions/checkout@v6
          - run: case "$X" in a) echo hi > out.txt ;; esac`, []int{8}},
		{"function redefined after the call", `
      - parallel:
          - uses: actions/checkout@v6
          - run: 'f() { echo hi > out.txt; }; f; f() { :; }'`, []int{8}},
		{"function called before its definition", `
      - parallel:
          - uses: actions/checkout@v6
          - run: 'f; f() { echo hi > out.txt; }'`, nil},
		{"command substitution in a here-document", `
      - parallel:
          - uses: actions/checkout@v6
          - run: |
              cat <<EOF
              $(echo hi > out.txt)
              EOF`, []int{8}},
		{"quoted here-document", `
      - parallel:
          - uses: actions/checkout@v6
          - run: |
              cat <<'EOF'
              $(echo hi > out.txt)
              EOF`, nil},
		{"local GITHUB_WORKSPACE ends with the function", `
      - parallel:
          - uses: actions/checkout@v6
          - run: 'f() { local GITHUB_WORKSPACE=/tmp; }; f; echo hi > "$GITHUB_WORKSPACE/out.txt"'`, []int{8}},
		{"global GITHUB_WORKSPACE from a function", `
      - parallel:
          - uses: actions/checkout@v6
          - run: 'f() { declare -g GITHUB_WORKSPACE=/tmp; }; f; echo hi > "$GITHUB_WORKSPACE/out.txt"'
          - run: 'f() { GITHUB_WORKSPACE=/tmp; }; f; echo hi > "$GITHUB_WORKSPACE/out.txt"'`, nil},
		{"function named cd", `
      - parallel:
          - uses: actions/checkout@v6
          - run: 'cd() { echo hi > out.txt; }; cd /tmp'`, []int{8}},
		{"function named cd that returns to the workspace", `
      - parallel:
          - uses: actions/checkout@v6
          - run: 'popd() { :; }; cd /tmp; popd; echo hi > out.txt'`, nil},
		{"ANSI-C escapes beyond the Unicode range", `
      - parallel:
          - uses: actions/checkout@v6
          - run: echo hi > $'\U00110000.txt'`, nil},
		{"ANSI-C octal escape above one byte", `
      - parallel:
          - uses: actions/checkout@v6
          - run: echo hi > $'\777.txt'`, []int{8}},
		{"bracket test before a write", `
      - parallel:
          - uses: actions/checkout@v6
          - run: '[ -d x ] || true; echo hi > out.txt'`, []int{8}},
		{"bracket test in an if condition", `
      - parallel:
          - uses: actions/checkout@v6
          - run: 'if [ -n "$X" ]; then :; fi; echo hi > out.txt'`, []int{8}},
		{"loops whose body never runs", `
      - parallel:
          - uses: actions/checkout@v6
          - run: while false; do cd /tmp; done; echo hi > out.txt`, []int{8}},
		{"until loop whose body never runs", `
      - parallel:
          - uses: actions/checkout@v6
          - run: until true; do cd /tmp; done; echo hi > out.txt`, []int{8}},
		{"writes after the shell exits", `
      - parallel:
          - uses: actions/checkout@v6
          - run: exit 0; echo hi > out.txt
          - run: if true; then exit 0; fi; echo hi > out.txt
          - run: return; echo hi > out.txt
          - run: exec make; echo hi > out.txt`, nil},
		{"write after a branch that may exit", `
      - parallel:
          - uses: actions/checkout@v6
          - run: test -d x || exit 1; echo hi > out.txt`, []int{8}},
		{"branch that exits drops out of the join", `
      - parallel:
          - uses: actions/checkout@v6
          - run: if test -n "$X"; then cd /tmp; exit 1; fi; echo hi > out.txt`, []int{8}},
		{"exit in a subshell", `
      - parallel:
          - uses: actions/checkout@v6
          - run: (exit 1); echo hi > out.txt`, []int{8}},
		{"return ends only the function", `
      - parallel:
          - uses: actions/checkout@v6
          - run: 'f() { return; }; f; echo hi > out.txt'`, []int{8}},
		{"return skips the rest of the function", `
      - parallel:
          - uses: actions/checkout@v6
          - run: 'f() { return; echo hi > out.txt; }; f'`, nil},
		{"constant false run step", `
      - parallel:
          - uses: actions/checkout@v6
          - run: echo hi > out.txt
            if: false`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := "on: push\npermissions: {}\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:" + tc.steps + "\n"
			var lines []int
			for _, finding := range concurrentWorkspaceCheckoutFindings(t, source, linuxBash) {
				lines = append(lines, finding.Start.Line)
			}
			slices.Sort(lines)
			if !slices.Equal(lines, tc.lines) {
				t.Fatalf("finding lines=%v, want %v", lines, tc.lines)
			}
		})
	}
}

var linuxBash = runners.JobKnowledge{Platform: runners.MacOrLinux, Shell: "bash"}

func concurrentWorkspaceCheckoutFindings(t *testing.T, source string, knowledge runners.JobKnowledge) []reporting.StepFinding {
	t.Helper()
	parsed, errs := parser.ParseWorkflow([]byte(source))
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	job, found := workflows.Bind("test", source, parsed, false, "").Workflow().Job("build")
	if !found {
		t.Fatal("fixture job is missing")
	}
	findings := suspicious.ConcurrentWorkspaceCheckout(job, knowledge)
	for _, finding := range findings {
		if finding.Rule != "concurrent-workspace-checkout" || finding.Severity != "warning" || !finding.Step.Present() {
			t.Fatalf("unexpected finding: %+v", finding)
		}
	}
	return findings
}

func TestConcurrentWorkspaceCheckoutRunnerPathSyntax(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, script, directory string
		platform                runners.Platform
		lines                   []int
	}{
		{"drive path on Windows", "echo hi > C:/Windows/Temp/build.log", "", runners.Windows, nil},
		{"drive path on an unknown platform", "echo hi > C:/Windows/Temp/build.log", "", runners.Any, nil},
		{"drive-like relative path on Linux", "echo hi > C:/Windows/Temp/build.log", "", runners.MacOrLinux, []int{8}},
		{"backslash separator on Windows", `echo hi > 'logs\build.log'`, "", runners.Windows, []int{8}},
		{"backslash parent on Windows", `echo hi > '..\build.log'`, "", runners.Windows, nil},
		{"backslash file name on Linux", `echo hi > 'logs\build.log'`, "", runners.MacOrLinux, []int{8}},
		{"backslash on an unknown platform", `echo hi > 'logs\build.log'`, "", runners.Any, nil},
		{"colon directory on Linux", "echo hi > out.txt", "a:b", runners.MacOrLinux, []int{8}},
		{"drive directory on Windows", "echo hi > out.txt", `D:\work`, runners.Windows, nil},
		{"rooted directory on Windows", "echo hi > out.txt", `\work`, runners.Windows, nil},
		{"escaped backslash in double quotes on Linux", `echo hi > "out\\file.txt"`, "", runners.MacOrLinux, []int{8}},
		{"kept backslash in double quotes on Linux", `echo hi > "out\file.txt"`, "", runners.MacOrLinux, []int{8}},
		{"escaped backslash unquoted on Windows", `echo hi > sub\\out.txt`, "", runners.Windows, []int{8}},
		{"escaped backslash parent on Windows", `echo hi > "..\\out.txt"`, "", runners.Windows, nil},
		{"escaped glob character on Linux", `echo hi > \*.log`, "", runners.MacOrLinux, []int{8}},
		{"glob character on Linux", `echo hi > *.log`, "", runners.MacOrLinux, nil},
		{"line continuation in a target", "echo hi > out\\\n.txt", "", runners.MacOrLinux, []int{8}},
		{"escaped backslash below GITHUB_WORKSPACE", `echo hi > "$GITHUB_WORKSPACE/out\\file.txt"`, "/tmp", runners.MacOrLinux, []int{8}},
		{"escaped backslash cd on Windows", `cd ".\\sub"; echo hi > out.txt`, "", runners.Windows, []int{8}},
		{"ANSI-C quoted target", `echo hi > $'out.txt'`, "", runners.MacOrLinux, []int{8}},
		{"ANSI-C hex and octal escapes", `echo hi > $'out\x2e\164xt'`, "", runners.MacOrLinux, []int{8}},
		{"ANSI-C Unicode escape", `echo hi > $'é.txt'`, "", runners.MacOrLinux, []int{8}},
		{"ANSI-C backslash on Windows", `echo hi > $'sub\\out.txt'`, "", runners.Windows, []int{8}},
		{"ANSI-C escaped parent", `echo hi > $'..\x2fout.txt'`, "", runners.MacOrLinux, nil},
		{"ANSI-C escaped root", `echo hi > $'\x2ftmp\x2fout.txt'`, "", runners.MacOrLinux, nil},
		{"ANSI-C NUL cuts the word", `echo hi > $'out\0.txt'`, "", runners.MacOrLinux, []int{8}},
		{"ANSI-C NUL after a literal prefix", `echo hi > out$'\0.txt'`, "", runners.MacOrLinux, []int{8}},
		{"ANSI-C NUL at the start", `echo hi > $'\0out.txt'`, "", runners.MacOrLinux, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := "on: push\npermissions: {}\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - parallel:\n          - uses: actions/checkout@v6\n          - run: " + strconv.Quote(tc.script) + "\n            shell: bash\n"
			if tc.directory != "" {
				source += "            working-directory: " + strconv.Quote(tc.directory) + "\n"
			}
			var lines []int
			for _, finding := range concurrentWorkspaceCheckoutFindings(t, source, runners.JobKnowledge{Platform: tc.platform}) {
				lines = append(lines, finding.Start.Line)
			}
			if !slices.Equal(lines, tc.lines) {
				t.Fatalf("finding lines=%v, want %v", lines, tc.lines)
			}
		})
	}
}

func TestConcurrentWorkspaceCheckoutRunStepDefaults(t *testing.T) {
	t.Parallel()
	const steps = "    steps:\n      - parallel:\n          - uses: actions/checkout@v6\n          - run: echo hi > out.txt\n"
	for _, tc := range []struct {
		name, workflow, job string
		knowledge           runners.JobKnowledge
		lines               []int
	}{
		{"runner bash", "", "", linuxBash, []int{8}},
		{"unknown runner shell", "", "", runners.JobKnowledge{}, nil},
		{"runner pwsh", "", "", runners.JobKnowledge{Platform: runners.Windows, Shell: "pwsh"}, nil},
		{"job bash default", "", "    defaults: { run: { shell: bash } }\n", runners.JobKnowledge{}, []int{9}},
		{"workflow sh default", "defaults: { run: { shell: sh } }\n", "", runners.JobKnowledge{}, []int{9}},
		{"job directory outside the workspace", "", "    defaults: { run: { working-directory: /tmp } }\n", linuxBash, nil},
		{"workflow directory in the workspace", "defaults: { run: { working-directory: app } }\n", "", linuxBash, []int{9}},
		{"job directory expression", "", "    defaults: { run: { working-directory: \"${{ inputs.dir }}\" } }\n", linuxBash, nil},
		{"job container shell", "", "    container: node:24\n", runners.JobKnowledge{}, []int{9}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := "on: push\npermissions: {}\n" + tc.workflow + "jobs:\n  build:\n    runs-on: ubuntu-latest\n" + tc.job + steps
			var lines []int
			for _, finding := range concurrentWorkspaceCheckoutFindings(t, source, tc.knowledge) {
				lines = append(lines, finding.Start.Line)
			}
			if !slices.Equal(lines, tc.lines) {
				t.Fatalf("finding lines=%v, want %v", lines, tc.lines)
			}
		})
	}
}

func TestConcurrentWorkspaceCheckoutMessage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, other, want string
		line, column      int
	}{
		{
			"checkout", "          - uses: actions/checkout@v6\n            with: { path: wiki }\n",
			`actions/checkout into the workspace root runs at the same time as the checkout at line 9. It deletes the contents of $GITHUB_WORKSPACE when the workspace holds no clone of the same repository, including that checkout's files`, 8, 19,
		},
		{
			"run step", "          - run: echo hi > out.txt\n",
			`actions/checkout into the workspace root runs at the same time as the run step at line 9. It deletes the contents of $GITHUB_WORKSPACE when the workspace holds no clone of the same repository, including that run step's files`, 8, 19,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := "on: push\npermissions: {}\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - parallel:\n          - uses: actions/checkout@v6\n" + tc.other
			findings := concurrentWorkspaceCheckoutFindings(t, source, linuxBash)
			if len(findings) != 1 || findings[0].Message != tc.want || findings[0].Start.Line != tc.line || findings[0].Start.Column != tc.column {
				t.Fatalf("findings=%+v", findings)
			}
		})
	}
}
