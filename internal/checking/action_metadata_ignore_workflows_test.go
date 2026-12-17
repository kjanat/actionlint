package checking_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
)

func TestMetadataIgnoresAcrossWorkflows(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, config, firstIgnore string
		wantPaths, wantSeverities []string
	}{
		{"shared-finding", "", "", []string{"inner/action.yml"}, []string{""}},
		{"first-inline-ignored", "", "      # actionlint:ignore-next-line syntax-check -- covered elsewhere\n", []string{"inner/action.yml"}, []string{""}},
		{"first-file-ignored", "ignores: [{rule: syntax-check, file: '.github/workflows/a.yml'}]\n", "", []string{"inner/action.yml"}, []string{""}},
		{"first-warning-ignored-second-error", "lint: {rules: {correctness: {syntax-check: error}}}\nignores: [{rule: syntax-check, file: '.github/workflows/a.yml'}]\noverrides:\n  - includes: ['.github/workflows/a.yml']\n    lint: {rules: {correctness: {syntax-check: warn}}}\n", "", []string{"inner/action.yml"}, []string{"error"}},
		{"first-rule-off", "overrides:\n  - includes: ['.github/workflows/a.yml']\n    lint: {rules: {correctness: {syntax-check: off}}}\n", "", []string{"inner/action.yml"}, []string{""}},
		{"different-severities", "lint: {rules: {correctness: {syntax-check: error}}}\noverrides:\n  - includes: ['.github/workflows/a.yml']\n    lint: {rules: {correctness: {syntax-check: warn}}}\n", "", []string{"inner/action.yml", "inner/action.yml"}, []string{"error", "warning"}},
		{"all-ignored", "ignores: [{rule: syntax-check, file: '.github/workflows/*.yml'}]\n", "", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, _ := executableFixture(t)
			writeFixture(t, root, ".github/actionlint.yaml", "tools: {shellcheck: false, ruff: false}\n"+tc.config)
			writeFixture(t, root, "inner/action.yml", "name: inner\nruns:\n  using: composite\n")
			workflow := func(ignore string) string {
				return "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v6\n" + ignore + "      - uses: ./inner\npermissions: {}\n"
			}
			first := writeFixture(t, root, ".github/workflows/a.yml", workflow(tc.firstIgnore))
			second := writeFixture(t, root, ".github/workflows/b.yml", workflow(""))
			session := checking.Options{WorkingDir: root}

			for attempt, paths := range [][]string{{first, second}, {second, first}, {first, second}} {
				result, err := checking.Check(t.Context(), session, checkrequest.Request{Kind: checkrequest.Files, Paths: paths})
				if err != nil {
					t.Fatal(err)
				}
				if len(result.Diagnostics) != len(tc.wantPaths) {
					t.Fatalf("attempt %d: expected %d findings, got %+v", attempt, len(tc.wantPaths), result.Diagnostics)
				}
				severities := make([]string, 0, len(result.Diagnostics))
				for i, d := range result.Diagnostics {
					if d.Rule != "syntax-check" || !strings.Contains(d.Message, `"steps" is required`) || filepath.ToSlash(d.Path) != tc.wantPaths[i] {
						t.Fatalf("attempt %d: finding %d = %+v; expected %s", attempt, i, d, tc.wantPaths[i])
					}
					severities = append(severities, string(d.Severity))
				}
				slices.Sort(severities)
				if !slices.Equal(severities, tc.wantSeverities) {
					t.Fatalf("attempt %d: severities %q, want %q", attempt, severities, tc.wantSeverities)
				}
			}
		})
	}
}

func TestMetadataDedupKeepsInvocationErrorsAcrossWorkflows(t *testing.T) {
	t.Parallel()
	root, _ := executableFixture(t)
	writeFixture(t, root, ".github/actionlint.yaml", "tools: {shellcheck: false, ruff: false}\nlint: {rules: {disable: [workspace-relative-uses]}}\n")
	writeFixture(t, root, "inner/action.yml", "name: inner\ninputs:\n  token:\n    required: true\nruns:\n  using: composite\n")
	const workflow = "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v6\n      - uses: ./inner\n      - uses: ./inner\npermissions: {}\n"
	first := writeFixture(t, root, ".github/workflows/a.yml", workflow)
	second := writeFixture(t, root, ".github/workflows/b.yml", workflow)
	session := checking.Options{WorkingDir: root}
	var err error

	result, err := checking.Check(t.Context(), session, checkrequest.Request{Kind: checkrequest.Files, Paths: []string{first, second}})
	if err != nil {
		t.Fatal(err)
	}
	metadata := 0
	invocations := make(map[string][]int)
	for _, d := range result.Diagnostics {
		switch {
		case strings.Contains(d.Message, `"steps" is required`):
			metadata++
		case strings.Contains(d.Message, `missing input "token"`):
			invocations[filepath.ToSlash(d.Path)] = append(invocations[filepath.ToSlash(d.Path)], d.Start.Line)
		default:
			t.Fatalf("unexpected finding: %+v", d)
		}
	}
	if metadata != 1 {
		t.Fatalf("expected one metadata finding, got %d: %+v", metadata, result.Diagnostics)
	}
	for _, path := range []string{".github/workflows/a.yml", ".github/workflows/b.yml"} {
		lines := invocations[path]
		if len(lines) != 2 || lines[0] != 7 || lines[1] != 8 {
			t.Fatalf("missing per-invocation findings for %s: %v", path, lines)
		}
	}
}

func TestMetadataDedupKeepsDistinctSuppressionViolations(t *testing.T) {
	t.Parallel()
	root, _ := executableFixture(t)
	writeFixture(t, root, ".github/actionlint.yaml", "tools: {shellcheck: false, ruff: false}\npolicy: {disallow-suppressions: {report: suppression}}\nignores:\n  - {rule: syntax-check, file: '.github/workflows/a.yml'}\n")
	writeFixture(t, root, "inner/action.yml", "name: inner\nruns:\n  using: composite\n")
	workflow := func(ignore string) string {
		return "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v6\n" + ignore + "      - uses: ./inner\npermissions: {}\n"
	}
	first := writeFixture(t, root, ".github/workflows/a.yml", workflow(""))
	second := writeFixture(t, root, ".github/workflows/b.yml", workflow("      # actionlint:ignore-next-line syntax-check -- covered elsewhere\n"))
	session := checking.Options{WorkingDir: root}
	var err error

	result, err := checking.Check(t.Context(), session, checkrequest.Request{Kind: checkrequest.Files, Paths: []string{first, second}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Diagnostics) != 2 {
		t.Fatalf("expected both forbidden suppressions, got %+v", result.Diagnostics)
	}
	for i, finding := range result.Diagnostics {
		want := []struct {
			path, message string
			line          int
		}{
			{".github/actionlint.yaml", "configured suppression of syntax-check is disallowed by policy.forbidden-suppression", 4},
			{".github/workflows/b.yml", "inline suppression of syntax-check is disallowed by policy.forbidden-suppression", 7},
		}[i]
		if finding.Rule != "forbidden-suppression" || filepath.ToSlash(finding.Path) != want.path || finding.Message != want.message || finding.Start.Line != want.line {
			t.Fatalf("expected suppression policy finding %+v, got %+v", want, finding)
		}
		if want.path == ".github/actionlint.yaml" && finding.Excerpt.Line != "" {
			t.Fatalf("finding in the configuration file shows a line of another file: %q", finding.Excerpt.Line)
		}
	}
}
