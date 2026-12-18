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

func requireStructuralProblems(t *testing.T, source string, want ...string) {
	t.Helper()
	meta, _ := ParseActionMetadata("action.yml", []byte(source))
	problems := StructuralProblems(meta)
	got := make([]string, 0, len(problems))
	for _, problem := range problems {
		got = append(got, fmt.Sprintf("%d:%d: %s: %s", problem.Start.Line, problem.Start.Column, problem.Code, problem.Message))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("structural problems differ\n got: %q\nwant: %q", got, want)
	}
}

// The runner fails the step that uses the action with an "Unexpected value" error at the null input (GitHub run 49587897226).
func TestActionManifestReportsANullInputBesideADuplicateInput(t *testing.T) {
	t.Parallel()
	requireStructuralProblems(t, `name: Example
description: Example action
inputs:
  token:
  Token:
runs:
  using: composite
  steps: []
`,
		`4:9: invalid-field-type: expected a mapping at "inputs.token" in action metadata`,
		`5:3: duplicate-field: duplicate key "Token" at "inputs" in action metadata`,
	)
}

func TestActionManifestThatFailsToDecodeKeepsOnlyItsStructuralProblems(t *testing.T) {
	t.Parallel()
	requireStructuralProblems(t, `name: Example
description: Example action
outputs: invalid outputs
runs:
  using: docker
  image: Dockerfile
  args:
    - ${{ secrets.TOKEN }}
`,
		`3:10: invalid-field-type: expected a mapping at "outputs" in action metadata`,
	)
}

func TestActionManifestThatIsNoMappingNamesNoPath(t *testing.T) {
	t.Parallel()
	requireStructuralProblems(t, "false\n", `1:1: invalid-field-type: expected a mapping in action metadata`)
}

func TestActionManifestWithoutYAMLTreeHasNoStructuralProblems(t *testing.T) {
	t.Parallel()
	requireStructuralProblems(t, "name: [Example\n")
}

func TestActionManifestThatFailsToDecodeReportsItsMissingRunsKey(t *testing.T) {
	t.Parallel()
	requireStructuralProblems(t, "name: Example\ndescription: Example action\ninputs: invalid inputs\noutputs: invalid outputs\n",
		`3:9: invalid-field-type: expected a mapping at "inputs" in action metadata`,
		`4:10: invalid-field-type: expected a mapping at "outputs" in action metadata`,
		`1:1: missing-field: "runs" section is missing in action metadata`,
	)
}

func TestActionManifestWithARunsKeyWithoutValueHasItsRunsKey(t *testing.T) {
	t.Parallel()
	requireStructuralProblems(t, "name: Example\noutputs: invalid outputs\nruns:\n",
		`2:10: invalid-field-type: expected a mapping at "outputs" in action metadata`,
	)
}
