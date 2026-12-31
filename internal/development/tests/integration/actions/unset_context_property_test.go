package actions_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/fixturefiles"
)

func TestUnsetContextPropertyInActionMetadata(t *testing.T) {
	t.Parallel()
	const header = "name: inner\ndescription: test\n"
	for _, tc := range []struct {
		name, metadata string
		want           []string
	}{
		{
			// https://github.com/kjanat/actionlint-plugin-shuck/actions/runs/53002808481/job/164112985735
			name: "output of a composite action",
			metadata: `outputs:
  path:
    description: Path to the plugin package.
    value: ${{ github.action_path }}/artifacts
runs:
  using: composite
  steps:
    - run: mise run package
      shell: bash
      working-directory: ${{ github.action_path }}
`,
			want: []string{"6:16 context-property-of-another-step"},
		},
		{
			name: "env in an output",
			metadata: `outputs:
  written:
    description: test
    value: ${{ env.WRITTEN }}
  local:
    description: test
    value: ${{ env.LOCAL }}
  caller:
    description: test
    value: ${{ env.CALLER }}
runs:
  using: composite
  steps:
    - run: echo WRITTEN=1 >> "$GITHUB_ENV"
      shell: bash
      env: { LOCAL: a }
    - uses: actions/checkout@v7
`,
			want: []string{"6:16 env-of-action-steps", "9:16 env-of-action-steps"},
		},
		{
			name: "input default",
			metadata: `inputs:
  dir:
    description: test
    default: ${{ github.action_path }}
  ref:
    description: test
    default: ${{ github.action_ref }}
runs:
  using: node24
  main: index.js
`,
			want: []string{"6:18 context-property-of-another-step"},
		},
		{
			name: "condition of a post script",
			metadata: `runs:
  using: node24
  main: index.js
  post: index.js
  post-if: github.action_status == 'success'
`,
			want: []string{"7:12 context-property-of-another-step"},
		},
		{
			name: "composite steps",
			metadata: `runs:
  using: composite
  steps:
    - name: ${{ github.action_ref }} ${{ github.action_status }}
      if: github.action_ref != ''
      shell: bash
      env:
        REF: ${{ github.action_ref }}
        OUT: ${{ github.output }}
        GITHUB_OUTPUT: ${{ github.output }}
        A: a
        B: ${{ env.A }}
        C: ${{ env.C }}
      run: echo "$REF" ${{ github.action_ref }}
    - uses: actions/checkout@v7
      with: { ref: '${{ github.action_ref }}' }
    - uses: ./other
      with: { ref: '${{ github.action_ref }}' }
    - uses: docker://alpine:3
      with: { args: '${{ github.action_ref }}' }
    - uses: not a reference
      with: { args: '${{ github.action_ref }}' }
`,
			want: []string{
				"11:18 context-property-of-another-step",
				"14:16 env-of-the-same-step",
				"16:28 empty-context-property",
				"20:25 empty-context-property",
				"22:26 empty-context-property",
			},
		},
		{
			name: "env that an earlier step exports",
			metadata: `runs:
  using: composite
  steps:
    - run: echo A=1 >> "$GITHUB_ENV"
      shell: bash
    - run: echo "$B"
      shell: bash
      env: { A: a, B: '${{ env.A }}' }
`,
		},
		{
			name: "env that an earlier step may export",
			metadata: `runs:
  using: composite
  steps:
    - run: key=A; echo "$key=old" >> "$GITHUB_ENV"
      shell: bash
    - run: echo "$B"
      shell: bash
      env: { A: new, B: '${{ env.A }}' }
`,
		},
		{
			name: "env that an input of an earlier action names",
			metadata: `runs:
  using: composite
  steps:
    - uses: example/export@v1
      with: { a: old }
    - run: echo "$B$D"
      shell: bash
      env: { A: new, B: '${{ env.A }}', C: new, D: '${{ env.C }}' }
`,
			want: []string{"10:57 env-of-the-same-step"},
		},
		{
			name: "env that an output shares with other text in a script",
			metadata: `outputs:
  version:
    description: test
    value: ${{ env.VERSION }}
runs:
  using: composite
  steps:
    - run: |
        echo "MESSAGE=Use VERSION=1" >> "$GITHUB_ENV"
        echo VERSION=1 >> "${GITHUB_ENV}.backup"
        echo VERSION=1 | grep "$GITHUB_ENV"
      shell: bash
`,
		},
		{
			name: "output of a JavaScript action",
			metadata: `outputs:
  dir:
    description: test
    value: ${{ github.action_path }}
runs:
  using: node24
  main: index.js
`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, _ := testutil.ExecutableFixture(t, "shellcheck")
			fixturefiles.Write(t, root, "inner/action.yml", header+tc.metadata)
			fixturefiles.Write(t, root, "inner/index.js", "")
			result := testutil.Composite(t, root, "- uses: actions/checkout@v6\n- uses: ./inner", checking.Options{})
			var got []string
			for _, finding := range result.Diagnostics {
				if finding.Rule != "unset-context-property" {
					continue
				}
				if filepath.ToSlash(finding.Path) != "inner/action.yml" || finding.Severity != "warning" || strings.Contains(finding.Message, "in metadata") {
					t.Fatalf("incorrect finding: %+v", finding)
				}
				got = append(got, fmt.Sprintf("%d:%d %s", finding.Start.Line, finding.Start.Column, finding.Code))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("findings=%q, want %q", got, tc.want)
			}
		})
	}
}
