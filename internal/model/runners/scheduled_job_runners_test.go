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

func TestScheduledJobRunnersCountMatrixCombinationsPerRunner(t *testing.T) {
	t.Parallel()
	const hostedMacOS, unknown = "macos/hosted", "unknown/"
	for _, tc := range []struct {
		name, job string
		custom    []string
		known     bool
		want      []string
	}{
		{"literal label", "runs-on: macos-15\n", nil, true, []string{hostedMacOS}},
		{"self-hosted macOS", "runs-on: [self-hosted, macos]\n", nil, true, []string{"macos/self-hosted"}},
		{"runner group", "runs-on: {group: mac-runners, labels: [macos-15]}\n", nil, true, []string{"macos/"}},
		{"custom label", "runs-on: macos-cache\n", []string{"macos-cache"}, true, []string{unknown}},
		{
			"matrix label", "runs-on: ${{ matrix.os }}\n    strategy:\n      matrix:\n        os: [macos-15, ubuntu-latest]\n        go: ['1.25', '1.26']\n", nil, true,
			[]string{hostedMacOS, "linux/hosted", hostedMacOS, "linux/hosted"},
		},
		{
			"matrix unrelated to the label", "runs-on: macos-15\n    strategy:\n      matrix:\n        go: ['1.24', '1.25', '1.26']\n", nil, true,
			[]string{hostedMacOS, hostedMacOS, hostedMacOS},
		},
		{
			"exclude and include", "runs-on: ${{ matrix.os }}\n    strategy:\n      matrix:\n        os: [macos-15, windows-latest]\n        go: ['1.25', '1.26']\n        exclude: [{os: macos-15, go: '1.25'}]\n        include: [{os: macos-26, go: '1.27'}]\n", nil, true,
			[]string{"windows/hosted", hostedMacOS, "windows/hosted", hostedMacOS},
		},
		{
			"matrix object property", "runs-on: ${{ matrix.cfg.runner }}\n    strategy:\n      matrix:\n        cfg: [{runner: macos-15}, {runner: ubuntu-latest}]\n", nil, true,
			[]string{hostedMacOS, "linux/hosted"},
		},
		{
			"matrix expression", "runs-on: ${{ matrix.intel && 'macos-15-intel' || 'windows-latest' }}\n    strategy:\n      matrix:\n        intel: [true, false]\n", nil, true,
			[]string{hostedMacOS, "windows/hosted"},
		},
		{"choice between macOS labels", "runs-on: ${{ github.event_name == 'push' && 'macos-15' || 'macos-26' }}\n", nil, true, []string{hostedMacOS}},
		{"choice between systems", "runs-on: ${{ github.event_name == 'push' && 'macos-15' || 'ubuntu-latest' }}\n", nil, true, []string{"unknown/hosted"}},
		{"choice between hosting", "runs-on: ${{ github.event_name == 'push' && 'macos-15' || 'macos' }}\n", nil, true, []string{"macos/"}},
		{"every combination excluded", "runs-on: ${{ matrix.os }}\n    strategy:\n      matrix:\n        os: [macos-15]\n        exclude: [{os: macos-15}]\n", nil, true, nil},
		{"dynamic matrix", "runs-on: macos-15\n    strategy:\n      matrix:\n        go: ${{ fromJSON(github.event.inputs.versions) }}\n", nil, false, nil},
		{"dynamic label", "runs-on: ${{ github.event.inputs.runner }}\n", nil, true, []string{unknown}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fixture := runnerSource(t, "on: push\njobs:\n  test:\n    "+tc.job+"    steps:\n      - run: echo ok\n")
			custom := LabelSet{}
			if tc.custom != nil {
				custom = KnownLabels(tc.custom)
			}
			scheduled, known := githubKnowledge(t, fixture, custom).ScheduledJobRunners(fixture.Views["test"])
			var runners []string
			for _, runner := range scheduled {
				runners = append(runners, string(runner.OperatingSystem)+"/"+string(runner.Hosting))
			}
			if known != tc.known || !slices.Equal(runners, tc.want) {
				t.Fatalf("scheduled runners = %v (known %t), want %v (known %t)", runners, known, tc.want, tc.known)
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

func TestAnswerRunnerRequiresOneEstablishedRunner(t *testing.T) {
	t.Parallel()
	fresh := runnerapi.DatasetStatus{Complete: true, Freshness: runnerapi.Fresh}
	hostedMacOS := runnerapi.Candidate{OS: runnerapi.MacOS, Hosting: runnerapi.Hosted}
	for _, tc := range []struct {
		name    string
		answer  runnerapi.Answer
		system  runnerapi.OS
		hosting runnerapi.Hosting
	}{
		{"one runner", runnerapi.Answer{Resolution: runnerapi.Resolved{Candidates: []runnerapi.Candidate{hostedMacOS, hostedMacOS}}, DatasetStatus: fresh}, runnerapi.MacOS, runnerapi.Hosted},
		{"mixed systems", runnerapi.Answer{Resolution: runnerapi.Resolved{Candidates: []runnerapi.Candidate{hostedMacOS, {OS: runnerapi.Linux, Hosting: runnerapi.Hosted}}}, DatasetStatus: fresh}, runnerapi.UnknownOS, runnerapi.Hosted},
		{"mixed hosting", runnerapi.Answer{Resolution: runnerapi.Resolved{Candidates: []runnerapi.Candidate{hostedMacOS, {OS: runnerapi.MacOS, Hosting: runnerapi.SelfHosted}}}, DatasetStatus: fresh}, runnerapi.MacOS, runnerapi.UnknownHosting},
		{"empty system", runnerapi.Answer{Resolution: runnerapi.Resolved{Candidates: []runnerapi.Candidate{{}}}, DatasetStatus: fresh}, runnerapi.UnknownOS, runnerapi.UnknownHosting},
		{"stale", runnerapi.Answer{Resolution: runnerapi.Resolved{Candidates: []runnerapi.Candidate{hostedMacOS}}, DatasetStatus: runnerapi.DatasetStatus{Complete: true, Freshness: runnerapi.Stale}}, runnerapi.UnknownOS, runnerapi.UnknownHosting},
		{"incomplete", runnerapi.Answer{Resolution: runnerapi.Resolved{Candidates: []runnerapi.Candidate{hostedMacOS}}, DatasetStatus: runnerapi.DatasetStatus{Freshness: runnerapi.Fresh}}, runnerapi.UnknownOS, runnerapi.UnknownHosting},
		{"unknown", runnerapi.Answer{Resolution: runnerapi.Unknown{Reason: "dynamic"}, DatasetStatus: fresh}, runnerapi.UnknownOS, runnerapi.UnknownHosting},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if system, hosting := answerRunner(tc.answer); system != tc.system || hosting != tc.hosting {
				t.Fatalf("runner = %s/%s, want %s/%s", system, hosting, tc.system, tc.hosting)
			}
		})
	}
}
