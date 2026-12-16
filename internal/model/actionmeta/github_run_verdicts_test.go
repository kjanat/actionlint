package actionmeta

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func requireManifestProblems(t *testing.T, source string, want ...string) {
	t.Helper()
	meta, err := ParseActionMetadata("action.yml", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	validation := Validate(meta)
	got := make([]string, 0, len(validation.Problems)+len(validation.Advisories))
	for _, problem := range validation.Problems {
		got = append(got, fmt.Sprintf("%d:%d: %s: %s", problem.Start.Line, problem.Start.Column, problem.Code, problem.Message))
	}
	for _, advisory := range validation.Advisories {
		got = append(got, fmt.Sprintf("%d:%d: advisory %s: %s", advisory.Start.Line, advisory.Start.Column, advisory.Code, advisory.Message))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("problems differ\n got: %q\nwant: %q", got, want)
	}
}

func TestActionManifestRejectsABareExclamationTag(t *testing.T) {
	t.Parallel()
	requireManifestProblems(t, `name: Test
description: Test
runs:
  using: composite
  steps:
    - run: ! echo ran
      shell: bash
`,
		`6:12: yaml-tag: the non-specific tag "!" is not supported in an action manifest; remove it or quote the value in action metadata`,
	)
}

func manifestWithNestedCollections(collections int) string {
	var source strings.Builder
	source.WriteString("name: Example\ndescription: Example action\nruns:\n  using: composite\n  steps:\n    - run: echo hello\n      shell: bash\n      env:\n")
	const collectionsDownToEnv = 5
	indent := "        "
	for range collections - collectionsDownToEnv {
		source.WriteString(indent)
		source.WriteString("${{ insert }}:\n")
		indent += "  "
	}
	source.WriteString(indent)
	source.WriteString("KEY: value\n")
	return source.String()
}

const insertedMappingProblemOfNestedCollections = `10:11: invalid-field-type: "${{ insert }}" takes an expression, and the runner fails the step that uses the action for a mapping at "runs.steps[0].env" in action metadata`

func TestActionManifestLoadsOneHundredNestedCollections(t *testing.T) {
	t.Parallel()
	requireManifestProblems(t, manifestWithNestedCollections(100),
		insertedMappingProblemOfNestedCollections)
}

func TestActionManifestRejectsTheOneHundredAndFirstNestedCollection(t *testing.T) {
	t.Parallel()
	requireManifestProblems(t, manifestWithNestedCollections(101),
		insertedMappingProblemOfNestedCollections,
		`105:201: nesting-depth: action metadata exceeds maximum nesting depth of 100 at "runs.steps[0].env" in action metadata`)
}

func TestActionManifestRejectsAMappingUnderInsertInAStepEnv(t *testing.T) {
	t.Parallel()
	requireManifestProblems(t, `name: Example
description: Example action
runs:
  using: composite
  steps:
    - run: echo hello
      shell: bash
      env:
        ${{ insert }}:
          KEY: value
`,
		`10:11: invalid-field-type: "${{ insert }}" takes an expression, and the runner fails the step that uses the action for a mapping at "runs.steps[0].env" in action metadata`,
	)
}

func TestActionManifestRejectsAMappingUnderInsertInAStepWith(t *testing.T) {
	t.Parallel()
	requireManifestProblems(t, `name: Example
description: Example action
runs:
  using: composite
  steps:
    - uses: actions/checkout@v6
      with:
        ${{ insert }}:
          ref: main
`,
		`9:11: invalid-field-type: "${{ insert }}" takes an expression, and the runner fails the step that uses the action for a mapping at "runs.steps[0].with" in action metadata`,
	)
}

func TestActionManifestRejectsAMappingUnderInsertInDockerEnv(t *testing.T) {
	t.Parallel()
	requireManifestProblems(t, `name: Example
description: Example action
runs:
  using: docker
  image: Dockerfile
  env:
    ${{ insert }}:
      KEY: value
`,
		`8:7: invalid-field-type: "${{ insert }}" takes an expression, and the runner fails the step that uses the action for a mapping at "runs.env" in action metadata`,
	)
}

func TestActionManifestRejectsASequenceUnderInsertInAStepEnv(t *testing.T) {
	t.Parallel()
	requireManifestProblems(t, `name: Example
description: Example action
runs:
  using: composite
  steps:
    - run: echo hello
      shell: bash
      env:
        ${{ insert }}:
          - KEY
`,
		`10:11: invalid-field-type: "${{ insert }}" takes an expression, and the runner fails the step that uses the action for a sequence at "runs.steps[0].env" in action metadata`,
	)
}

func TestActionManifestLoadsAnExpressionUnderInsertInAStepEnv(t *testing.T) {
	t.Parallel()
	requireManifestProblems(t, `name: Example
description: Example action
runs:
  using: composite
  steps:
    - run: echo hello
      shell: bash
      env:
        ${{ insert }}: ${{ fromJSON('{"KEY":"value"}') }}
`)
}
