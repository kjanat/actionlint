package localactions

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/model/workflows/execution"
)

func TestLocalActionSourceMappings(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	first := writeFixture(t, root, "source/action.yml", "name: Source\ndescription: Source\ninputs:\n  token:\n    description: Token\n    required: true\noutputs:\n  result:\n    description: Result\nruns:\n  using: composite\n  steps:\n    - run: echo test\n      shell: bash\n")
	writeFixture(t, root, "other/action.yml", "name: Other\ndescription: Other\nruns: {using: composite, steps: []}\n")
	base := newCapturedActionCache(t, root, nil)
	view := &Resolver{base: base, sourceMappings: map[string]string{"./generated": "./source"}}
	for _, spec := range []string{"./generated", "$/generated", "./generated/../generated"} {
		meta, _, err := view.FindMetadata(spec)
		if err != nil || meta == nil {
			t.Fatalf("%s: %v, %v", spec, meta, err)
		}
		_, hasInput := meta.Inputs["token"]
		_, hasOutput := meta.Outputs["result"]
		if meta.Path() != first || !meta.SourceMapped || !hasInput || !hasOutput {
			t.Fatalf("wrong mapped metadata: %+v", meta)
		}
		if _, ok := view.Sources()[first]; !ok {
			t.Fatal("source manifest not recorded")
		}
		documents := view.SourceDocuments()
		document, ok := documents[first]
		if !ok || document.Path() != first || len(documents) != 1 {
			t.Fatalf("mapped source provenance is missing or duplicated: %#v", documents)
		}
	}
	sourceDocument := view.SourceDocuments()[first]
	content := sourceDocument.Content()
	content[0] = 'X'
	if got := string(view.SourceDocuments()[first].Content()); !strings.HasPrefix(got, "name: Source\n") {
		t.Fatalf("mutating returned source bytes changed cached revision: %q", got)
	}
	second := &Resolver{base: base, sourceMappings: map[string]string{"./generated": "./other"}}
	meta, _, err := second.FindMetadata("./generated")
	if err != nil || meta.Name != "Other" {
		t.Fatalf("mapping leaked between views: %+v %v", meta, err)
	}
	plain, _, err := base.FindMetadata("./source")
	if err != nil || plain.SourceMapped {
		t.Fatalf("base metadata changed: %+v %v", plain, err)
	}
	if _, _, err := base.FindMetadata("./generated"); err == nil {
		t.Fatal("mapping leaked into base")
	}
	if _, _, err := view.FindMetadata("./generated/nested"); err == nil {
		t.Fatal("mapping unexpectedly matched a child directory")
	}
	view.setCheckout(execution.Directory{Kind: execution.DirectoryKnown, Path: "checkout"})
	if _, _, err := view.FindMetadata("./checkout/generated"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := view.FindMetadata("$/generated"); err != nil {
		t.Fatal(err)
	}
	view.restoreCheckout(execution.NewCheckoutPlacement(execution.Checkout{Directory: execution.Directory{Kind: execution.DirectoryKnown, Path: "."}, Foreign: true}, execution.CheckoutPlacement{}))
	if meta, _, err := view.FindMetadata("./generated"); err != nil || meta != nil {
		t.Fatalf("mapping resolved a foreign checkout: %+v %v", meta, err)
	}
}

func TestLocalActionSourceSymlink(t *testing.T) {
	t.Parallel()
	root, outside := t.TempDir(), t.TempDir()
	writeFixture(t, outside, "action.yml", "name: Outside\n")
	if err := os.Symlink(outside, filepath.Join(root, "source")); err != nil {
		t.Skip(err)
	}
	view := &Resolver{base: newCapturedActionCache(t, root, nil), sourceMappings: map[string]string{"./generated": "./source"}}
	if _, _, err := view.FindMetadata("./generated"); err == nil || !strings.Contains(err.Error(), "outside the repository") {
		t.Fatalf("got %v", err)
	}
	if err := os.Mkdir(filepath.Join(root, "manifest"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "action.yml"), filepath.Join(root, "manifest", "action.yml")); err != nil {
		t.Fatal(err)
	}
	view.sourceMappings["./generated"] = "./manifest"
	if _, _, err := view.FindMetadata("./generated"); err == nil || !strings.Contains(err.Error(), "outside the repository") {
		t.Fatalf("got %v", err)
	}
}

func TestLocalActionSourceCaseInsensitive(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFixture(t, root, "Source/action.yml", "name: Source\ndescription: Source\nruns: {using: composite, steps: []}\n")
	view := &Resolver{base: newCapturedActionCache(t, root, nil), sourceMappings: map[string]string{"./generated": "./source"}, caseInsensitive: true}
	if meta, _, err := view.FindMetadata("./GENERATED"); err != nil || meta == nil {
		t.Fatalf("%+v %v", meta, err)
	}
	view.sourceMappings["./Generated"] = "./Source"
	if _, _, err := view.FindMetadata("./GENERATED"); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("got %v", err)
	}
}

