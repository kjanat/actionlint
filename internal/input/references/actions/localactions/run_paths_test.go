package localactions

import (
	"path/filepath"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/workflows"

	"actionlint.kjanat.dev/v2/internal/input/runnerpaths"

	"actionlint.kjanat.dev/v2/internal/base/files"
	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/model/calls/invocation"
	"actionlint.kjanat.dev/v2/internal/model/contexts/value"
	"actionlint.kjanat.dev/v2/internal/model/parsing"
	"actionlint.kjanat.dev/v2/internal/model/runners"
	"actionlint.kjanat.dev/v2/internal/model/workflows/execution"
)

func TestCompositeActionPathCasing(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFixture(t, root, "local/Nested/lib.sh", "VALUE=42\n")
	wantDirectory, err := filepath.EvalSymlinks(filepath.Join(root, "local", "Nested"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, checkout, spec, want string }{
		{"root", "", "./LOCAL/nested", "local/Nested"},
		{"placed", "Source", "./source/LOCAL/nested", "Source/local/Nested"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			actions := &Resolver{caseInsensitive: true}
			actions.restoreCheckout(execution.NewCheckoutPlacement(execution.Checkout{Directory: execution.Directory{Kind: execution.DirectoryKnown, Path: tc.checkout}, CaseInsensitive: true}, execution.CheckoutPlacement{}))
			paths := execution.Paths{Workspace: root, Analysis: root, Platform: runners.Windows, Placements: actions.CheckoutState()}
			content := []byte("on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: " + tc.spec + "\n")
			parsed := parsing.Workflow(content)
			snapshots := newCapturedSnapshots(t, sourceFixtureBase(t))
			snapshot, err := snapshots.Document("fixture.yml", content, parsed)
			if err != nil {
				t.Fatal(err)
			}
			workflow, _ := snapshot.WorkflowView()
			job, _ := workflow.Job("test")
			view := slices.Collect(job.Steps())[0]
			facts, err := execution.CallFacts(view, paths.Platform)
			if err != nil {
				t.Fatal(err)
			}
			builder, err := invocation.NewBuilder(invocation.EntryWorkflow, sourcetext.Reference{Document: "fixture", Node: "entry"}, invocation.DefaultBudget())
			if err != nil {
				t.Fatal(err)
			}
			ticket, err := builder.Begin(builder.RootContext(), sourcetext.Reference{Document: "fixture", Node: "call"}, facts)
			if err != nil {
				t.Fatal(err)
			}
			context, admitted := ticket.Context()
			if !admitted {
				t.Fatal("fixture call was not admitted")
			}
			execution.ActionOrigin(&paths, context, filepath.Join(root, "local", "Nested"))
			if paths.ActionRunnerPath != tc.want {
				t.Fatalf("runner action path=%q, want %q", paths.ActionRunnerPath, tc.want)
			}
			directory := runnerpaths.ResolveDirectory(paths, paths.WorkingDirectory(value.Template("${{ github.action_path }}", value.Origin{})), files.New(t.Context(), nil, nil))
			if directory.Kind != execution.DirectoryKnown || directory.Path != wantDirectory {
				t.Fatalf("action source directory unresolved: %+v", directory)
			}
		})
	}
}

func TestUnknownRunnerRootCheckoutResolvesOnlyTheWorkspaceRoot(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFixture(t, root, "scripts/lib.sh", "VALUE=42\n")
	wantRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, runner, checkout string
		rootKnown              bool
	}{
		{"dynamic runner root checkout", "${{ matrix.runner }}", "{persist-credentials: false}", true},
		{"self-hosted runner root checkout", "self-hosted", "{path: .}", true},
		{"dynamic runner placed checkout", "${{ matrix.runner }}", "{path: scripts}", false},
		{"dynamic runner dynamic checkout path", "${{ matrix.runner }}", "{path: '${{ matrix.path }}'}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			content := []byte("on: push\njobs:\n  test:\n    runs-on: " + tc.runner + "\n    steps:\n      - uses: actions/checkout@v4\n        with: " + tc.checkout + "\n      - uses: ./scripts\n")
			parsed := parsing.Workflow(content)
			if len(parsed.SyntaxErrors) != 0 {
				t.Fatal(parsed.SyntaxErrors)
			}
			snapshots := newCapturedSnapshots(t, sourceFixtureBase(t))
			snapshot, err := snapshots.Document("fixture.yml", content, parsed)
			if err != nil {
				t.Fatal(err)
			}
			workflow, present := snapshot.WorkflowView()
			if !present {
				t.Fatal("workflow view unavailable")
			}
			job, present := workflow.Job("test")
			if !present {
				t.Fatal("job view unavailable")
			}
			resolver := NewResolver(newCapturedActionCache(t, t.TempDir(), nil), nil)
			resolver.BeginJob(workflows.Environment(workflow.Env), workflows.DefaultsRun(workflow.Defaults), job)
			resolver.ObserveCheckout(slices.Collect(job.Steps())[0])
			paths := resolver.ApplyCheckout(execution.Paths{Workspace: root, Analysis: root})
			paths.Platform = resolver.Platform()
			reader := files.New(t.Context(), nil, nil)
			for _, directory := range []string{"", "."} {
				got := runnerpaths.ResolveDirectory(paths, paths.EffectiveDirectory(value.Template(directory, value.Origin{}), execution.Directory{}, execution.Directory{}), reader)
				if (got.Kind == execution.DirectoryKnown) != tc.rootKnown || tc.rootKnown && got.Path != wantRoot {
					t.Fatalf("working directory %q resolved to %+v, want known=%t", directory, got, tc.rootKnown)
				}
			}
			if got := runnerpaths.ResolveDirectory(paths, paths.EffectiveDirectory(value.Template("scripts", value.Origin{}), execution.Directory{}, execution.Directory{}), reader); got.Kind == execution.DirectoryKnown {
				t.Fatalf("subdirectory below an unknown runner's checkout resolved to %+v", got)
			}
			if local, ok := resolver.localSpec("./scripts"); ok {
				t.Fatalf("local action below an unknown runner's checkout mapped to %q", local)
			}
		})
	}
}

