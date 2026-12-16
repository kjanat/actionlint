package conventions_test

import (
	"fmt"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking/rules/conventions"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"
)

func boundStepNamed(t *testing.T, nameLine string) workflows.BoundStep {
	t.Helper()
	source := "on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - " + nameLine + "\n        run: echo ok\n"
	parsed, errs := parser.ParseWorkflow([]byte(source))
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	job, found := workflows.Bind("test", source, parsed, false, "").Workflow().Job("build")
	if !found {
		t.Fatal("fixture job is missing")
	}
	for step := range job.Steps() {
		return step
	}
	t.Fatal("fixture step is missing")
	return workflows.BoundStep{}
}

func TestStepNameTruncatedInJobLog(t *testing.T) {
	t.Parallel()
	limit := conventions.StepNameColumnsVisibleInJobLogWithoutTruncation
	family := string([]rune{0x1F468, 0x200D, 0x1F469, 0x200D, 0x1F467})
	decomposedEAcute := string([]rune{'e', 0x0301})
	for _, tc := range []struct {
		description string
		nameLine    string
		columns     int
	}{
		{"ASCII name at the limit", "name: " + strings.Repeat("a", limit), 0},
		{"ASCII name one column over the limit", "name: " + strings.Repeat("a", limit+1), limit + 1},
		{"CJK ideographs count as two columns", "name: " + strings.Repeat("構", limit/2+1), 2 * (limit/2 + 1)},
		{"CJK ideographs within the limit", "name: " + strings.Repeat("構", limit/2), 0},
		{"emoji ZWJ sequence counts as one grapheme of two columns", "name: " + strings.Repeat("a", limit-2) + family, 0},
		{"combining marks join the preceding letter", "name: " + strings.Repeat(decomposedEAcute, limit), 0},
		{"HTML collapses whitespace runs", `name: "` + strings.Repeat("a", limit-2) + `  \n\t ` + "b\"", 0},
		{"collapsed whitespace still counts one column", `name: "` + strings.Repeat("a", limit-1) + `  \n ` + "b\"", limit + 1},
		{"expression makes the width unknown", "name: " + strings.Repeat("a", limit+1) + " ${{ matrix.os }}", 0},
		{"step without a name", "id: build", 0},
	} {
		t.Run(tc.description, func(t *testing.T) {
			t.Parallel()
			findings := conventions.StepNameTruncatedInJobLog(boundStepNamed(t, tc.nameLine))
			if tc.columns == 0 {
				if len(findings) != 0 {
					t.Fatalf("unexpected findings: %+v", findings)
				}
				return
			}
			if len(findings) != 1 {
				t.Fatalf("findings=%+v, want one", findings)
			}
			finding := findings[0]
			want := fmt.Sprintf("step name is %d columns wide. GitHub's job log page may end names wider than %d columns with an ellipsis", tc.columns, limit)
			if finding.Message != want || finding.Start.Line != 6 || finding.Start.Column != 15 || !finding.Step.Present() {
				t.Fatalf("finding=%+v, want message %q at 6:15", finding, want)
			}
		})
	}
}

func TestStepNameTruncatedInJobLogSkipsAbsentStep(t *testing.T) {
	t.Parallel()
	if findings := conventions.StepNameTruncatedInJobLog(workflows.BoundStep{}); len(findings) != 0 {
		t.Fatalf("unexpected findings: %+v", findings)
	}
}
