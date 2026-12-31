package scripts_test

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/scripts"
)

func TestMayExportEnvironment(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]bool{
		`key=A; echo "$key=1" >> "$GITHUB_ENV"`:   true,
		`echo A=1 >> $env:github_env`:             true,
		"echo '::set-env name=A::1'":              true,
		"core.exportVariable('A', 1)":             true,
		"echo A=1 >> ${{ github.env }}":           true,
		"echo A=1 >> ${{ GitHub['ENV'] }}":        true,
		"echo ${{ github[matrix.file] }}":         true,
		"echo ${{ github. }}":                     true,
		"echo ${{ github.output }} ${{ env.A }}":  false,
		"echo ${{ github['ref'] }} ${{ x['y'] }}": false,
		"make": false,
	} {
		t.Run(text, func(t *testing.T) {
			t.Parallel()
			if got := scripts.MayExportEnvironment(text); got != want {
				t.Fatalf("may export=%t, want %t", got, want)
			}
		})
	}
}
