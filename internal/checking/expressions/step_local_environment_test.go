package expressions

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/runners/runnerapi"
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

func TestEnvironmentNameComparisonFollowsRunnerSystems(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                   string
		systems                []runnerapi.OS
		windows, caseSensitive bool
	}{
		{"Windows", []runnerapi.OS{runnerapi.Windows}, true, false},
		{"Linux and macOS", []runnerapi.OS{runnerapi.Linux, runnerapi.MacOS}, false, true},
		{"Linux or Windows", []runnerapi.OS{runnerapi.Linux, runnerapi.Windows}, true, true},
		{"unknown system", []runnerapi.OS{runnerapi.UnknownOS}, true, true},
		{"empty system", []runnerapi.OS{""}, true, true},
		{"no systems", nil, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := environmentNameComparisonFor(tc.systems)
			if got.windowsPossible != tc.windows || got.caseSensitivePossible != tc.caseSensitive {
				t.Fatalf("comparison=%+v, want Windows=%t case-sensitive=%t", got, tc.windows, tc.caseSensitive)
			}
			if got.mayName("FILE", "file") != tc.windows || got.alwaysNames("FILE", "file") != !tc.caseSensitive {
				t.Fatalf("FILE and file: mayName=%t alwaysNames=%t", got.mayName("FILE", "file"), got.alwaysNames("FILE", "file"))
			}
			if !got.mayName("FILE", "FILE") || !got.alwaysNames("FILE", "FILE") || got.mayName("FILE", "OTHER") {
				t.Fatal("exact or unrelated names compared wrongly")
			}
		})
	}
}
