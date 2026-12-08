package expressions_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/input/configuration/ruleconfig"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
)

func TestScriptInterpolationWorkflowProofs(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, matrix, env, expression, want string
	}{
		{name: "unknown input", expression: "inputs.text", want: "script-interpolation"},
		{name: "secret", expression: "secrets.TOKEN", want: "script-injection"},
		{name: "boolean", expression: "inputs.flag"},
		{name: "boolean branches", expression: "inputs.flag && 'release' || 'debug'"},
		{name: "safe matrix", matrix: "target: [x86_64-linux, aarch64-linux]", expression: "matrix.target"},
		{name: "unsafe matrix alternative", matrix: `target: [safe, "bad'quote"]`, expression: "matrix.target", want: "script-interpolation"},
		{name: "unsafe include", matrix: "target: [safe]\n        include: [{target: \"bad'quote\"}]", expression: "matrix.target", want: "script-interpolation"},
		{name: "unknown include", matrix: "target: [safe]\n        include: ${{ fromJSON(inputs.text) }}", expression: "matrix.target", want: "script-interpolation"},
		{name: "known step env", env: "VALUE: safe", expression: "env.VALUE"},
		{name: "known step env through an index", env: "VALUE: safe", expression: "ENV['VALUE']"},
		{name: "step env with another spelling", env: "value: safe", expression: "env.VALUE", want: "script-interpolation"},
		{name: "unsafe step env", env: `VALUE: "bad'quote"`, expression: "env.VALUE", want: "script-interpolation"},
		{name: "unknown step env", env: "VALUE: ${{ inputs.text }}", expression: "env.VALUE", want: "script-interpolation"},
		{name: "known url", expression: "github.repositoryUrl"},
		{name: "unknown ref", expression: "github.ref_name", want: "script-interpolation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			content := "on: {workflow_dispatch: {inputs: {text: {type: string}, flag: {type: boolean}}}}\njobs:\n  test:\n    runs-on: ubuntu-latest\n"
			if tc.matrix != "" {
				content += "    strategy:\n      matrix:\n        " + tc.matrix + "\n"
			}
			content += "    steps:\n      - run: |\n          printf '%s\\n' '${{ " + tc.expression + " }}'\n"
			if tc.env != "" {
				content += "        env:\n          " + tc.env + "\n"
			}
			content += "permissions: {}\n"
			cfg, err := checking.ConfigurationRules().ParseConfig([]byte("tools: {shellcheck: false, ruff: false}"))
			if err != nil {
				t.Fatal(err)
			}
			result, err := checking.Analyze(t.Context(), checking.Options{}, []workspace.InputFile{{Path: "workflow.yml", Content: []byte(content), Config: cfg}})
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if len(result.Diagnostics) != 0 {
					t.Fatal(result.Diagnostics)
				}
			} else if len(result.Diagnostics) != 1 || result.Diagnostics[0].Rule != tc.want || !strings.Contains(result.Diagnostics[0].Message, "environment variable") {
				t.Fatalf("want one %s; got %v", tc.want, result.Diagnostics)
			}
		})
	}
}

func TestScriptInterpolationAllowedExpressionsMatchWholeExpression(t *testing.T) {
	t.Parallel()
	const configured = "tools: {shellcheck: false, ruff: false}\nlint: {rules: {correctness: {script-interpolation: {level: error, options: {allow-expressions: [github.repository, github.sha, github.event]}}}}}"
	for _, tc := range []struct {
		name, config, expression string
		wantFinding              bool
	}{
		{name: "listed path", config: configured, expression: "github.sha"},
		{name: "second listed path", config: configured, expression: "github.repository"},
		{name: "listed path in other case", config: configured, expression: "GitHub.SHA"},
		{name: "listed path through literal index", config: configured, expression: "github['sha']"},
		{name: "parenthesized listed path", config: configured, expression: "(github.sha)"},
		{name: "unconfigured listed path", config: "tools: {shellcheck: false, ruff: false}", expression: "github.sha", wantFinding: true},
		{name: "sibling with listed prefix", config: configured, expression: "github.repository_owner", wantFinding: true},
		{name: "child of listed path", config: configured, expression: "github.event.after", wantFinding: true},
		{name: "unlisted path", config: configured, expression: "github.ref_name", wantFinding: true},
		{name: "function call around listed path", config: configured, expression: "format('{0}', github.sha)", wantFinding: true},
		{name: "listed path or unlisted path", config: configured, expression: "github.sha || github.ref_name", wantFinding: true},
		{name: "listed paths combined", config: configured, expression: "github.sha || github.repository", wantFinding: true},
		{name: "dynamic index into listed context", config: configured, expression: "github[github.ref_name]", wantFinding: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := checking.ConfigurationRules().ParseConfig([]byte(tc.config))
			if err != nil {
				t.Fatal(err)
			}
			content := "on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - shell: node {0}\n        run: console.log('${{ " + tc.expression + " }}')\n"
			result, err := checking.Analyze(t.Context(), checking.Options{}, []workspace.InputFile{{Path: "workflow.yml", Content: []byte(content), Config: cfg}})
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, diagnostic := range result.Diagnostics {
				if diagnostic.Rule != "script-interpolation" {
					t.Fatalf("unexpected diagnostic: %+v", diagnostic)
				}
				found = true
			}
			if found != tc.wantFinding {
				t.Fatalf("script-interpolation=%t, want %t: %+v", found, tc.wantFinding, result.Diagnostics)
			}
		})
	}
}

