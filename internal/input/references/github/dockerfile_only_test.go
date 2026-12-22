package github

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"actionlint.kjanat.dev/v2/internal/base/sha256hex"
	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/integrations/network"
	"actionlint.kjanat.dev/v2/internal/model/availability"
	"actionlint.kjanat.dev/v2/internal/model/repository"
)

func seedLegacyDockerfileCache(t *testing.T, client *GitHub, ref actions.Reference, object string) {
	t.Helper()
	// Earlier builds wrote an empty Dockerfile record in the shared v2 YAML slot.
	record := cacheRecord{
		Version: cacheVersion, Host: ref.Host(), Repository: ref.Repository(), RepositoryID: knownRepositoryID(t, 42),
		Commit: sha, Directory: ref.Directory(), ObservedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Filename: "Dockerfile", SHA256: sha256hex.Digest(nil),
	}
	write := func(key string) {
		t.Helper()
		bucket := client.bucket(ref, key)
		if err := os.MkdirAll(bucket, 0o700); err != nil {
			t.Fatal(err)
		}
		writeCacheFixture(t, filepath.Join(bucket, cacheFilename), record)
	}
	write(sha)
	if ref.Ref() == tagObject {
		record.TagObject = tagObject
		write(tagObject)
	}
	if ref.Ref() == "v1" {
		path := client.namedCachePath(ref)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		writeCacheFixture(t, path, cachedRef{Name: ref.Ref(), Commit: sha, Object: object, Ref: "refs/tags/v1", RepositoryID: record.RepositoryID})
	}
}

