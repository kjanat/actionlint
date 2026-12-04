package actionmeta

import (
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
)

func TestValidationLocatesStepKeyIndependentlyOfDecodedOrder(t *testing.T) {
	t.Parallel()
	const source = "name: Test\ndescription: Test\nruns:\n  using: composite\n  steps:\n    - run: pwd\n      working-dir: /tmp\n      shell: bash\n      name: Test\n"
	meta, err := ParseActionMetadata("action.yml", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(meta.Runs.Steps[0].Keys)
	problems := Validate(meta).Problems
	if len(problems) != 1 {
		t.Fatalf("problems = %+v", problems)
	}
	p := problems[0]
	if p.Code != CodeUnexpectedField || p.StepIndex == nil || *p.StepIndex != 0 || p.Replacement == nil ||
		p.Replacement.Text != "working-directory" || p.Replacement.Start.Line != 7 ||
		p.Replacement.Start.Column != 7 || p.Replacement.End.Column != 18 {
		t.Fatalf("problem = %+v, edit = %+v", p, p.Replacement)
	}
}

func TestValidationHintsStepKeyWithoutSourceNode(t *testing.T) {
	t.Parallel()
	position := sourcetext.Position{Line: 6, Column: 7}
	meta := &Metadata{Name: "Test", Description: "Test", Runs: Runs{Using: "composite", Steps: []*CompositeStep{{
		Position: position, IsMapping: true, Keys: []string{"run", "shell", "working-dir"},
	}}}}
	problems := Validate(meta).Problems
	if len(problems) != 1 || problems[0].Replacement != nil || problems[0].Start != position ||
		problems[0].Message != `"runs.steps[0]" in metadata of "Test" action has unexpected key "working-dir". did you mean "working-directory"?` {
		t.Fatalf("problems = %+v", problems)
	}
}