func TestScriptInterpolationAllowedExpressionsKeepCompositeScriptChecked(t *testing.T) {
	t.Parallel()
	const action = `name: release assets
description: test
inputs:
  tag:
    description: release tag
runs:
  using: composite
  steps:
    - shell: deno run {0}
      run: |
        import { upload } from 'https://raw.githubusercontent.com/${{ github.repository }}/${{ github.sha }}/.github/actions/lib.ts';
        await upload('${{ inputs.tag }}');
`
	for _, tc := range []struct {
		name, config string
		want         []string
	}{
		{name: "without allowed expressions", config: "tools: {shellcheck: false, ruff: false}", want: []string{"11:71", "11:96", "12:27"}},
		{name: "with allowed expressions", config: "tools: {shellcheck: false, ruff: false}\nlint: {rules: {correctness: {script-interpolation: {level: error, options: {allow-expressions: [github.repository, github.sha]}}}}}", want: []string{"12:27"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := checking.ConfigurationRules().ParseConfig([]byte(tc.config))
			if err != nil {
				t.Fatal(err)
			}
			result, err := checking.Analyze(t.Context(), checking.Options{}, []workspace.InputFile{{Path: "action.yml", Content: []byte(action), Config: cfg}})
			if err != nil {
				t.Fatal(err)
			}
			got := []string{}
			for _, diagnostic := range result.Diagnostics {
				if diagnostic.Rule != "script-interpolation" {
					t.Fatalf("unexpected diagnostic: %+v", diagnostic)
				}
				got = append(got, fmt.Sprintf("%d:%d", diagnostic.Start.Line, diagnostic.Start.Column))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("script-interpolation at %q, want %q", got, tc.want)
			}
		})
	}
}

func TestScriptInterpolationRejectsInvalidAllowedExpressions(t *testing.T) {
	t.Parallel()
	parse := func(options string) error {
		_, err := checking.ConfigurationRules().ParseConfig([]byte("lint: {rules: {correctness: {script-interpolation: {level: error, options: " + options + "}}}}"))
		return err
	}
	if err := parse("{allow-expressions: [github.sha]}"); err != nil {
		t.Fatalf("rejected valid options: %v", err)
	}
	for _, options := range []string{"{allow-expressions: ['github.*']}", "{allow-expressions: [github]}", "{allow-expressions: [\"format('{0}', github.sha)\"]}", "{allow-prefixes: [runner]}"} {
		err := parse(options)
		if err == nil {
			t.Errorf("accepted script-interpolation options %s", options)
		} else if !strings.Contains(err.Error(), "script-interpolation") {
			t.Errorf("options %s: error does not name the rule: %v", options, err)
		}
	}
}

func TestAnalyzeRejectsUnvalidatedAllowedExpressions(t *testing.T) {
	t.Parallel()
	cfg, err := checking.ConfigurationRules().ParseConfig([]byte("tools: {shellcheck: false, ruff: false}"))
	if err != nil {
		t.Fatal(err)
	}
	setting, err := ruleconfig.NewSetting("error", map[string]any{"allow-expressions": []any{"github.sha", "github.*"}})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Lint.Rules.Correctness = ruleconfig.NewGroup("", "", map[string]ruleconfig.Setting{"script-interpolation": setting})
	content := "on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - shell: node {0}\n        run: console.log('${{ github.sha }}')\n"
	result, err := checking.Analyze(t.Context(), checking.Options{}, []workspace.InputFile{{Path: "workflow.yml", Content: []byte(content), Config: cfg}})
	if err == nil || !strings.Contains(err.Error(), `invalid script-interpolation allowed expression "github.*"`) {
		t.Fatalf("Analyze accepted invalid allowed expressions: err=%v diagnostics=%+v", err, result.Diagnostics)
	}
}

