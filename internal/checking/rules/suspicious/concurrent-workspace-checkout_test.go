package suspicious_test

import (
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking/rules/suspicious"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/parser"
)

func TestConcurrentWorkspaceCheckout(t *testing.T) {
	t.Parallel()
	const checkout = "actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1"
	for _, tc := range []struct {
		name, steps string
		lines       []int
	}{
		{"parallel group with a path checkout", `
      - parallel:
          - uses: ` + checkout + `
          - uses: ` + checkout + `
            with: { repository: octo-org/wiki, path: wiki }`, []int{8}},
		{"clean false on both checkouts", `
      - parallel:
          - uses: ` + checkout + `
            with: { clean: false }
          - uses: ` + checkout + `
            with: { clean: false, repository: octo-org/wiki, path: wiki }`, []int{8}},
		{"two workspace checkouts in one group", `
      - parallel:
          - uses: actions/checkout@v6
          - uses: ACTIONS/CHECKOUT@v6
            with: { repository: octo-org/other }`, []int{8, 9}},
		{"dot paths own the workspace", `
      - parallel:
          - uses: actions/checkout@v6
            with: { path: ./ }
          - uses: actions/checkout@v6
            with: { path: "" }
          - uses: actions/checkout@v6
            with: { path: "sub/.." }`, []int{8, 10, 12}},
		{"unknown path writes into the workspace", `
      - parallel:
          - uses: actions/checkout@v6
          - uses: actions/checkout@v6
            with: { path: "${{ inputs.dir }}" }`, []int{8}},
		{"same pair in sequence", `
      - uses: ` + checkout + `
      - uses: ` + checkout + `
        with: { repository: octo-org/wiki, path: wiki }`, nil},
		{"two path checkouts in one group", `
      - parallel:
          - uses: actions/checkout@v6
            with: { path: app }
          - uses: actions/checkout@v6
            with: { repository: octo-org/wiki, path: wiki }`, nil},
		{"unknown path in one group", `
      - parallel:
          - uses: actions/checkout@v6
            with: { path: "${{ inputs.dir }}" }
          - uses: actions/checkout@v6
            with: { repository: octo-org/wiki, path: wiki }`, nil},
		{"unknown inputs in one group", `
      - parallel:
          - uses: actions/checkout@v6
            with: ${{ fromJSON(inputs.checkout) }}
          - uses: actions/checkout@v6
            with: { repository: octo-org/wiki, path: wiki }`, nil},
		{"workspace checkout beside other steps", `
      - parallel:
          - uses: actions/checkout@v6
          - uses: actions/setup-go@v6
          - uses: actions/checkout
          - uses: docker://alpine:3
          - uses: ${{ inputs.action }}
          - run: echo ok > "$RUNNER_TEMP/out"`, nil},
		{"background workspace checkout before a checkout", `
      - id: repository
        uses: actions/checkout@v6
        background: true
      - uses: actions/checkout@v6
        with: { repository: octo-org/wiki, path: wiki }`, []int{8}},
		{"background checkout without ID", `
      - uses: actions/checkout@v6
        background: true
      - uses: actions/checkout@v6
        with: { repository: octo-org/wiki, path: wiki }`, []int{7}},
		{"background path checkout before a workspace checkout", `
      - id: wiki
        uses: actions/checkout@v6
        with: { repository: octo-org/wiki, path: wiki }
        background: true
      - uses: actions/checkout@v6`, []int{11}},
		{"background checkout before a parallel group", `
      - id: wiki
        uses: actions/checkout@v6
        with: { repository: octo-org/wiki, path: wiki }
        background: true
      - parallel:
          - uses: actions/checkout@v6
          - run: echo ok`, []int{12}},
		{"wait for another step", `
      - id: repository
        uses: actions/checkout@v6
        background: true
      - id: server
        run: echo ok
        background: true
      - wait: server
      - uses: actions/checkout@v6
        with: { repository: octo-org/wiki, path: wiki }`, []int{8}},
		{"wait for the checkout", `
      - id: repository
        uses: actions/checkout@v6
        background: true
      - wait: REPOSITORY
      - uses: actions/checkout@v6
        with: { repository: octo-org/wiki, path: wiki }`, nil},
		{"wait-all after the checkout", `
      - uses: actions/checkout@v6
        background: true
      - wait-all: true
      - uses: actions/checkout@v6
        with: { repository: octo-org/wiki, path: wiki }`, nil},
		{"cancel the checkout", `
      - id: repository
        uses: actions/checkout@v6
        background: true
      - cancel: repository
      - uses: actions/checkout@v6
        with: { repository: octo-org/wiki, path: wiki }`, nil},
		{"wait with an unknown name", `
      - id: repository
        uses: actions/checkout@v6
        background: true
      - wait: ${{ inputs.step }}
      - uses: actions/checkout@v6
        with: { repository: octo-org/wiki, path: wiki }`, nil},
		{"background checkout before a run step", `
      - uses: actions/checkout@v6
        background: true
      - run: echo ok > "$RUNNER_TEMP/out"`, nil},
		{"expression background", `
      - id: repository
        uses: actions/checkout@v6
        background: ${{ inputs.background }}
      - uses: actions/checkout@v6
        with: { repository: octo-org/wiki, path: wiki }`, nil},
		{"expression ID", `
      - id: ${{ inputs.id }}
        uses: actions/checkout@v6
        background: true
      - uses: actions/checkout@v6
        with: { repository: octo-org/wiki, path: wiki }`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			source := "on: push\npermissions: {}\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:" + tc.steps + "\n"
			parsed, errs := parser.ParseWorkflow([]byte(source))
			if len(errs) != 0 {
				t.Fatal(errs)
			}
			job, found := workflows.Bind("test", source, parsed, false, "").Workflow().Job("build")
			if !found {
				t.Fatal("fixture job is missing")
			}
			var lines []int
			for _, finding := range suspicious.ConcurrentWorkspaceCheckout(job) {
				if finding.Rule != "concurrent-workspace-checkout" || finding.Severity != "warning" || !finding.Step.Present() {
					t.Fatalf("unexpected finding: %+v", finding)
				}
				lines = append(lines, finding.Start.Line)
			}
			slices.Sort(lines)
			if !slices.Equal(lines, tc.lines) {
				t.Fatalf("finding lines=%v, want %v", lines, tc.lines)
			}
		})
	}
}

func TestConcurrentWorkspaceCheckoutMessage(t *testing.T) {
	t.Parallel()
	const source = "on: push\npermissions: {}\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - parallel:\n          - uses: actions/checkout@v6\n          - uses: actions/checkout@v6\n            with: { path: wiki }\n"
	parsed, errs := parser.ParseWorkflow([]byte(source))
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	job, _ := workflows.Bind("test", source, parsed, false, "").Workflow().Job("build")
	findings := suspicious.ConcurrentWorkspaceCheckout(job)
	const want = `actions/checkout without "path" runs at the same time as the checkout at line 9. It deletes the contents of $GITHUB_WORKSPACE when the workspace holds no clone of the same repository, including that checkout's files`
	if len(findings) != 1 || findings[0].Message != want || findings[0].Start.Line != 8 || findings[0].Start.Column != 19 {
		t.Fatalf("findings=%+v", findings)
	}
}
