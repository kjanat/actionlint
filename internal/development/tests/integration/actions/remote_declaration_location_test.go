package actions_test

import (
	"fmt"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil"
	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/model/repository"
)

func TestRemoteActionDeclarationFindingsNameTheRemoteDocument(t *testing.T) {
	t.Parallel()
	const sha = "cccccccccccccccccccccccccccccccccccccccc"
	ref, err := actions.ParseReference("github.com", "example/declarations@"+sha)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := actions.NewIdentity(ref.Host(), ref.Repository(), repository.ID{}, sha, "")
	if err != nil {
		t.Fatal(err)
	}
	selection, err := actions.NewReferenceSelection(ref, identity, sha, actions.ObjectRoute(), "recorded-test-fixture")
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := actions.NewManifest(selection, []byte(strings.Join([]string{
		"name: declarations",
		"description: fixture",
		"branding:",
		"  icon: not-an-icon",
		"inputs:",
		"  1bad:",
		"    description: bad",
		"outputs:",
		"  result:",
		"    description: no value",
		"runs:",
		"  using: composite",
		"  steps: []",
		"",
	}, "\n")))
	if err != nil {
		t.Fatal(err)
	}
	source := fmt.Sprintf("on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: example/declarations@%s\n", sha)
	findings := testutil.WorkflowDiagnosticsWithOptions(t, source, "tools: {shellcheck: false, ruff: false}", checking.Options{RemoteActions: pinnedMetadataFixture{manifest}})
	document := "https://github.com/example/declarations/blob/" + sha + "/action.yml"
	want := map[string]sourcetext.Position{
		"action-branding/invalid-branding-icon": {Line: 4, Column: 9},
		"id/invalid-input-id":                   {Line: 6, Column: 3},
		"syntax-check/missing-field":            {Line: 9, Column: 3},
	}
	for _, finding := range findings {
		selector := finding.Rule + "/" + finding.Code
		position, declared := want[selector]
		if !declared {
			continue
		}
		if finding.Path != document || finding.Start.Line != position.Line || finding.Start.Column != position.Column {
			t.Errorf("%s at %s:%d:%d, want %s:%d:%d", selector, finding.Path, finding.Start.Line, finding.Start.Column, document, position.Line, position.Column)
		}
		delete(want, selector)
	}
	if len(want) != 0 {
		t.Fatalf("missing findings %v in %+v", want, findings)
	}
}
