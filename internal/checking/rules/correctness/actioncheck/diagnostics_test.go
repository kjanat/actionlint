package actioncheck_test

import (
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/rules/correctness/actioncheck"
	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/applicability"
)

func TestActionDiagnosticCodes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source string
		want         []string
	}{
		{"runtime and file", "name: example\ndescription: example\nruns: {using: node20, main: missing.js}\n", []string{"action-runtime/runtime-deprecated", "missing-file/missing-file"}},
		{"replaced runtime", "name: example\ndescription: example\nruns: {using: node16}\n", []string{"action-runtime/runtime-deprecated", "syntax-check/missing-field"}},
		{"unsupported runtime", "name: example\ndescription: example\nruns: {using: invalid}\n", []string{"action-runtime/runtime-unsupported"}},
		{"composite shell", "name: example\ndescription: example\nruns: {using: composite, steps: [{run: echo ok}]}\n", []string{"shell-name/missing-shell"}},
		{"context", "name: example\ndescription: example\nruns: {using: composite, steps: [{run: 'echo ${{ secrets.TOKEN }}', shell: bash}]}\n", []string{"context-availability/expression-context"}},
		{"branding", "name: example\ndescription: example\nbranding: {icon: bad-icon, color: invalid}\nruns: {using: composite, steps: []}\n", []string{"action-branding/invalid-branding-color", "action-branding/invalid-branding-icon"}},
		{"schema type", "name: example\ndescription: example\nruns: {using: composite, steps: [{run: echo ok, shell: bash, continue-on-error: []}]}\n", []string{"syntax-check/invalid-field-type"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			meta, err := actionmeta.ParseActionMetadata("action.yml", []byte(tc.source))
			if err != nil {
				t.Fatal(err)
			}
			meta.Directory = t.TempDir()
			var codes []string
			for _, finding := range actioncheck.Standalone(meta, actionmeta.NewReferencedFiles(map[string]actionmeta.FileAvailability{"missing.js": actionmeta.FileMissing})) {
				if finding.Rule == "action" || finding.Code == "" || finding.Code == "action" {
					t.Fatalf("nonspecific action diagnostic: %+v", finding)
				}
				codes = append(codes, finding.Rule+"/"+finding.Code)
			}
			slices.Sort(codes)
			if !slices.Equal(codes, tc.want) {
				t.Fatalf("codes = %v, want %v", codes, tc.want)
			}
		})
	}
}

func TestMetadataCoercionReportsCoercionRule(t *testing.T) {
	t.Parallel()
	const expression = "${{ format('{0}', startsWith(true, 'TR')) }}"
	for _, tc := range []struct{ name, source string }{
		{"output value", "name: example\ndescription: example\noutputs:\n  value:\n    description: value\n    value: " + expression + "\nruns: {using: composite, steps: []}\n"},
		{"docker environment value", "name: example\ndescription: example\nruns:\n  using: docker\n  image: docker://alpine:3\n  env:\n    VALUE: " + expression + "\n"},
		{"docker environment key", "name: example\ndescription: example\nruns:\n  using: docker\n  image: docker://alpine:3\n  env:\n    \"" + expression + "\": value\n"},
		{"input default", "name: example\ndescription: example\ninputs:\n  value:\n    description: value\n    default: " + expression + "\nruns: {using: composite, steps: []}\n"},
		{"composite step", "name: example\ndescription: example\nruns:\n  using: composite\n  steps:\n    - name: " + expression + "\n      run: echo ok\n      shell: bash\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			meta, err := actionmeta.ParseActionMetadata("action.yml", []byte(tc.source))
			if err != nil {
				t.Fatal(err)
			}
			inspection := actionmeta.InspectDefinition([]byte(tc.source))
			if _, valid := inspection.Definition(); !valid || len(inspection.Problems()) != 0 {
				t.Fatalf("supported coercion invalidated the definition: %+v", inspection.Problems())
			}
			if findings := actioncheck.Standalone(meta, actionmeta.ReferencedFiles{}); len(findings) != 0 {
				t.Fatalf("supported coercion became an action error: %+v", findings)
			}
			findings := actioncheck.StandaloneWithAdvisories(meta, actionmeta.ReferencedFiles{}, actionmeta.LifecycleContext{})
			if len(findings) != 1 || findings[0].Rule != "coercion" || findings[0].Code != "coercion" || findings[0].Start.Line == 0 || findings[0].Start.Column == 0 {
				t.Fatalf("coercion problem lost its rule or source range: %+v", findings)
			}
		})
	}
}