func TestLocalActionUnknownCheckoutMissingMetadata(t *testing.T) {
	t.Parallel()
	for _, folded := range []bool{false, true} {
		root := t.TempDir()
		writeFixture(t, root, "present/action.yml", "name: present\ndescription: present\nruns: {using: composite, steps: []}\n")
		view := &Resolver{base: newCapturedActionCache(t, root, nil), caseInsensitive: folded}
		view.setCheckout(execution.Directory{Kind: execution.DirectoryUnknown})
		for range 2 {
			if meta, _, err := view.FindMetadata("./private/action"); err != nil || meta != nil {
				t.Fatalf("unknown checkout: %+v %v", meta, err)
			}
		}
		if meta, _, err := view.FindMetadata("./present"); err != nil || meta == nil {
			t.Fatalf("lost best-effort metadata: %+v %v", meta, err)
		}
		if _, _, err := view.FindMetadata("$/private/action"); err == nil {
			t.Fatal("self repository missing metadata must be reported")
		}
		view.sourceMappings = map[string]string{"./private/action": "./absent-source"}
		if _, _, err := view.FindMetadata("./private/action"); err == nil {
			t.Fatal("explicit missing source must be reported")
		}
		view.sourceMappings = nil
		view.setCheckout(execution.Directory{Kind: execution.DirectoryKnown})
		if _, _, err := view.FindMetadata("./private/action"); err == nil {
			t.Fatal("known checkout missing metadata must be reported")
		}
	}
}

func TestMissingLocalActionMappedSourceDiagnostic(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, uses, alias, source string
		fixtures                  []string
		want                      string
	}{
		{
			"absent source", "./generated", "./generated", "./absent-source", nil,
			`source mapping for local action "./generated": local action "./absent-source" has no action.yml, action.yaml, Dockerfile or dockerfile; map "./generated" to the checked-in directory that holds its action.yml`,
		},
		{
			"source without manifest", "./generated", "./generated", "./src",
			[]string{"src/main.ts"},
			`source mapping for local action "./generated": local action "./src" has no action.yml, action.yaml, Dockerfile or dockerfile; map "./generated" to the checked-in directory that holds its action.yml`,
		},
		{
			"repository root with its own manifest", "$/", "./", "./src",
			[]string{"action.yml", "src/main.ts"},
			`source mapping for local action "./": local action "./src" has no action.yml, action.yaml, Dockerfile or dockerfile; delete this mapping to read "./action.yml"`,
		},
		{
			"absent build output with its own manifest", "./", "./", "./dist",
			[]string{"action.yml"},
			`source mapping for local action "./": local action "./dist" has no action.yml, action.yaml, Dockerfile or dockerfile; delete this mapping to read "./action.yml"`,
		},
		{
			"directory with its own yaml manifest", "./action/", "./action", "./src",
			[]string{"action/action.yaml", "src/main.ts"},
			`source mapping for local action "./action/": local action "./src" has no action.yml, action.yaml, Dockerfile or dockerfile; delete this mapping to read "./action/action.yaml"`,
		},
	} {
		for _, folded := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s folded=%t", tc.name, folded), func(t *testing.T) {
				t.Parallel()
				root := t.TempDir()
				for _, fixture := range tc.fixtures {
					writeFixture(t, root, fixture, "name: fixture\ndescription: fixture\nruns: {using: composite, steps: []}\n")
				}
				view := &Resolver{base: newCapturedActionCache(t, root, nil), sourceMappings: map[string]string{tc.alias: tc.source}, caseInsensitive: folded}
				_, _, err := view.FindMetadata(tc.uses)
				if _, missing := errors.AsType[UnresolvedError](err); !missing {
					t.Fatalf("expected missing-local-action: %v", err)
				}
				if err.Error() != tc.want {
					t.Fatalf("got %q; want %q", err, tc.want)
				}
			})
		}
	}
}
