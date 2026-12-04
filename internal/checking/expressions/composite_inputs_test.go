package expressions

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking/workflowvisit"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/capturefixture/declarations"
	"actionlint.kjanat.dev/v2/internal/model/calls/invocation"
	"actionlint.kjanat.dev/v2/internal/model/parsing"
)

func compositeActionFindings(t *testing.T, source string) []string {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, "action.yml")
	content := []byte(source)
	_, _, registry := declarations.NewCapturedSnapshots(t, root)
	snapshot, err := registry.Document(path, content, parsing.Action(path, content))
	if err != nil {
		t.Fatal(err)
	}
	body, available := snapshot.ActionView()
	if !available {
		t.Fatal("composite body is unavailable")
	}
	builder, err := invocation.NewBuilder(invocation.EntryAction, snapshot.Reference(), invocation.DefaultBudget())
	if err != nil {
		t.Fatal(err)
	}
	rule := NewExpressionRule(t.Context(), Rule.Base(), nil, nil, nil, nil)
	context := builder.RootContext()
	if err := rule.EnterInvocation(workflowvisit.Invocation{Context: context, Source: snapshot, Path: path}); err != nil {
		t.Fatal(err)
	}
	for step := range body.Steps() {
		if err := rule.VisitInvocationStep(step); err != nil {
			t.Fatal(err)
		}
	}
	if err := rule.LeaveInvocation(context); err != nil {
		t.Fatal(err)
	}
	var findings []string
	for _, finding := range rule.Errs() {
		findings = append(findings, fmt.Sprintf("%d:%d %s/%s", finding.Start.Line, finding.Start.Column, finding.Rule, finding.Code))
	}
	return findings
}

func TestCompositeExpressionsUseDeclaredActionInputs(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, inputs string
		want         []string
	}{
		{"declared", "inputs:\n  Known: {description: d}\n", []string{"14:19 expression-reference/unknown-property", "6:38 expression-reference/unknown-property"}},
		{"absent", "", []string{"12:19 expression-reference/unknown-property", "13:20 expression-reference/unknown-property", "4:38 expression-reference/unknown-property", "5:39 expression-reference/unknown-property"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			source := "name: probe\ndescription: probe\n" + test.inputs +
				"outputs:\n" +
				"  typo: {description: d, value: '${{ inputs.__unknown_probe }}'}\n" +
				"  known: {description: d, value: '${{ inputs.known }}'}\n" +
				"runs:\n  using: composite\n  steps:\n" +
				"    - shell: bash\n      run: echo ok\n      env:\n" +
				"        TYPO: ${{ inputs.__unknown_probe }}\n" +
				"        KNOWN: ${{ inputs.KNOWN }}\n"
			got := compositeActionFindings(t, source)
			slices.Sort(got)
			if !slices.Equal(got, test.want) {
				t.Fatalf("findings = %q, want %q", got, test.want)
			}
		})
	}
}
