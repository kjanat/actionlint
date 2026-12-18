package reusableworkflows

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/capture"
	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/capturefixture"
)

func TestResolvedWorkflowLookupNeverLoadsAndDetachesMetadata(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	reads := map[string]int{}
	store, err := capture.New(t.Context(), nil, func(_ context.Context, path string) ([]byte, error) {
		name := filepath.Base(path)
		reads[name]++
		switch name {
		case "outer.yml":
			return []byte("on: workflow_call\njobs: {nested: {uses: ./.github/workflows/inner.yml}}\n"), nil
		case "inner.yml":
			return []byte("on: workflow_call\njobs: {cycle: {uses: $/.github/workflows/outer.yml}}\n"), nil
		default:
			return nil, os.ErrNotExist
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	capturefixture.CloseCaptures(t, store)
	cache := NewMetadataCache(root, nil)
	cache.SetSources(t.Context(), store, root)
	resolved := cache.Resolved()
	if metadata, err := resolved.LookupForCall("./.github/workflows/outer.yml"); metadata != nil || err != nil || len(reads) != 0 {
		t.Fatalf("a lookup started acquisition: present=%t reads=%v error=%v", metadata != nil, reads, err)
	}
	if err := cache.LoadCalls(t.Context(), []string{"./.github/workflows/outer.yml", "$/.github/workflows/outer.yml"}); err != nil {
		t.Fatal(err)
	}
	metadata, err := resolved.LookupForCall("$/.github/workflows/outer.yml")
	if err != nil || metadata == nil || metadata.JobCacheAccess["nested"].Uses != "./.github/workflows/inner.yml" {
		t.Fatalf("prepared definition is unavailable: metadata=%v error=%v", metadata, err)
	}
	again, err := resolved.LookupForCall("./.github/workflows/outer.yml")
	if err != nil || again == nil || again.JobCacheAccess["nested"].Uses != "./.github/workflows/inner.yml" {
		t.Fatal("lookup lost the cached definition")
	}
	if metadata, err := resolved.LookupForCall("./.github/workflows/missing.yml"); metadata != nil || err != nil {
		t.Fatalf("unknown metadata produced a definition: present=%t error=%v", metadata != nil, err)
	}
	if len(reads) != 2 || reads["outer.yml"] != 1 || reads["inner.yml"] != 1 {
		t.Fatalf("repeated references, cycles or lookups caused extra reads: %v", reads)
	}
}

func TestInvalidWorkflowMetadataRejectsQuarantinedCapture(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store, err := capture.New(t.Context(), nil, func(context.Context, string) ([]byte, error) {
		return []byte("on: [broken\n"), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	capturefixture.CloseCaptures(t, store)
	cache := NewMetadataCache(root, nil)
	cache.SetSources(t.Context(), store, root)
	if _, err := cache.LoadForCall(t.Context(), "./.github/workflows/broken.yml"); err == nil {
		t.Fatal("broken metadata was accepted")
	}
	captured, err := store.Read(t.Context(), filepath.Join(root, ".github", "workflows", "broken.yml"), sourcetext.YAML)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Quarantine(captured, "conflicting declaration kinds"); err == nil {
		t.Fatal("source quarantine did not report a conflict")
	}
	_, err = cache.Resolved().LookupForCall("./.github/workflows/broken.yml")
	if _, quarantined := errors.AsType[capture.ConflictError](err); !quarantined {
		t.Fatalf("invalid metadata survived source quarantine: %v", err)
	}
}

func TestLookupForCallHasNoDefinitionForAFileOutsideTheWorkflowsDirectory(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	var filesRead []string
	store, err := capture.New(t.Context(), nil, func(_ context.Context, path string) ([]byte, error) {
		filesRead = append(filesRead, filepath.Base(path))
		return []byte("on: {workflow_call: {inputs: {count: {type: number}}}}\njobs: {test: {runs-on: ubuntu-latest, steps: [{run: echo}]}}\n"), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	capturefixture.CloseCaptures(t, store)
	cache := NewMetadataCache(root, nil)
	cache.SetSources(t.Context(), store, root)
	calls := []string{"./.github/workflows/inside.yml", "./workflows/outside.yml", "$/outside.yml", "./.github/workflows/nested/outside.yml"}
	if err := cache.LoadCalls(t.Context(), calls); err != nil {
		t.Fatal(err)
	}
	resolved := cache.Resolved()
	if metadata, err := resolved.LookupForCall(calls[0]); err != nil || metadata == nil || len(metadata.Inputs) != 1 {
		t.Fatalf("definition in the workflows directory is unavailable: metadata=%v error=%v", metadata, err)
	}
	for _, outside := range calls[1:] {
		if metadata, err := resolved.LookupForCall(outside); metadata != nil || err != nil {
			t.Fatalf("%s produced a definition: present=%t error=%v", outside, metadata != nil, err)
		}
	}
	if !slices.Equal(filesRead, []string{"inside.yml"}) {
		t.Fatalf("files read: %v", filesRead)
	}
}

func TestSourceForCallHasNoFileOutsideTheWorkflowsDirectory(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store, err := capture.New(t.Context(), nil, func(context.Context, string) ([]byte, error) {
		return []byte("on: workflow_call\njobs: {test: {runs-on: ubuntu-latest, steps: [{run: echo}]}}\n"), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	capturefixture.CloseCaptures(t, store)
	cache := NewMetadataCache(root, nil)
	cache.SetSources(t.Context(), store, root)
	for _, spec := range []string{"./.github/workflows/inside.yml", "./workflows/outside.yml"} {
		if _, err := cache.LoadForCall(t.Context(), spec); err != nil {
			t.Fatal(err)
		}
	}
	resolved := cache.Resolved()
	if _, found := resolved.SourceForCall("./.github/workflows/inside.yml"); !found {
		t.Fatal("file in the workflows directory is unavailable")
	}
	if source, found := resolved.SourceForCall("./workflows/outside.yml"); found {
		t.Fatalf("outside call produced a file: %s", source.Path)
	}
}
