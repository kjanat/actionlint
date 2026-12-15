package actionmeta

import (
	"fmt"
	"slices"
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