func TestTemplateStringNeedsShellWordProof(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, expression, env, matrix, command string
		wordSafe                               bool
	}{
		{name: "numeric literal", expression: `'2'`},
		{name: "numeric github run id", expression: `github.run_id`},
		{name: "numeric github run number", expression: `github.run_number`},
		{name: "numeric github run attempt", expression: `github.run_attempt`},
		{name: "numeric github repository id", expression: `github.repository_id`},
		{name: "numeric github repository owner id", expression: `github.repository_owner_id`},
		{name: "numeric github actor id", expression: `github.actor_id`},
		{name: "numeric github sha", expression: `github.sha`},
		{name: "possibly empty hashFiles result", expression: `hashFiles('missing-*')`, command: `if true; then ${{ hashFiles('missing-*') }}; fi`},
		{name: "numeric environment value", expression: `env.FD`, env: `FD: "2"`},
		{name: "numeric matrix value", expression: `matrix.fd`, matrix: `fd: ["2"]`},
		{name: "empty literal", expression: `''`},
		{name: "null literal", expression: `null`},
		{name: "empty environment value", expression: `env.WORD`, env: `WORD: ""`},
		{name: "empty matrix value", expression: `matrix.word`, matrix: `word: [""]`},
		{name: "optional matrix object member", expression: `matrix.item.word`, matrix: `item: [{word: echo}, {}]`},
		{name: "optional include-only object member", expression: `matrix.item.word`, matrix: `include: [{item: {word: echo}}, {item: {}}]`},
		{name: "omitted include-only matrix value", expression: `matrix.word`, matrix: `include: [{word: echo}, {other: safe}]`},
		{name: "included matrix value across base rows", expression: `matrix.word`, matrix: `target: [linux, windows], include: [{word: echo}]`, wordSafe: true},
		{name: "filtered include-only matrix value with base rows", expression: `matrix.word`, matrix: `target: [linux, windows], include: [{target: linux, word: echo}]`},
		{name: "standalone include omits base axis", expression: `matrix.os`, matrix: `os: [echo], version: [1], include: [{version: 2}]`, command: `if true; then ${{ matrix.os }}; fi`},
		{name: "standalone include omits nested base member", expression: `matrix.item.word`, matrix: `item: [{word: echo}], version: [1], include: [{version: 2}]`},
		{name: "standalone include supplies base axis", expression: `matrix.os`, matrix: `os: [echo], version: [1], include: [{os: printf, version: 2}]`, command: `if true; then ${{ matrix.os }}; fi`, wordSafe: true},
		{name: "matching include inherits omitted axis", expression: `matrix.os`, matrix: `os: [echo], version: [1], include: [{version: 1}]`, command: `if true; then ${{ matrix.os }}; fi`, wordSafe: true},
		{name: "matching include inherits multiple rows", expression: `matrix.os`, matrix: `os: [echo, printf], version: [1, 2], include: [{version: 2}]`, command: `if true; then ${{ matrix.os }}; fi`, wordSafe: true},
		{name: "earlier include cannot fill standalone job", expression: `matrix.os`, matrix: `os: [echo], version: [1], include: [{os: printf, version: 2}, {version: 2}]`, command: `if true; then ${{ matrix.os }}; fi`},
		{name: "include readds excluded sparse job", expression: `matrix.os`, matrix: `os: [echo], version: [1], exclude: [{version: 1}], include: [{version: 1}]`, command: `if true; then ${{ matrix.os }}; fi`},
		{name: "include readds complete excluded job", expression: `matrix.os`, matrix: `os: [echo], version: [1], exclude: [{version: 1}], include: [{os: echo, version: 1}]`, command: `if true; then ${{ matrix.os }}; fi`, wordSafe: true},
		{name: "exclusion without includes preserves base proof", expression: `matrix.os`, matrix: `os: [echo], version: [1, 2], exclude: [{version: 1}]`, command: `if true; then ${{ matrix.os }}; fi`, wordSafe: true},
		{name: "matching include survives unrelated exclusion", expression: `matrix.os`, matrix: `os: [echo], version: [1, 2], exclude: [{version: 2}], include: [{version: 1}]`, command: `if true; then ${{ matrix.os }}; fi`, wordSafe: true},
		{name: "ragged matrix array index", expression: `matrix.target[1]`, matrix: `target: [[linux], [linux, windows]]`},
		{name: "missing matrix object key", expression: `matrix.item[matrix.key]`, matrix: `item: [{name: linux}], key: [missing]`},
		{name: "empty matrix object wildcard", expression: `matrix.item[matrix.key]`, matrix: `item: [{}], key: [missing]`},
		{name: "empty matrix array wildcard", expression: `matrix.target[matrix.index]`, matrix: `target: [[]], index: [0]`},
		{name: "dynamic matrix index", expression: `matrix.target[matrix.index]`, matrix: `target: [[linux]], index: [0]`},
		{name: "definite nested object member", expression: `matrix.item.word`, matrix: `item: [{word: echo}, {word: printf}]`, wordSafe: true},
		{name: "definite nested array index", expression: `matrix.target[1]`, matrix: `target: [[linux, windows], [linux, macos]]`, wordSafe: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			workflow := func(command string) string {
				source := "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n"
				if tc.matrix != "" {
					source += "    strategy:\n      matrix: {" + tc.matrix + "}\n"
				}
				source += "    steps:\n      - "
				if tc.env != "" {
					source += "env: {" + tc.env + "}\n        "
				}
				return source + "run: " + command + "\npermissions: {}\n"
			}
			cfg, err := checking.ConfigurationRules().ParseConfig([]byte("tools: {shellcheck: false, ruff: false}"))
			if err != nil {
				t.Fatal(err)
			}
			unsafeCommand := tc.command
			if unsafeCommand == "" {
				unsafeCommand = "if true; then echo ${{ " + tc.expression + "}}>out; fi"
			}
			wantCommand := "script-interpolation"
			if tc.wordSafe {
				wantCommand = ""
			}
			for _, check := range []struct {
				name, command, want string
			}{
				{"command syntax", unsafeCommand, wantCommand},
				{"data argument", "printf '%s\\n' \"${{ " + tc.expression + " }}\"", ""},
			} {
				t.Run(check.name, func(t *testing.T) {
					t.Parallel()
					result, err := checking.Analyze(t.Context(), checking.Options{}, []workspace.InputFile{{Path: "workflow.yml", Content: []byte(workflow(check.command)), Config: cfg}})
					if err != nil {
						t.Fatal(err)
					}
					if check.want == "" {
						if len(result.Diagnostics) != 0 {
							t.Fatalf("data argument rejected: %+v", result.Diagnostics)
						}
					} else if len(result.Diagnostics) != 1 || result.Diagnostics[0].Rule != check.want {
						t.Fatalf("got %+v, want only %s", result.Diagnostics, check.want)
					}
				})
			}
		})
	}
}