func TestInputDefaultReportsUnknownProperty(t *testing.T) {
	t.Parallel()
	const source = "name: example\ndescription: example\ninputs:\n  autofix:\n    description: value\n    default: ${{ contains(github.workflow_names, 'autofix') }}\nruns: {using: composite, steps: []}\n"
	meta, err := actionmeta.ParseActionMetadata("action.yml", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	findings := actioncheck.Standalone(meta, actionmeta.ReferencedFiles{})
	if len(findings) != 1 {
		t.Fatalf("want one finding, got %+v", findings)
	}
	got := findings[0]
	if got.Rule != "expression-reference" || got.Code != "unknown-property" || got.Start.Line != 6 || got.Start.Column != 27 {
		t.Fatalf("unknown property finding has the wrong rule or position: %+v", got)
	}
	const want = `default value of input "autofix" in metadata of "example" action references an unknown property: property "workflow_names" is not defined in github`
	if got.Message != want {
		t.Fatalf("message = %q, want %q", got.Message, want)
	}
}

func TestInputDefaultAcceptsKnownProperties(t *testing.T) {
	t.Parallel()
	for _, expression := range []string{
		"${{ github.workflow }}",
		"${{ github.event.inputs.anything }}",
		"${{ matrix.os }}",
		"${{ job.status }}",
		"${{ runner.temp }}",
		"${{ strategy.job-index }}",
	} {
		t.Run(expression, func(t *testing.T) {
			t.Parallel()
			source := "name: example\ndescription: example\ninputs:\n  value:\n    description: value\n    default: " + expression + "\nruns: {using: composite, steps: []}\n"
			meta, err := actionmeta.ParseActionMetadata("action.yml", []byte(source))
			if err != nil {
				t.Fatal(err)
			}
			if findings := actioncheck.Standalone(meta, actionmeta.ReferencedFiles{}); len(findings) != 0 {
				t.Fatalf("known property reported: %+v", findings)
			}
		})
	}
}

func TestCompositeStepUnknownPropertyIsLeftToExpressionVisitor(t *testing.T) {
	t.Parallel()
	const source = "name: example\ndescription: example\nruns:\n  using: composite\n  steps:\n    - name: ${{ github.workflow_names }}\n      run: echo ok\n      shell: bash\n"
	meta, err := actionmeta.ParseActionMetadata("action.yml", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	if findings := actioncheck.Standalone(meta, actionmeta.ReferencedFiles{}); len(findings) != 0 {
		t.Fatalf("composite step property reported twice: %+v", findings)
	}
}

func TestFindingsShareManifestContent(t *testing.T) {
	t.Parallel()
	const source = "name: example\ndescription: example\nruns: {using: composite, steps: [{run: echo ok}, {run: echo ok, shell: bash, continue-on-error: []}]}\n"
	parsed, err := actionmeta.ParseActionMetadata("action.yml", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	findings := actioncheck.Standalone(parsed, actionmeta.NewReferencedFiles(nil))
	var codes []string
	for _, item := range findings {
		codes = append(codes, item.Code)
		if string(item.Source.Content) != source || &item.Source.Content[0] != &findings[0].Source.Content[0] {
			t.Fatalf("finding does not share the manifest buffer: %+v", item)
		}
	}
	slices.Sort(codes)
	if !slices.Equal(codes, []string{"invalid-field-type", "missing-shell"}) {
		t.Fatalf("fixture must report a step finding and a schema finding: %v", codes)
	}
	handBuilt := &actionmeta.Metadata{Name: "example", Description: "example", Runs: actionmeta.Runs{Using: "composite", Steps: []*actionmeta.CompositeStep{{}}}}
	findings = actioncheck.Standalone(handBuilt, actionmeta.NewReferencedFiles(nil))
	if len(findings) == 0 {
		t.Fatal("hand-built fixture reported no step finding")
	}
	for _, item := range findings {
		if item.Source.Content != nil {
			t.Fatalf("hand-built metadata finding has content: %+v", item)
		}
	}
}

func TestMisspelledStepKeyFindingKeepsStepOriginAndSafeFix(t *testing.T) {
	t.Parallel()
	const source = "name: example\ndescription: example\nruns:\n  using: composite\n  steps:\n    - id: build\n      name: Build\n      run: pwd\n      shell: bash\n      working-dir: /tmp\n"
	meta, err := actionmeta.ParseActionMetadata("action.yml", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	findings := actioncheck.Standalone(meta, actionmeta.NewReferencedFiles(nil))
	if len(findings) != 1 {
		t.Fatalf("findings = %+v", findings)
	}
	item := findings[0]
	if item.Rule != "syntax-check" || item.Code != "unexpected-field" || item.IgnoreOrigin == nil ||
		item.IgnoreOrigin.StepID != "build" || item.IgnoreOrigin.StepName != "Build" || len(item.Fixes) != 1 {
		t.Fatalf("finding = %+v, origin = %+v", item, item.IgnoreOrigin)
	}
	fix := item.Fixes[0]
	if fix.Applicability != applicability.Safe || len(fix.Edits) != 1 || fix.Edits[0].Replacement != "working-directory" ||
		fix.Edits[0].Start != (sourcetext.Position{Line: 10, Column: 7}) || fix.Edits[0].End != (sourcetext.Position{Line: 10, Column: 18}) {
		t.Fatalf("fix = %+v", fix)
	}
}

func TestMisspelledLooseKeyIsAdvisoryWithSuggestedFix(t *testing.T) {
	t.Parallel()
	const source = "name: example\ndescription: example\noutputz: {}\nruns: {using: composite, steps: []}\n"
	meta, err := actionmeta.ParseActionMetadata("action.yml", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	if findings := actioncheck.Standalone(meta, actionmeta.NewReferencedFiles(nil)); len(findings) != 0 {
		t.Fatalf("advisory reported without advisories: %+v", findings)
	}
	findings := actioncheck.StandaloneWithAdvisories(meta, actionmeta.NewReferencedFiles(nil), actionmeta.LifecycleContext{})
	if len(findings) != 1 || findings[0].Rule != "misspelled-action-metadata-key" || findings[0].Code != "misspelled-action-metadata-key" || len(findings[0].Fixes) != 1 {
		t.Fatalf("findings = %+v", findings)
	}
	fix := findings[0].Fixes[0]
	if fix.Applicability != applicability.Suggested || len(fix.Edits) != 1 || fix.Edits[0].Replacement != "outputs" ||
		fix.Edits[0].Start != (sourcetext.Position{Line: 3, Column: 1}) || fix.Edits[0].End != (sourcetext.Position{Line: 3, Column: 8}) {
		t.Fatalf("fix = %+v", fix)
	}
}
