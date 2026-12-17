package expressions_test

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
)

func TestSecretInterpolationIndependentSemanticFindings(t *testing.T) {
	t.Parallel()
	for _, interpolation := range []string{"on", "off"} {
		for _, tc := range []struct {
			expression  string
			wantSecrets int
		}{
			{"secrets.TOKEN || github.events", 1},
			{"github.events || secrets.TOKEN", 1},
			{"github.token.invalid || secrets.TOKEN", 1},
			{"secrets[github.events]", 0},
			{"secrets.TOKEN.invalid", 0},
		} {
			t.Run(interpolation+"/"+tc.expression, func(t *testing.T) {
				t.Parallel()
				cfg, err := checking.ConfigurationRules().ParseConfig([]byte("tools: {shellcheck: false, ruff: false}\nlint: {rules: {correctness: {script-interpolation: " + interpolation + "}, security: {script-injection: on}}}"))
				if err != nil {
					t.Fatal(err)
				}
				source := "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo \"${{ " + tc.expression + " }}\"\n" + "\npermissions: {}\n"
				result, err := checking.Analyze(t.Context(), checking.Options{}, []workspace.InputFile{{Path: "workflow.yml", Content: []byte(source), Config: cfg}})
				if err != nil {
					t.Fatal(err)
				}
				secrets, semantic := 0, 0
				for _, diagnostic := range result.Diagnostics {
					if diagnostic.Rule == "script-injection" {
						secrets++
					} else {
						semantic++
					}
				}
				if secrets != tc.wantSecrets || semantic != 1 {
					t.Fatalf("got %d secret findings and %d semantic findings, want %d and 1: %+v", secrets, semantic, tc.wantSecrets, result.Diagnostics)
				}
			})
		}
	}
}
