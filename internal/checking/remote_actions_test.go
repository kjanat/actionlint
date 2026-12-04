package checking

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
	"actionlint.kjanat.dev/v2/internal/model/repository"
)

type manifestProvider func(context.Context, actions.Reference) (actions.Manifest, error)

func (p manifestProvider) Lookup(ctx context.Context, reference actions.Reference) (actions.Manifest, error) {
	return p(ctx, reference)
}

func TestRemoteMetadataIsSharedByInputsAndOutputs(t *testing.T) {
	t.Parallel()
	identity, err := actions.NewIdentity("github.com", "example/action", repository.ID{}, strings.Repeat("a", 40), "")
	if err != nil {
		t.Fatal(err)
	}
	reference, err := actions.ParseReference("github.com", "example/action@v1")
	if err != nil {
		t.Fatal(err)
	}
	route, err := actions.RefRoute("refs/tags/v1")
	if err != nil {
		t.Fatal(err)
	}
	selection, err := actions.NewReferenceSelection(reference, identity, strings.Repeat("a", 40), route, "test-observation")
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := actions.NewManifest(selection, []byte("name: test\ndescription: test\ninputs:\n  token: {description: token}\noutputs:\n  result: {description: result, value: ok}\nruns: {using: composite, steps: []}\n"))
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	provider := manifestProvider(func(_ context.Context, reference actions.Reference) (actions.Manifest, error) {
		calls.Add(1)
		if reference.Repository() != "example/action" || reference.Ref() != "v1" {
			t.Errorf("unexpected reference: %+v", reference)
		}
		return manifest, nil
	})
	root := t.TempDir()
	result, err := Analyze(t.Context(), Options{WorkingDir: root, RemoteActions: provider}, []workspace.InputFile{{Path: "ci.yml", Project: workspace.Identity(root), Content: []byte(`on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: example/action@v1
        id: action
        with: {unlisted-input: true}
      - run: echo "$RESULT"
        env: {RESULT: '${{ steps.action.outputs.unlisted }}'}
permissions: {}
`)}})
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("input and output checks fetched separately: %d", calls.Load())
	}
	if len(result.Diagnostics) != 2 {
		t.Fatalf("metadata validation lost: %+v", result.Diagnostics)
	}
	seen := map[string]bool{}
	for _, diagnostic := range result.Diagnostics {
		seen[diagnostic.Rule] = true
	}
	if !seen["unknown-input"] || !seen["expression-reference"] {
		t.Fatalf("metadata did not reach both consumers: %+v", result.Diagnostics)
	}
}

func TestRemoteMetadataIsUnavailableWithoutProvider(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	result, err := Analyze(t.Context(), Options{WorkingDir: root}, []workspace.InputFile{{Path: "ci.yml", Project: workspace.Identity(root), Content: []byte(`on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
        id: checkout
        with: {unlisted-input: true}
      - run: echo "$RESULT"
        env: {RESULT: '${{ steps.checkout.outputs.unlisted }}'}
permissions: {}
`)}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Diagnostics) != 0 {
		t.Fatalf("unfetched metadata produced findings: %+v", result.Diagnostics)
	}
}

func TestRemoteMetadataFailuresUseSemanticRules(t *testing.T) {
	t.Parallel()
	identity, err := actions.NewIdentity("github.com", "example/action", repository.ID{}, strings.Repeat("a", 40), "")
	if err != nil {
		t.Fatal(err)
	}
	reference, err := actions.ParseReference("github.com", "example/action@v1")
	if err != nil {
		t.Fatal(err)
	}
	route, err := actions.RefRoute("refs/tags/v1")
	if err != nil {
		t.Fatal(err)
	}
	selection, err := actions.NewReferenceSelection(reference, identity, strings.Repeat("a", 40), route, "test-observation")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ name, content, rule, code string }{
		{"parse", "name: [", "syntax-check", "metadata-parse"},
		{"field shape", "name: test\ndescription: test\nruns: {using: composite, steps: [{run: echo ok, shell: bash, continue-on-error: []}]}\n", "syntax-check", "invalid-field-type"},
		{"expression context", "name: test\ndescription: test\ninputs: {value: {default: '${{ secrets.TOKEN }}'}}\nruns: {using: composite, steps: []}\n", "context-availability", "expression-context"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			manifest, err := actions.NewManifest(selection, []byte(test.content))
			if err != nil {
				t.Fatal(err)
			}
			provider := manifestProvider(func(context.Context, actions.Reference) (actions.Manifest, error) { return manifest, nil })
			root := t.TempDir()
			result, err := Analyze(t.Context(), Options{WorkingDir: root, RemoteActions: provider}, []workspace.InputFile{{Path: "ci.yml", Project: workspace.Identity(root), Content: []byte("on: push\npermissions: {}\njobs: {test: {runs-on: ubuntu-latest, steps: [{uses: example/action@v1}]}}\n")}})
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Diagnostics) != 1 || result.Diagnostics[0].Rule != test.rule || result.Diagnostics[0].Code != test.code {
				t.Fatalf("remote metadata problem lost its rule or code: %+v", result.Diagnostics)
			}
		})
	}
}
