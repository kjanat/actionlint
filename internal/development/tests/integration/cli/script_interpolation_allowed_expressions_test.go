package cli_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/integrations/dependencycache"
)

const allowedExpressionsToolConfig = "plugins: []\ntools: {shellcheck: false, ruff: false}\n"

func allowedExpressionsRepository(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	gitRepository(t, root)
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func scriptInterpolationLocations(t *testing.T, transcript commandTranscript) []string {
	t.Helper()
	locations := []string{}
	for line := range strings.Lines(transcript.Stdout) {
		if !strings.Contains(line, "[script-interpolation]") {
			continue
		}
		parts := strings.SplitN(line, ":", 4)
		if len(parts) != 4 {
			t.Fatalf("unexpected oneline finding %q", line)
		}
		locations = append(locations, filepath.ToSlash(parts[0])+":"+parts[1]+":"+parts[2])
	}
	return locations
}

func checkAllowedExpressions(t *testing.T, wantStatus int, want []string, args ...string) {
	t.Helper()
	got := testRunCommandWithAcquisition(dependencycache.Acquisition{UserCacheDir: t.TempDir()}, "", append([]string{"check", "--offline", "-o", "oneline"}, args...)...)
	if got.Status != wantStatus {
		t.Fatalf("status %d, want %d: %+v", got.Status, wantStatus, got)
	}
	if locations := scriptInterpolationLocations(t, got); !slices.Equal(locations, want) {
		t.Fatalf("script-interpolation at %q, want %q: %+v", locations, want, got)
	}
}

func TestAllowedEnvironmentExpressionMatchesCaseSensitively(t *testing.T) {
	root := allowedExpressionsRepository(t, map[string]string{
		".github/actionlint.yaml": allowedExpressionsToolConfig + "lint: {rules: {correctness: {script-interpolation: {level: error, options: {allow-expressions: [env.SAFE_VALUE]}}}}}\n",
		".github/workflows/ci.yml": `on: issues
permissions: {}
env:
  SAFE_VALUE: constant
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - env:
          TITLE: ${{ github.event.issue.title }}
        run: printf 'safe_value=%s\n' "$TITLE" >> "$GITHUB_ENV"
      - run: echo ${{ env.SAFE_VALUE }}
      - run: echo ${{ env.safe_value }}
      - run: echo ${{ env['safe_value'] }}
      - run: echo ${{ ENV['SAFE_VALUE'] }}
`,
	})
	t.Chdir(root)
	checkAllowedExpressions(t, 1, []string{".github/workflows/ci.yml:13:23", ".github/workflows/ci.yml:14:23"})
	checkAllowedExpressions(t, 1, []string{".github/workflows/ci.yml:12:23", ".github/workflows/ci.yml:13:23", ".github/workflows/ci.yml:14:23", ".github/workflows/ci.yml:15:23"}, "--no-config")
}

func TestAllowedExpressionsFollowFileOverrides(t *testing.T) {
	workflow := "on: push\npermissions: {}\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ${{ github.ref_name }}\n      - uses: ./inner\n"
	action := "name: inner\ndescription: inner\nruns:\n  using: composite\n  steps:\n    - shell: bash\n      run: echo ${{ github.ref_name }}\n"
	for _, tc := range []struct {
		name, override string
	}{
		{name: "allowed expressions", override: "{level: error, options: {allow-expressions: [github.ref_name]}}"},
		{name: "level off", override: "off"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := allowedExpressionsRepository(t, map[string]string{
				".github/actionlint.yaml":       allowedExpressionsToolConfig + "lint: {rules: {correctness: {script-interpolation: error}}}\noverrides:\n  - includes: [.github/workflows/release.yml]\n    lint: {rules: {correctness: {script-interpolation: " + tc.override + "}}}\n",
				".github/workflows/ci.yml":      workflow,
				".github/workflows/release.yml": workflow,
				"inner/action.yml":              action,
			})
			t.Chdir(root)
			checkAllowedExpressions(t, 1, []string{".github/workflows/ci.yml:7:23", "inner/action.yml:7:21"})
			checkAllowedExpressions(t, 0, []string{}, ".github/workflows/release.yml")
			checkAllowedExpressions(t, 1, []string{".github/workflows/ci.yml:7:23", "inner/action.yml:7:21"}, ".github/workflows/ci.yml")
			checkAllowedExpressions(t, 1, []string{"inner/action.yml:7:21"}, "inner/action.yml")
		})
	}
}

