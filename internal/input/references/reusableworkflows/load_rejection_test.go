package reusableworkflows

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/capture"
	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/capturefixture"
	"actionlint.kjanat.dev/v2/internal/model/parsing"
)

const (
	calleeGitHubRejectsAtLoad = "on:\n  workflow_call:\n    outputs:\n      version:\n        value: ${{ outputs.version }}\njobs: {test: {runs-on: ubuntu-latest, steps: [{run: echo ok}]}}\n"
	calleeGitHubLoads         = "on:\n  workflow_call:\n    outputs:\n      version:\n        value: ${{ jobs.test.outputs.version }}\njobs: {test: {runs-on: ubuntu-latest, steps: [{run: echo ok}]}}\n"
)

var rejectionOfTheTestCheck = LoadRejection{Line: 5, Column: 20, Message: `undefined variable "outputs"`}

func rejectingOutputsContext(content []byte) (LoadRejection, bool, error) {
	return rejectionOfTheTestCheck, bytes.Contains(content, []byte("${{ outputs.version }}")), nil
}

var errUnfinishedLoadCheck = errors.New("load check did not finish")

func unfinishedLoadCheck([]byte) (LoadRejection, bool, error) {
	return LoadRejection{}, false, errUnfinishedLoadCheck
}

func capturedWorkflowCacheOverFiles(t *testing.T, files map[string]string) (*MetadataCache, *capture.Store) {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	store, err := capture.New(t.Context(), nil, func(_ context.Context, path string) ([]byte, error) {
		return os.ReadFile(filepath.FromSlash(path))
	})
	if err != nil {
		t.Fatal(err)
	}
	capturefixture.CloseCaptures(t, store)
	cache := NewMetadataCache(root, nil)
	cache.SetSources(t.Context(), store, root)
	cache.SetLoadCheck(rejectingOutputsContext)
	return cache, store
}

func TestLocalCalleeRejectedAtLoadKeepsItsMetadata(t *testing.T) {
	t.Parallel()
	cache, _ := capturedWorkflowCacheOverFiles(t, map[string]string{".github/workflows/callee.yml": calleeGitHubRejectsAtLoad})
	for _, spec := range []string{"./.github/workflows/callee.yml", "$/.github/workflows/callee.yml"} {
		metadata, err := cache.LoadForCall(t.Context(), spec)
		if err != nil || metadata == nil || metadata.Outputs["version"].Name != "version" {
			t.Fatalf("%s: metadata=%+v error=%v, want the declared output", spec, metadata, err)
		}
		rejection, rejected := cache.Resolved().RejectionAtLoad(spec)
		if !rejected || rejection != rejectionOfTheTestCheck {
			t.Fatalf("%s: rejection=%+v rejected=%v, want %+v", spec, rejection, rejected, rejectionOfTheTestCheck)
		}
	}
}

func TestLocalCalleeThatGitHubLoadsHasNoRejection(t *testing.T) {
	t.Parallel()
	cache, _ := capturedWorkflowCacheOverFiles(t, map[string]string{".github/workflows/callee.yml": calleeGitHubLoads})
	const spec = "./.github/workflows/callee.yml"
	if metadata, err := cache.LoadForCall(t.Context(), spec); err != nil || metadata == nil {
		t.Fatalf("metadata=%+v error=%v", metadata, err)
	}
	if rejection, rejected := cache.Resolved().RejectionAtLoad(spec); rejected {
		t.Fatalf("rejection=%+v, want none", rejection)
	}
}

func TestCalleeIsNotCheckedWithoutALoadCheck(t *testing.T) {
	t.Parallel()
	cache, _ := capturedWorkflowCacheOverFiles(t, map[string]string{".github/workflows/callee.yml": calleeGitHubRejectsAtLoad})
	cache.SetLoadCheck(nil)
	const spec = "./.github/workflows/callee.yml"
	if metadata, err := cache.LoadForCall(t.Context(), spec); err != nil || metadata == nil {
		t.Fatalf("metadata=%+v error=%v", metadata, err)
	}
	if rejection, rejected := cache.Resolved().RejectionAtLoad(spec); rejected {
		t.Fatalf("rejection=%+v, want none", rejection)
	}
}

func TestCalleeOutsideTheWorkflowsDirectoryHasNoRejection(t *testing.T) {
	t.Parallel()
	cache, _ := capturedWorkflowCacheOverFiles(t, map[string]string{"workflows/callee.yml": calleeGitHubRejectsAtLoad})
	if rejection, rejected := cache.Resolved().RejectionAtLoad("./workflows/callee.yml"); rejected {
		t.Fatalf("rejection=%+v, want none", rejection)
	}
}