func TestMutableInheritedEnvIsNotScriptWordProof(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, workflowEnv, jobEnv, stepEnv string
		wantFinding                        bool
	}{
		{name: "workflow env can change", workflowEnv: "env: {WORD: echo}", wantFinding: true},
		{name: "job env can change", jobEnv: "env: {WORD: echo}", wantFinding: true},
		{name: "step env overrides inherited value", workflowEnv: "env: {WORD: echo}", stepEnv: "env: {WORD: echo}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := "on: push\n" + tc.workflowEnv + "\njobs:\n  test:\n    runs-on: ubuntu-latest\n    " + tc.jobEnv + "\n    steps:\n      - run: echo 'WORD=fi' >> \"$GITHUB_ENV\"\n      - " + tc.stepEnv + "\n        run: if true; then ${{ env.WORD }}; fi\n" + "\npermissions: {}\n"
			cfg, err := checking.ConfigurationRules().ParseConfig([]byte("tools: {shellcheck: false, ruff: false}"))
			if err != nil {
				t.Fatal(err)
			}
			result, err := checking.Analyze(t.Context(), checking.Options{}, []workspace.InputFile{{Path: "workflow.yml", Content: []byte(source), Config: cfg}})
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, diagnostic := range result.Diagnostics {
				found = found || diagnostic.Rule == "script-interpolation"
			}
			if found != tc.wantFinding {
				t.Fatalf("script-interpolation=%t, want %t: %+v", found, tc.wantFinding, result.Diagnostics)
			}
		})
	}
}

