package runners

import (
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/runners/runnerapi"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
)

func githubKnowledge(t *testing.T, fixture *runnerFixture, custom LabelSet) *Knowledge {
	t.Helper()
	provider := GitHubProvider(custom)
	plan, err := NewResolutionPlan(fixture.Snapshot, custom, runnerapi.Request{Target: "github", Scope: "scope"}, ProviderSelection{Descriptor: provider.RunnerDescriptor(), ImplementationID: "github", BuiltinLabels: true}, false)
	if err != nil {
		t.Fatal(err)
	}
	response, err := provider.ResolveRunners(t.Context(), plan.Request())
	if err != nil {
		t.Fatal(err)
	}
	knowledge, err := plan.Complete(response)
	if err != nil {
		t.Fatal(err)
	}
	return knowledge
}

func TestScheduledJobRunnersCountMatrixCombinationsPerOperatingSystem(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, job string
		custom    []string
		known     bool
		want      []runnerapi.OS
	}{
		{"literal label", "runs-on: macos-15\n", nil, true, []runnerapi.OS{runnerapi.MacOS}},
		{"self-hosted macOS", "runs-on: [self-hosted, macos]\n", nil, true, []runnerapi.OS{runnerapi.MacOS}},
		{"custom label", "runs-on: macos-cache\n", []string{"macos-cache"}, true, []runnerapi.OS{runnerapi.UnknownOS}},
		{
			"matrix label", "runs-on: ${{ matrix.os }}\n    strategy:\n      matrix:\n        os: [macos-15, ubuntu-latest]\n        go: ['1.25', '1.26']\n", nil, true,
			[]runnerapi.OS{runnerapi.MacOS, runnerapi.Linux, runnerapi.MacOS, runnerapi.Linux},
		},
		{
			"matrix unrelated to the label", "runs-on: macos-15\n    strategy:\n      matrix:\n        go: ['1.24', '1.25', '1.26']\n", nil, true,
			[]runnerapi.OS{runnerapi.MacOS, runnerapi.MacOS, runnerapi.MacOS},
		},
		{
			"exclude and include", "runs-on: ${{ matrix.os }}\n    strategy:\n      matrix:\n        os: [macos-15, windows-latest]\n        go: ['1.25', '1.26']\n        exclude: [{os: macos-15, go: '1.25'}]\n        include: [{os: macos-26, go: '1.27'}]\n", nil, true,
			[]runnerapi.OS{runnerapi.Windows, runnerapi.MacOS, runnerapi.Windows, runnerapi.MacOS},
		},
		{"every combination excluded", "runs-on: ${{ matrix.os }}\n    strategy:\n      matrix:\n        os: [macos-15]\n        exclude: [{os: macos-15}]\n", nil, true, nil},
		{"dynamic matrix", "runs-on: macos-15\n    strategy:\n      matrix:\n        go: ${{ fromJSON(github.event.inputs.versions) }}\n", nil, false, nil},
		{"dynamic label", "runs-on: ${{ github.event.inputs.runner }}\n", nil, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fixture := runnerSource(t, "on: push\njobs:\n  test:\n    "+tc.job+"    steps:\n      - run: echo ok\n")
			custom := LabelSet{}
			if tc.custom != nil {
				custom = KnownLabels(tc.custom)
			}
			scheduled, known := githubKnowledge(t, fixture, custom).ScheduledJobRunners(fixture.Views["test"])
			var systems []runnerapi.OS
			for _, runner := range scheduled {
				systems = append(systems, runner.OperatingSystem)
			}
			if known != tc.known || !slices.Equal(systems, tc.want) {
				t.Fatalf("scheduled runners = %v (known %t), want %v (known %t)", systems, known, tc.want, tc.known)
			}
		})
	}
}

func TestScheduledJobRunnersKeepMatrixCombination(t *testing.T) {
	t.Parallel()
	fixture := runnerSource(t, "on: push\njobs:\n  test:\n    runs-on: ${{ matrix.os }}\n    strategy:\n      matrix:\n        os: [macos-15]\n        go: ['1.25', '1.26']\n    steps:\n      - run: echo ok\n")
	scheduled, known := githubKnowledge(t, fixture, LabelSet{}).ScheduledJobRunners(fixture.Views["test"])
	if !known || len(scheduled) != 2 {
		t.Fatalf("scheduled runners = %+v (known %t)", scheduled, known)
	}
	var versions []string
	for _, runner := range scheduled {
		version, _ := runner.Matrix.Get("go")
		text, _ := version.ScalarString()
		versions = append(versions, text)
	}
	if !slices.Equal(versions, []string{"1.25", "1.26"}) {
		t.Fatalf("matrix values = %v", versions)
	}
}

func TestScheduledJobRunnersNeedProviderAnswers(t *testing.T) {
	t.Parallel()
	fixture := runnerWorkflow(t, "macos-15")
	for _, knowledge := range []*Knowledge{nil, UnknownKnowledge("github")} {
		if scheduled, known := knowledge.ScheduledJobRunners(fixture.Views["test"]); known || scheduled != nil {
			t.Fatalf("knowledge without answers established runners: %+v", scheduled)
		}
	}
	if scheduled, known := githubKnowledge(t, fixture, LabelSet{}).ScheduledJobRunners(workflows.BoundJob{}); known || scheduled != nil {
		t.Fatalf("absent job established runners: %+v", scheduled)
	}
}

func TestAnswerOperatingSystemRequiresOneEstablishedSystem(t *testing.T) {
	t.Parallel()
	fresh := runnerapi.DatasetStatus{Complete: true, Freshness: runnerapi.Fresh}
	for _, tc := range []struct {
		name   string
		answer runnerapi.Answer
		want   runnerapi.OS
	}{
		{"one system", runnerapi.Answer{Resolution: runnerapi.Resolved{Candidates: []runnerapi.Candidate{{OS: runnerapi.MacOS}, {OS: runnerapi.MacOS}}}, DatasetStatus: fresh}, runnerapi.MacOS},
		{"mixed systems", runnerapi.Answer{Resolution: runnerapi.Resolved{Candidates: []runnerapi.Candidate{{OS: runnerapi.MacOS}, {OS: runnerapi.Linux}}}, DatasetStatus: fresh}, runnerapi.UnknownOS},
		{"empty system", runnerapi.Answer{Resolution: runnerapi.Resolved{Candidates: []runnerapi.Candidate{{}}}, DatasetStatus: fresh}, runnerapi.UnknownOS},
		{"stale", runnerapi.Answer{Resolution: runnerapi.Resolved{Candidates: []runnerapi.Candidate{{OS: runnerapi.MacOS}}}, DatasetStatus: runnerapi.DatasetStatus{Complete: true, Freshness: runnerapi.Stale}}, runnerapi.UnknownOS},
		{"incomplete", runnerapi.Answer{Resolution: runnerapi.Resolved{Candidates: []runnerapi.Candidate{{OS: runnerapi.MacOS}}}, DatasetStatus: runnerapi.DatasetStatus{Freshness: runnerapi.Fresh}}, runnerapi.UnknownOS},
		{"unknown", runnerapi.Answer{Resolution: runnerapi.Unknown{Reason: "dynamic"}, DatasetStatus: fresh}, runnerapi.UnknownOS},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := answerOperatingSystem(tc.answer); got != tc.want {
				t.Fatalf("operating system = %s, want %s", got, tc.want)
			}
		})
	}
}