func TestCalleeWithoutAcquiredSourceHasNoRejection(t *testing.T) {
	t.Parallel()
	var unresolved *ResolvedWorkflows
	if rejection, rejected := unresolved.RejectionAtLoad("./.github/workflows/callee.yml"); rejected {
		t.Fatalf("nil workflows: rejection=%+v, want none", rejection)
	}
	if rejection, rejected := NewMetadataCache(t.TempDir(), nil).Resolved().RejectionAtLoad("example/workflows/.github/workflows/build.yml@v1"); rejected {
		t.Fatalf("no remote: rejection=%+v, want none", rejection)
	}
}

func TestSeededCalleeRejectedAtLoad(t *testing.T) {
	t.Parallel()
	cache, store := capturedWorkflowCacheOverFiles(t, map[string]string{".github/workflows/callee.yml": calleeGitHubRejectsAtLoad})
	path := filepath.Join(cache.sourceRoot, ".github", "workflows", "callee.yml")
	captured, err := store.Read(t.Context(), path, sourcetext.YAML)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := parsing.NewSourceSnapshots(store)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := registry.Admit(captured, parsing.Workflow(captured.Bytes()).Parsed)
	if err != nil {
		t.Fatal(err)
	}
	if err := cache.Seed(snapshot); err != nil {
		t.Fatal(err)
	}
	rejection, rejected := cache.Resolved().RejectionAtLoad("./.github/workflows/callee.yml")
	if !rejected || rejection != rejectionOfTheTestCheck {
		t.Fatalf("rejection=%+v rejected=%v, want %+v", rejection, rejected, rejectionOfTheTestCheck)
	}
}

func TestRemoteCalleeRejectedAtLoad(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, content string
		rejected      bool
	}{
		{"rejected", calleeGitHubRejectsAtLoad, true},
		{"loaded", calleeGitHubLoads, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			const spec = "example/workflows/.github/workflows/build.yml@v1"
			remote := NewRemote(workflowProviderFunc(func(_ context.Context, got string) (RemoteFile, error) {
				return NewRemoteFile(got, strings.Repeat("a", 40), []byte(tc.content))
			}))
			remote.SetLoadCheck(rejectingOutputsContext)
			cache := NewMetadataCache("", nil)
			cache.SetRemote(remote)
			if err := cache.LoadCalls(t.Context(), []string{spec}); err != nil {
				t.Fatal(err)
			}
			if metadata, err := cache.Resolved().LookupForCall(spec); err != nil || metadata == nil {
				t.Fatalf("metadata=%+v error=%v", metadata, err)
			}
			rejection, rejected := cache.Resolved().RejectionAtLoad(spec)
			if rejected != tc.rejected || tc.rejected && rejection != rejectionOfTheTestCheck {
				t.Fatalf("rejection=%+v rejected=%v, want rejected=%v", rejection, rejected, tc.rejected)
			}
		})
	}
}

func TestUnfinishedLoadCheckFailsTheLocalLookup(t *testing.T) {
	t.Parallel()
	cache, _ := capturedWorkflowCacheOverFiles(t, map[string]string{".github/workflows/callee.yml": calleeGitHubLoads})
	cache.SetLoadCheck(unfinishedLoadCheck)
	if metadata, err := cache.LoadForCall(t.Context(), "./.github/workflows/callee.yml"); metadata != nil || !errors.Is(err, errUnfinishedLoadCheck) {
		t.Fatalf("metadata=%+v error=%v, want the error of the check", metadata, err)
	}
}

func TestUnfinishedLoadCheckFailsTheSeed(t *testing.T) {
	t.Parallel()
	cache, store := capturedWorkflowCacheOverFiles(t, map[string]string{".github/workflows/callee.yml": calleeGitHubLoads})
	cache.SetLoadCheck(unfinishedLoadCheck)
	captured, err := store.Read(t.Context(), filepath.Join(cache.sourceRoot, ".github", "workflows", "callee.yml"), sourcetext.YAML)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := parsing.NewSourceSnapshots(store)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := registry.Admit(captured, parsing.Workflow(captured.Bytes()).Parsed)
	if err != nil {
		t.Fatal(err)
	}
	if err := cache.Seed(snapshot); !errors.Is(err, errUnfinishedLoadCheck) {
		t.Fatalf("seed error=%v, want the error of the check", err)
	}
}

func TestUnfinishedLoadCheckFailsTheRemoteLookup(t *testing.T) {
	t.Parallel()
	const spec = "example/workflows/.github/workflows/build.yml@v1"
	remote := NewRemote(workflowProviderFunc(func(_ context.Context, got string) (RemoteFile, error) {
		return NewRemoteFile(got, strings.Repeat("a", 40), []byte(calleeGitHubLoads))
	}))
	remote.SetLoadCheck(unfinishedLoadCheck)
	// The remote store keeps the message of a failure, and drops its type.
	if metadata, err := remote.LoadWorkflowMetadata(t.Context(), spec); metadata != nil || err == nil || err.Error() != errUnfinishedLoadCheck.Error() {
		t.Fatalf("metadata=%+v error=%v, want the error of the check", metadata, err)
	}
}