func TestLogicalScriptWordProofs(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, expression string
		wordFinding      bool
		argumentFinding  bool
	}{
		{name: "unknown falsy and branch", expression: "inputs.command && 'echo'", wordFinding: true},
		{name: "unknown value in data branch", expression: "inputs.command && inputs.value", wordFinding: true, argumentFinding: true},
		{name: "numeric and branch", expression: "github.run_id && 'echo'", wordFinding: true},
		{name: "known true and branch", expression: "true && 'echo'"},
		{name: "known false and branch", expression: "false && 'echo'", wordFinding: true},
		{name: "false or branch", expression: "false || 'echo'"},
		{name: "true or branch returns boolean", expression: "true || 'echo'", wordFinding: true},
		{name: "unknown and inside ternary", expression: "inputs.flag && 'release' || 'debug'"},
		{name: "unknown and branch with fallback", expression: "inputs.command && 'echo' || 'printf'"},
		{name: "unknown or branch", expression: "inputs.command || 'echo'", wordFinding: true, argumentFinding: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := checking.ConfigurationRules().ParseConfig([]byte("tools: {shellcheck: false, ruff: false}"))
			if err != nil {
				t.Fatal(err)
			}
			for _, check := range []struct {
				name, run string
				want      bool
			}{
				{name: "command word", run: "if true; then ${{ " + tc.expression + " }}; fi", want: tc.wordFinding},
				{name: "data argument", run: "printf '%s\\n' \"${{ " + tc.expression + " }}\"", want: tc.argumentFinding},
			} {
				t.Run(check.name, func(t *testing.T) {
					t.Parallel()
					source := "on: {workflow_dispatch: {inputs: {command: {type: string}, value: {type: string}, flag: {type: boolean}}}}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: " + check.run + "\n" + "\npermissions: {}\n"
					result, err := checking.Analyze(t.Context(), checking.Options{}, []workspace.InputFile{{Path: "workflow.yml", Content: []byte(source), Config: cfg}})
					if err != nil {
						t.Fatal(err)
					}
					found := false
					for _, diagnostic := range result.Diagnostics {
						found = found || diagnostic.Rule == "script-interpolation"
					}
					if found != check.want {
						t.Fatalf("script-interpolation=%t, want %t: %+v", found, check.want, result.Diagnostics)
					}
				})
			}
		})
	}
}