func TestWindowsCheckoutPathMatchesCaseInsensitively(t *testing.T) {
	t.Parallel()
	content := []byte("on: push\njobs:\n  test:\n    runs-on: windows-latest\n    steps:\n      - uses: actions/checkout@v4\n        with: {path: repo}\n      - uses: ./REPO/child\n")
	parsed := parsing.Workflow(content)
	if len(parsed.SyntaxErrors) != 0 {
		t.Fatal(parsed.SyntaxErrors)
	}
	snapshots := newCapturedSnapshots(t, sourceFixtureBase(t))
	snapshot, err := snapshots.Document("fixture.yml", content, parsed)
	if err != nil {
		t.Fatal(err)
	}
	workflow, present := snapshot.WorkflowView()
	if !present {
		t.Fatal("workflow view unavailable")
	}
	job, present := workflow.Job("test")
	if !present {
		t.Fatal("job view unavailable")
	}
	resolver := NewResolver(newCapturedActionCache(t, t.TempDir(), nil), nil)
	resolver.BeginJob(workflows.Environment(workflow.Env), workflows.DefaultsRun(workflow.Defaults), job)
	checkout := slices.Collect(job.Steps())[0]
	resolver.ObserveCheckout(checkout)
	placement := resolver.CheckoutState()
	if !placement.Present() || placement.Details().Directory.Kind != execution.DirectoryKnown || placement.Details().Directory.Path != "repo" || !placement.Details().CaseInsensitive {
		t.Fatalf("canonical checkout facts were not applied: %+v", placement)
	}
	local, ok := resolver.localSpec("./REPO/child")
	if !ok || local != "./child" {
		t.Fatalf("case insensitive local action mapping=%q known=%v", local, ok)
	}
}

func TestLastCheckoutIntoADirectoryHoldingThePathDecidesWhatALocalActionReads(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, checkouts string
		spec, local     string
		known           bool
	}{
		{"this repository after another one", "      - uses: actions/checkout@v6\n        with: {repository: acme/other}\n      - uses: actions/checkout@v6\n", "./local", "./local", true},
		{"another repository after this one", "      - uses: actions/checkout@v6\n      - uses: actions/checkout@v6\n        with: {repository: acme/other}\n", "./local", "", false},
		{"another repository in another directory after this one", "      - uses: actions/checkout@v6\n      - uses: actions/checkout@v6\n        with: {repository: acme/tools, path: vendor-tools}\n", "./local", "./local", true},
		{"another repository in another directory after this one in src", "      - uses: actions/checkout@v6\n        with: {path: src}\n      - uses: actions/checkout@v6\n        with: {repository: acme/tools, path: vendor-tools}\n", "./src/local", "./local", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			content := []byte("on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n" + tc.checkouts + "      - uses: " + tc.spec + "\n")
			parsed := parsing.Workflow(content)
			if len(parsed.SyntaxErrors) != 0 {
				t.Fatal(parsed.SyntaxErrors)
			}
			snapshot, err := newCapturedSnapshots(t, sourceFixtureBase(t)).Document("fixture.yml", content, parsed)
			if err != nil {
				t.Fatal(err)
			}
			workflow, present := snapshot.WorkflowView()
			if !present {
				t.Fatal("workflow view unavailable")
			}
			job, present := workflow.Job("test")
			if !present {
				t.Fatal("job view unavailable")
			}
			resolver := NewResolver(newCapturedActionCache(t, t.TempDir(), nil), nil)
			resolver.BeginJob(workflows.Environment(workflow.Env), workflows.DefaultsRun(workflow.Defaults), job)
			steps := slices.Collect(job.Steps())
			resolver.ObserveCheckout(steps[0])
			resolver.ObserveCheckout(steps[1])
			if local, known := resolver.localSpec(tc.spec); local != tc.local || known != tc.known {
				t.Fatalf("local action = %q, %t; want %q, %t", local, known, tc.local, tc.known)
			}
		})
	}
}