func writeCacheFixture(t *testing.T, path string, record any) {
	t.Helper()
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertDockerfileEvidenceCache(t *testing.T, client *GitHub, request actions.Reference, object string, legacyCache bool) {
	t.Helper()
	ctx := t.Context()
	objects := []string{sha}
	if fullObjectID(request.Ref()) && object != sha {
		objects = append(objects, object)
	}
	for _, key := range objects {
		legacy, found, err := client.readCacheRecord(ctx, request, knownRepositoryID(t, 42), key, []string{"action.yml", "action.yaml"}, cacheFilename)
		if err != nil || found != legacyCache || (found && !isDockerfileName(legacy.Filename)) {
			t.Fatalf("shared YAML slot for %s: %+v, found=%t error=%v, want legacy=%t", key, legacy, found, err, legacyCache)
		}
		record, found, err := client.readCacheRecord(ctx, request, knownRepositoryID(t, 42), key, []string{"Dockerfile"}, dockerfileEvidenceFilename)
		if err != nil || !found || record.Commit != sha || !record.selectedBy(key) {
			t.Fatalf("cached proof for %s: %+v, %t, %v", key, record, found, err)
		}
	}
	if !fullObjectID(request.Ref()) {
		data, err := os.ReadFile(client.namedCachePath(request))
		if err != nil {
			t.Fatal(err)
		}
		var selection cachedRef
		if err := json.Unmarshal(data, &selection); err != nil || selection.Commit != sha || selection.Object != object || selection.Ref != "refs/tags/v1" || selection.Name != "v1" {
			t.Fatalf("shared name record must point to the pinned commit: %s (%v)", data, err)
		}
	}
}

func TestOfflineRejectsInvalidDockerfileEvidence(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		change func(*cacheRecord)
	}{
		{"wrong version", func(r *cacheRecord) { r.Version = cacheVersion }},
		{"wrong host", func(r *cacheRecord) { r.Host = "example.com" }},
		{"wrong repository", func(r *cacheRecord) { r.Repository = "example/other" }},
		{"missing repository ID", func(r *cacheRecord) { r.RepositoryID = repository.ID{} }},
		{"wrong directory", func(r *cacheRecord) { r.Directory = "other" }},
		{"wrong commit", func(r *cacheRecord) { r.Commit = branchTip }},
		{"wrong observation", func(r *cacheRecord) { r.ObservedAt = "" }},
		{"YAML filename", func(r *cacheRecord) { r.Filename = "action.yml" }},
		{"unexpected contents", func(r *cacheRecord) {
			r.Content = "FROM scratch"
			r.SHA256 = sha256hex.Digest([]byte(r.Content))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client, err := New(Options{Mode: Offline, CacheDir: t.TempDir(), Transport: transport(func(r *http.Request) (*http.Response, error) {
				t.Fatalf("unexpected network request %s", r.URL)
				return nil, nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			reference := ref(t, "example/action/sub@"+sha)
			file, valid := selectedFile(reference, reference.Repository(), "action", knownRepositoryID(t, 42), sha, sha, actions.ObjectRoute(), time.Now().UTC().Format(time.RFC3339Nano))
			if !valid {
				t.Fatal("invalid fixture selection")
			}
			file.filename = "Dockerfile"
			if err := client.store(t.Context(), file); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(client.bucket(reference, sha), dockerfileEvidenceFilename)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var record cacheRecord
			if err := json.Unmarshal(data, &record); err != nil {
				t.Fatal(err)
			}
			tc.change(&record)
			data, err = json.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			result, err := client.Lookup(t.Context(), reference)
			if err != nil || result.IsDockerfileOnly() || result.Reason() != availability.FailedReason {
				t.Fatalf("invalid proof became available: %+v, %v", result, err)
			}
		})
	}
}

func TestDockerfileEvidencePreservesYAMLCachePriority(t *testing.T) {
	t.Parallel()
	for _, corrupt := range []bool{false, true} {
		t.Run(fmt.Sprintf("corrupt=%t", corrupt), func(t *testing.T) {
			t.Parallel()
			client, err := New(Options{Mode: Offline, CacheDir: t.TempDir(), Transport: transport(func(r *http.Request) (*http.Response, error) {
				t.Fatalf("unexpected network request %s", r.URL)
				return nil, nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			request := ref(t, "example/action@"+sha)
			file, valid := selectedFile(request, request.Repository(), "action", knownRepositoryID(t, 42), sha, sha, actions.ObjectRoute(), time.Now().UTC().Format(time.RFC3339Nano))
			if !valid {
				t.Fatal("invalid fixture selection")
			}
			file.filename = "Dockerfile"
			if err := client.store(t.Context(), file); err != nil {
				t.Fatal(err)
			}
			record := cacheRecord{
				Version: cacheVersion, Host: request.Host(), Repository: request.Repository(), RepositoryID: file.identity.RepositoryID(),
				Commit: sha, ObservedAt: file.observedAt, Filename: "action.yml", Content: actionSource,
				SHA256: sha256hex.Digest([]byte(actionSource)),
			}
			if corrupt {
				record.SHA256 = sha256hex.Digest(nil)
			}
			writeCacheFixture(t, filepath.Join(client.bucket(request, sha), cacheFilename), record)
			result, err := client.Lookup(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			if corrupt {
				if result.Reason() != availability.FailedReason || result.IsDockerfileOnly() {
					t.Fatalf("Dockerfile evidence masked corrupt YAML: %+v", result)
				}
			} else if !result.Available() || result.Content() != actionSource {
				t.Fatalf("Dockerfile evidence displaced cached YAML: %+v", result)
			}
		})
	}
}

func TestDockerfilePublicationPreservesSharedCacheRecords(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		change func(*cacheRecord)
		block  bool
	}{
		{name: "YAML", change: func(record *cacheRecord) {
			record.Filename, record.Content = "action.yml", actionSource
			record.SHA256 = sha256hex.Digest([]byte(actionSource))
		}},
		{name: "matching legacy record"},
		{name: "wrong commit", change: func(record *cacheRecord) { record.Commit = branchTip }},
		{name: "wrong repository ID", change: func(record *cacheRecord) { record.RepositoryID = knownRepositoryID(t, 99) }},
		{name: "wrong tag object", change: func(record *cacheRecord) { record.TagObject = tagObject }},
		{name: "corrupt checksum", change: func(record *cacheRecord) { record.SHA256 = "wrong" }},
		{name: "publication failure", block: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client, err := New(Options{CacheDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			request := ref(t, "example/action@"+sha)
			id := knownRepositoryID(t, 42)
			file, valid := selectedFile(request, request.Repository(), "action", id, sha, sha, actions.ObjectRoute(), time.Now().UTC().Format(time.RFC3339Nano))
			if !valid {
				t.Fatal("invalid fixture selection")
			}
			file.filename = "Dockerfile"
			bucket := client.bucket(request, sha)
			path := filepath.Join(bucket, cacheFilename)
			if err := os.MkdirAll(bucket, 0o700); err != nil {
				t.Fatal(err)
			}
			record := cacheRecord{
				Version: cacheVersion, Host: request.Host(), Repository: request.Repository(), RepositoryID: id,
				Commit: sha, ObservedAt: file.observedAt, Filename: file.filename, SHA256: sha256hex.Digest(nil),
			}
			if tc.change != nil {
				tc.change(&record)
			}
			writeCacheFixture(t, path, record)
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if tc.block {
				if err := os.Mkdir(filepath.Join(bucket, dockerfileEvidenceFilename), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if err := client.store(t.Context(), file); (err != nil) != tc.block {
				t.Fatalf("publication error = %v", err)
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("legacy path changed: %q, %v", after, err)
			}
		})
	}
}

func TestWarmCachedDockerfileEvidenceKeepsLegacyRecord(t *testing.T) {
	t.Parallel()
	client, err := New(Options{CacheDir: t.TempDir(), Transport: transport(func(r *http.Request) (*http.Response, error) {
		t.Errorf("unexpected request %s", r.URL)
		return nil, errors.New("unexpected request")
	})})
	if err != nil {
		t.Fatal(err)
	}
	request := ref(t, "example/action@"+sha)
	file, valid := selectedFile(request, request.Repository(), "action", knownRepositoryID(t, 42), sha, sha, actions.ObjectRoute(), time.Now().UTC().Format(time.RFC3339Nano))
	if !valid {
		t.Fatal("invalid fixture selection")
	}
	file.filename = "Dockerfile"
	if err := client.store(t.Context(), file); err != nil {
		t.Fatal(err)
	}
	// The preceding branch build could leave both records on disk.
	seedLegacyDockerfileCache(t, client, request, sha)
	ctx, _ := network.WithSession(t.Context(), network.Options{WarmCache: true})
	result, err := client.Lookup(ctx, request)
	if err != nil || !result.IsDockerfileOnly() || result.Selection() != file.selection {
		t.Fatalf("warm cache result = %+v, %v", result, err)
	}
	assertDockerfileEvidenceCache(t, client, request, sha, true)
}
