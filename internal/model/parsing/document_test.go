package parsing

import (
	"path/filepath"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
)

func TestActionFactsDoNotBecomeWorkflowTraversalInputs(t *testing.T) {
	t.Parallel()
	source := []byte("name: test\ndescription: test\nruns:\n  using: composite\n  steps:\n    - run: echo ok\n      shell: bash\n")
	document := Action("/project/action.yml", source)
	if !document.CanAnalyze() || document.Metadata == nil || document.Workflow != nil {
		t.Fatalf("action entered workflow representation: %+v", document)
	}
	facts := document.Facts
	if facts == nil || len(facts.Jobs[""].Steps) != 1 {
		t.Fatal("action facts are missing")
	}
	refs := References("/project/action.yml", source, document, nil, filepath.Clean)
	steps := refs["/project/action.yml"].Steps
	if len(steps) != 1 || steps[0].Address != "runs.steps[0]" {
		t.Fatal("fact projections lost their action source identity")
	}
}

func TestReferenceIdentitiesPreserveSourceLookupPaths(t *testing.T) {
	t.Parallel()
	workflow := []byte("on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: ./action\n")
	action := []byte("name: test\ndescription: test\nruns:\n  using: composite\n  steps:\n    - run: echo ok\n      shell: bash\n")
	identify := func(path string) string { return "/physical/" + filepath.Base(path) }
	refs := References("/alias/ci.yml", workflow, Workflow(workflow),
		map[string][]byte{"/alias/action.yml": action}, identify)
	for _, path := range []string{"/alias/ci.yml", "/alias/action.yml"} {
		index, ok := refs[path]
		if !ok {
			t.Fatalf("caller source lookup path %q lost", path)
		}
		want := sourcetext.DocumentID(identify(path))
		if index.Document.Document != want {
			t.Fatalf("document identity = %q, want %q", index.Document.Document, want)
		}
		if len(index.Positions) == 0 {
			t.Fatalf("source %q has no node references", path)
		}
		for _, reference := range index.Positions {
			if reference.Document != want {
				t.Fatalf("node document identity = %q, want %q", reference.Document, want)
			}
		}
	}
}

func TestActionThatFailsToDecodeListsItsStructuralDefectsAndTheOtherDecodeErrors(t *testing.T) {
	t.Parallel()
	document := Action("action.yml", []byte("name: test\ninputs:\n  hello:\n    deprecationMessage:\n      this: value\noutputs: invalid outputs\n"))
	if document.CanAnalyze() || !document.StructureCheckedDespiteDecodeFailure() {
		t.Fatalf("decode failure was analyzed or its structure was left unchecked: %v", document.ParseError)
	}
	got := make([]string, 0, len(document.SyntaxErrors))
	for _, defect := range document.SyntaxErrors {
		got = append(got, defect.Error()+" "+string(defect.Code))
	}
	want := []string{
		`1:1: "runs" section is missing in action metadata [syntax-check] missing-field`,
		"5:7: could not parse as YAML: cannot construct !!map into string [syntax-check] yaml",
		`6:10: expected a mapping at "outputs" in action metadata [syntax-check] invalid-field-type`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("defects differ\n got: %q\nwant: %q", got, want)
	}
}

func TestActionWithYAMLSyntaxErrorKeepsItsParseError(t *testing.T) {
	t.Parallel()
	document := Action("action.yml", []byte("name: [test\n"))
	if document.StructureCheckedDespiteDecodeFailure() || len(document.SyntaxErrors) != 1 {
		t.Fatalf("YAML syntax error gained structural findings: %v", document.SyntaxErrors)
	}
}
