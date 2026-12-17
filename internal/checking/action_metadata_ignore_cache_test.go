package checking_test

import (
	"path/filepath"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
)

func TestMetadataCacheWithReusableIgnores(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, ignores string
		want          int
	}{
		{"none", "[]", 1},
		{"expression", "[{rule: expression, job: first}]", 1},
		{"shellcheck", "[{rule: shellcheck, job: first}]", 1},
		{"missing-local-action", "[{rule: missing-local-action, job: first}]", 1},
		{"action-file-matched", "[{rule: syntax-check, file: '.github/workflows/ci.yml'}]", 0},
		{"action-first-job", "[{rule: syntax-check, job: first}]", 1},
		{"action-second-job", "[{rule: syntax-check, job: second}]", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, _ := executableFixture(t)
			writeFixture(t, root, ".github/actionlint.yaml", "tools: {shellcheck: false, ruff: false}\nignores: "+tc.ignores+"\n")
			writeFixture(t, root, "inner/action.yml", "name: inner\nruns:\n  using: composite\n")
			source := "on: push\njobs:\n  first:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v6\n      - uses: ./inner\n  second:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v6\n      - uses: ./inner\npermissions: {}\n"
			path := writeFixture(t, root, ".github/workflows/ci.yml", source)
			session := checking.Options{WorkingDir: root}
			var err error

			result, err := checking.Check(t.Context(), session, checkrequest.Request{Kind: checkrequest.Files, Paths: []string{path}})
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Diagnostics) != tc.want {
				t.Fatalf("want %d diagnostics, got %+v", tc.want, result.Diagnostics)
			}
			for _, d := range result.Diagnostics {
				if d.Rule != "syntax-check" {
					t.Fatalf("unexpected diagnostic: %+v", d)
				}
				if filepath.ToSlash(d.Path) != "inner/action.yml" || d.Start.Line != 3 || d.Start.Column != 3 {
					t.Fatalf("expected finding at the runs mapping of inner/action.yml, got %+v", d)
				}
			}
		})
	}
}