func TestAllowedExpressionsReplaceInheritedList(t *testing.T) {
	base := allowedExpressionsToolConfig + "lint: {rules: {correctness: {script-interpolation: {level: error, options: {allow-expressions: [github.ref_name, github.sha]}}}}}\n"
	workflow := "on: push\npermissions: {}\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ${{ github.ref_name }}\n      - run: echo ${{ github.sha }}\n"
	for _, tc := range []struct {
		name, child string
		want        []string
	}{
		{name: "inherited list", child: "extends: [../base.yaml]\n", want: []string{}},
		{name: "child list", child: "extends: [../base.yaml]\nlint: {rules: {correctness: {script-interpolation: {level: error, options: {allow-expressions: [github.sha]}}}}}\n", want: []string{".github/workflows/ci.yml:7:23"}},
		{name: "empty child list", child: "extends: [../base.yaml]\nlint: {rules: {correctness: {script-interpolation: {level: error, options: {allow-expressions: []}}}}}\n", want: []string{".github/workflows/ci.yml:7:23"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := allowedExpressionsRepository(t, map[string]string{
				"base.yaml":                base,
				".github/actionlint.yaml":  tc.child,
				".github/workflows/ci.yml": workflow,
			})
			t.Chdir(root)
			status := 0
			if len(tc.want) != 0 {
				status = 1
			}
			checkAllowedExpressions(t, status, tc.want)
		})
	}
}

func TestAllowedExpressionsConfigurationForms(t *testing.T) {
	workflow := "on: push\npermissions: {}\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ${{ github.ref_name }}\n"
	for _, tc := range []struct {
		name, file, config, wantError string
	}{
		{name: "scalar", file: ".github/actionlint.yaml", config: "lint: {rules: {correctness: {script-interpolation: {level: error, options: {allow-expressions: github.ref_name}}}}}\n", wantError: "source data must be an array or slice, got string"},
		{name: "null entry", file: ".github/actionlint.yaml", config: "lint: {rules: {correctness: {script-interpolation: {level: error, options: {allow-expressions: [null]}}}}}\n", wantError: `invalid script-interpolation allowed expression ""`},
		{name: "number entry", file: ".github/actionlint.yaml", config: "lint: {rules: {correctness: {script-interpolation: {level: error, options: {allow-expressions: [github.ref_name, 1]}}}}}\n", wantError: "expected a string, got a number"},
		{name: "boolean entry", file: ".github/actionlint.yaml", config: "lint: {rules: {correctness: {script-interpolation: {level: error, options: {allow-expressions: [github.ref_name, true]}}}}}\n", wantError: "expected type 'string', got unconvertible type 'bool'"},
		{name: "toml mixed case", file: ".github/actionlint.toml", config: "[lint.rules.correctness.script-interpolation]\nlevel = \"error\"\n[lint.rules.correctness.script-interpolation.options]\nallow-expressions = [\"GitHub.Ref_Name\"]\n"},
		{name: "yaml anchor", file: ".github/actionlint.yaml", config: "x-list: &list [github.ref_name]\nlint: {rules: {correctness: {script-interpolation: {level: error, options: {allow-expressions: *list}}}}}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := allowedExpressionsRepository(t, map[string]string{
				tc.file:                    allowedExpressionsToolConfigFor(tc.file) + tc.config,
				".github/workflows/ci.yml": workflow,
			})
			t.Chdir(root)
			got := testRunCommandWithAcquisition(dependencycache.Acquisition{UserCacheDir: t.TempDir()}, "", "check", "--offline", "-o", "oneline")
			if tc.wantError != "" {
				if got.Status != 3 || !strings.Contains(got.Stderr+got.Stdout, tc.wantError) || !strings.Contains(got.Stderr+got.Stdout, `options for rule "script-interpolation"`) {
					t.Fatalf("want configuration error %q: %+v", tc.wantError, got)
				}
				return
			}
			if got.Status != 0 || len(scriptInterpolationLocations(t, got)) != 0 {
				t.Fatalf("configured list did not apply: %+v", got)
			}
		})
	}
}

func allowedExpressionsToolConfigFor(file string) string {
	if strings.HasSuffix(file, ".toml") {
		return "plugins = []\n[tools]\nshellcheck = false\nruff = false\n"
	}
	return allowedExpressionsToolConfig
}