func TestScriptEnvironmentProofsFollowRunnerSystems(t *testing.T) {
	t.Parallel()
	const steps = "    steps:\n      - env: { VALUE: safe, ARGS: --flag value }\n        shell: bash\n        run: |\n" +
		"          echo ${{ env.VALUE }}\n          echo ${{ env.value }}\n          tool ${{ env.args }}\n"
	for _, tc := range []struct {
		name, runsOn, strategy string
		want                   []string
	}{
		{name: "ubuntu", runsOn: "ubuntu-latest", want: []string{"11:20", "12:20"}},
		{name: "windows", runsOn: "windows-latest", want: []string{}},
		{name: "mixed matrix", runsOn: "${{ matrix.os }}", strategy: "[ubuntu-latest, windows-latest]", want: []string{"11:20", "12:20"}},
		{name: "self-hosted", runsOn: "self-hosted", want: []string{"11:20", "12:20"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			content := "on: push\npermissions: {}\njobs:\n  build:\n    runs-on: " + tc.runsOn + "\n" + steps
			if tc.strategy != "" {
				content += "    strategy:\n      matrix:\n        os: " + tc.strategy + "\n"
			}
			cfg, err := checking.ConfigurationRules().ParseConfig([]byte("tools: {shellcheck: false, ruff: false}"))
			if err != nil {
				t.Fatal(err)
			}
			result, err := checking.Analyze(t.Context(), checking.Options{}, []workspace.InputFile{{Path: "workflow.yml", Content: []byte(content), Config: cfg}})
			if err != nil {
				t.Fatal(err)
			}
			got := []string{}
			for _, diagnostic := range result.Diagnostics {
				if diagnostic.Rule == "script-interpolation" {
					got = append(got, fmt.Sprintf("%d:%d", diagnostic.Start.Line, diagnostic.Start.Column))
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("script-interpolation at %q, want %q: %+v", got, tc.want, result.Diagnostics)
			}
		})
	}
}

func TestCompositeScriptEnvironmentProofsMatchSpelling(t *testing.T) {
	t.Parallel()
	const action = "name: inner\ndescription: inner\nruns:\n  using: composite\n  steps:\n    - shell: bash\n      env: { VALUE: safe }\n      run: |\n        echo ${{ env.VALUE }}\n        echo ${{ env.value }}\n"
	cfg, err := checking.ConfigurationRules().ParseConfig([]byte("tools: {shellcheck: false, ruff: false}"))
	if err != nil {
		t.Fatal(err)
	}
	result, err := checking.Analyze(t.Context(), checking.Options{}, []workspace.InputFile{{Path: "action.yml", Content: []byte(action), Config: cfg}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Diagnostics) != 1 || result.Diagnostics[0].Rule != "script-interpolation" || result.Diagnostics[0].Start.Line != 10 {
		t.Fatalf("want one script-interpolation finding for env.value on line 10; got %+v", result.Diagnostics)
	}
}

func TestScriptEnvironmentProofsFollowEachJobRunner(t *testing.T) {
	t.Parallel()
	const workflow = `on: push
permissions: {}
jobs:
  win:
    runs-on: windows-latest
    steps:
      - env: {VALUE: safe}
        shell: bash
        run: echo ${{ env.value }}
  linux:
    runs-on: ubuntu-latest
    steps:
      - env: {VALUE: safe}
        run: echo ${{ env.value }}
  win-matrix:
    strategy:
      matrix:
        os: [windows-latest, windows-2025]
    runs-on: ${{ matrix.os }}
    steps:
      - env: {VALUE: safe}
        shell: bash
        run: echo ${{ env.value }}
  mixed-matrix:
    strategy:
      matrix:
        os: [windows-latest, ubuntu-latest]
    runs-on: ${{ matrix.os }}
    steps:
      - env: {VALUE: safe}
        shell: bash
        run: echo ${{ env.value }}
  self-hosted-win:
    runs-on: [self-hosted, Windows]
    steps:
      - env: {VALUE: safe}
        shell: bash
        run: echo ${{ env.value }}
  win-after-linux:
    runs-on: windows-latest
    steps:
      - env: {VALUE: safe}
        shell: bash
        run: echo ${{ env.VALUE }} ${{ env.value }}
`
	cfg, err := checking.ConfigurationRules().ParseConfig([]byte("tools: {shellcheck: false, ruff: false}"))
	if err != nil {
		t.Fatal(err)
	}
	result, err := checking.Analyze(t.Context(), checking.Options{}, []workspace.InputFile{{Path: "workflow.yml", Content: []byte(workflow), Config: cfg}})
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.Rule == "script-interpolation" {
			got = append(got, fmt.Sprintf("%d:%d", diagnostic.Start.Line, diagnostic.Start.Column))
		}
	}
	if want := []string{"14:23", "32:23"}; !slices.Equal(got, want) {
		t.Fatalf("script-interpolation at %q, want %q: %+v", got, want, result.Diagnostics)
	}
}

func TestScriptInterpolationAllowedExpressionsUseRunnerKeyFolding(t *testing.T) {
	t.Parallel()
	cfg, err := checking.ConfigurationRules().ParseConfig([]byte("tools: {shellcheck: false, ruff: false}\nlint: {rules: {correctness: {script-interpolation: {level: error, options: {allow-expressions: [github.event.client_payload.safe]}}}}}"))
	if err != nil {
		t.Fatal(err)
	}
	content := "on: repository_dispatch\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - shell: node {0}\n        run: |\n" +
		"          console.log('${{ github.event.client_payload.SAFE }}')\n" +
		"          console.log('${{ github.event.client_payload['ſafe'] }}')\n" +
		"          console.log('${{ github.event.client_payload['ＳＡＦＥ'] }}')\n"
	result, err := checking.Analyze(t.Context(), checking.Options{}, []workspace.InputFile{{Path: "workflow.yml", Content: []byte(content), Config: cfg}})
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, diagnostic := range result.Diagnostics {
		got = append(got, fmt.Sprintf("%s %d", diagnostic.Rule, diagnostic.Start.Line))
	}
	if want := []string{"script-interpolation 10", "script-interpolation 11"}; !slices.Equal(got, want) {
		t.Fatalf("diagnostics %q, want %q: %+v", got, want, result.Diagnostics)
	}
}
