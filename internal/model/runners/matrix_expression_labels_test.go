package runners

import (
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/runners/runnerapi"
)

func TestMatrixExpressionLabelsResolvePerCombination(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, runsOn, matrix string
		want                 []string
		rejections           int
	}{
		{"object property", "${{ matrix.cfg.runner }}", "cfg: [{runner: macos-15}, {runner: linux-latest}]", []string{"macos-15", "linux-latest"}, 1},
		{"index access", "${{ matrix['cfg'].runner }}", "cfg: [{runner: macos-15}]", []string{"macos-15"}, 0},
		{"conditional", "${{ matrix.intel && 'macos-15-intel' || 'macos-15' }}", "intel: [true, false]", []string{"macos-15-intel", "macos-15"}, 0},
		{"missing property", "${{ matrix.missing.runner }}", "cfg: [{runner: macos-15}]", nil, 0},
		{"computed index", "${{ matrix[format('{0}', 'name')] }}", "name: [macos-15]", nil, 0},
		{"whole matrix", "${{ toJSON(matrix) }}", "cfg: [{runner: macos-15}]", nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fixture := runnerSource(t, "on: push\njobs:\n  test:\n    runs-on: "+tc.runsOn+"\n    strategy:\n      matrix:\n        "+tc.matrix+"\n    steps:\n      - run: echo ok\n")
			job := fixture.Views["test"]
			var labels []string
			for _, selector := range Selectors(job) {
				for _, constraint := range selector.Labels {
					if literal, ok := constraint.Value.(runnerapi.Literal); ok {
						labels = append(labels, string(literal))
					}
				}
			}
			if !slices.Equal(labels, tc.want) {
				t.Fatalf("labels = %v, want %v", labels, tc.want)
			}
			if rejections := LabelRejections(job, KnownLabels(nil)); len(rejections) != tc.rejections {
				t.Fatalf("rejections = %+v, want %d", rejections, tc.rejections)
			}
		})
	}
}