func TestAllowedExpressionsApplyToEveryScriptKind(t *testing.T) {
	root := allowedExpressionsRepository(t, map[string]string{
		".github/actionlint.yaml": allowedExpressionsToolConfig + "lint: {rules: {correctness: {script-interpolation: {level: error, options: {allow-expressions: [github.ref_name]}}}}}\n",
		".github/workflows/ci.yml": `on: push
permissions: {}
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - run: echo ${{ github.ref_name }}
      - run: eval "echo ${{ github.ref_name }}"
      - run: sh -c 'echo ${{ github.ref_name }}'
      - shell: pwsh
        run: Write-Host ${{ github.ref_name }}
      - shell: python
        run: print("${{ github.ref_name }}")
      - shell: node {0}
        run: console.log(` + "`${{ github.ref_name }}`" + `)
      - uses: actions/github-script@v7
        with:
          script: console.log('${{ github.ref_name }}')
      - run: |
          cat <<EOT
          ${{ github.ref_name }}
          EOT
      - run: echo "${{ github.ref_name }}" >> "$GITHUB_ENV"
      - run: ${{ github.ref_name }}
      - run: echo ${{ GITHUB.REF_NAME }} ${{ github['ref_name'] }} ${{ (github.ref_name) }}
      - uses: ./inner
`,
		"inner/action.yml": `name: inner
description: inner
runs:
  using: composite
  steps:
    - shell: bash
      run: echo ${{ github.ref_name }}
    - uses: actions/github-script@v7
      with:
        script: console.log('${{ github.ref_name }}')
`,
	})
	t.Chdir(root)
	checkAllowedExpressions(t, 0, []string{})
	checkAllowedExpressions(t, 1, []string{
		".github/workflows/ci.yml:7:23", ".github/workflows/ci.yml:8:29", ".github/workflows/ci.yml:9:30",
		".github/workflows/ci.yml:11:29", ".github/workflows/ci.yml:13:25", ".github/workflows/ci.yml:15:31",
		".github/workflows/ci.yml:18:36", ".github/workflows/ci.yml:21:15", ".github/workflows/ci.yml:23:24",
		".github/workflows/ci.yml:24:18", ".github/workflows/ci.yml:25:23", ".github/workflows/ci.yml:25:46",
		".github/workflows/ci.yml:25:72", "inner/action.yml:7:21", "inner/action.yml:10:34",
	}, "--no-config")
}

func TestAllowedEnvironmentExpressionsAcrossConfigurationSources(t *testing.T) {
	steps := func(names ...string) string {
		var source strings.Builder
		source.WriteString("on: push\npermissions: {}\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n")
		for _, name := range names {
			fmt.Fprintf(&source, "      - run: echo ${{ %s }}\n", name)
		}
		return source.String()
	}
	t.Run("toml", func(t *testing.T) {
		root := allowedExpressionsRepository(t, map[string]string{
			".github/actionlint.toml":  allowedExpressionsToolConfigFor(".toml") + "[lint.rules.correctness.script-interpolation]\nlevel = \"error\"\n[lint.rules.correctness.script-interpolation.options]\nallow-expressions = [\"ENV.Safe_Value\"]\n",
			".github/workflows/ci.yml": steps("env.SAFE_VALUE", "ENV.SAFE_VALUE", "env.Safe_Value", "env.safe_value"),
		})
		t.Chdir(root)
		checkAllowedExpressions(t, 1, []string{".github/workflows/ci.yml:7:23", ".github/workflows/ci.yml:8:23", ".github/workflows/ci.yml:10:23"})
	})
	t.Run("extends and overrides", func(t *testing.T) {
		workflow := steps("env.SAFE_VALUE", "env.safe_value", "env.Other", "env.OTHER")
		root := allowedExpressionsRepository(t, map[string]string{
			"base.yaml":                     allowedExpressionsToolConfig + "lint: {rules: {correctness: {script-interpolation: {level: error, options: {allow-expressions: [env.SAFE_VALUE]}}}}}\n",
			".github/actionlint.yaml":       "extends: [../base.yaml]\noverrides:\n  - includes: [.github/workflows/release.yml]\n    lint: {rules: {correctness: {script-interpolation: {level: error, options: {allow-expressions: [env.Other]}}}}}\n",
			".github/workflows/ci.yml":      workflow,
			".github/workflows/release.yml": workflow,
		})
		t.Chdir(root)
		checkAllowedExpressions(t, 1, []string{
			".github/workflows/ci.yml:8:23", ".github/workflows/ci.yml:9:23", ".github/workflows/ci.yml:10:23",
			".github/workflows/release.yml:7:23", ".github/workflows/release.yml:8:23", ".github/workflows/release.yml:10:23",
		})
	})
}
