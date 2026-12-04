package expressions

import (
	"testing"
)

func TestStepLocalEnvReferenceOption(t *testing.T) {
	t.Parallel()
	source := "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - env: { FILE: a }\n        run: 'true'\n      - name: ${{ env.FILE }}\n        run: 'true'\n"
	for _, tc := range []struct {
		name    string
		enabled bool
		want    int
	}{
		{"enabled", true, 1},
		{"disabled", false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			checker, workflow := newTestCheckerForSource(t, source)
			checker.Configure(Options{StepLocalEnvReference: tc.enabled})
			job := testJob(t, workflow, "test")
			for _, err := range []error{checker.VisitJobPre(job), checker.VisitStep(testStep(t, job, 0)), checker.VisitStep(testStep(t, job, 1)), checker.VisitJobPost(job)} {
				if err != nil {
					t.Fatal(err)
				}
			}
			count := 0
			for _, finding := range checker.Findings() {
				if finding.Rule != "step-local-env-reference" {
					t.Fatalf("unexpected finding: %+v", finding)
				}
				if finding.Start.Line != 8 || finding.Start.Column != 19 {
					t.Fatalf("finding at %d:%d, want 8:19", finding.Start.Line, finding.Start.Column)
				}
				count++
			}
			if count != tc.want {
				t.Fatalf("findings=%d, want %d", count, tc.want)
			}
		})
	}
}
