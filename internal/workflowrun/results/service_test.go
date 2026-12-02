package results

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func call(t *testing.T, j *Job, route string, v map[string]any, status int) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	out := j.Handle(t.Context(), Origin, Request{Method: http.MethodPost, URL: "/twirp/github.actions.results.api.v1." + route, Authorization: "Bearer " + j.token}, b)
	if out.Status != status {
		t.Fatalf("%s: status %d, %s", route, out.Status, out.Data)
	}
	var fields map[string]any
	if err = json.Unmarshal(out.Data, &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}

func put(t *testing.T, j *Job, endpoint string, b []byte, status int) {
	t.Helper()
	out := j.Handle(t.Context(), Origin, Request{Method: http.MethodPut, URL: strings.TrimPrefix(endpoint, Origin)}, b)
	if out.Status != status {
		t.Fatalf("PUT: status %d, %s", out.Status, out.Data)
	}
}

func TestArtifactBlocksAndCapabilities(t *testing.T) {
	t.Parallel()
	s := New(nil)
	writer, reader := s.Job(), s.Job()
	v := map[string]any{"workflow_run_backend_id": s.id, "workflow_job_run_backend_id": writer.id, "name": "report", "mime_type": "text/plain"}
	up := call(t, writer, "ArtifactService/CreateArtifact", v, 200)["signed_upload_url"].(string)
	call(t, writer, "ArtifactService/CreateArtifact", v, 409)
	put(t, writer, up+"?comp=block&blockid=second", []byte("world"), 201)
	put(t, writer, up+"?comp=block&blockid=first", []byte("hello "), 201)
	put(t, writer, up+"?comp=blocklist", []byte("<BlockList><Latest>missing</Latest></BlockList>"), 400)
	blocks := []byte("<BlockList><Latest>first</Latest><Latest>second</Latest></BlockList>")
	put(t, writer, up+"?comp=blocklist", blocks, 201)
	put(t, writer, up+"?comp=blocklist", blocks, 201)
	put(t, writer, up+"?comp=blocklist", []byte("<BlockList><Latest>missing</Latest></BlockList>"), 400)
	v["size"] = "11"
	v["hash"] = "sha256:wrong"
	call(t, writer, "ArtifactService/FinalizeArtifact", v, 400)
	v["hash"] = "sha256:b94d27b9934d3e08a52e52d7da7dabfac484efe37a5380ee9088f7ace2efcde9"
	call(t, writer, "ArtifactService/FinalizeArtifact", v, 200)
	writer.Close()
	put(t, writer, up, nil, 404)
	list := call(t, reader, "ArtifactService/ListArtifacts", v, 200)["artifacts"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["digest"] != v["hash"] {
		t.Fatal(list)
	}
	url := strings.TrimPrefix(call(t, reader, "ArtifactService/GetSignedArtifactURL", v, 200)["signed_url"].(string), Origin)
	q := Request{Method: http.MethodGet, URL: url, Range: "bytes=6-20"}
	out := reader.Handle(t.Context(), Origin, q, nil)
	if out.Status != 206 || string(out.Data) != "world" || out.Headers["Content-Range"] != "bytes 6-10/11" || out.Headers["Content-Type"] != "text/plain" {
		t.Fatal(out)
	}
	q.Range = "bytes=-5"
	out = reader.Handle(t.Context(), Origin, q, nil)
	if out.Status != 206 || string(out.Data) != "world" || out.Headers["Content-Range"] != "bytes 6-10/11" {
		t.Fatal(out)
	}
	q.Method = http.MethodHead
	out = reader.Handle(t.Context(), Origin, q, nil)
	if len(out.Data) != 0 || out.Headers["Content-Length"] != "5" {
		t.Fatal(out)
	}
	put(t, reader, Origin+url, nil, 403)
	other := New(nil).Job()
	call(t, other, "ArtifactService/ListArtifacts", v, 403)
	call(t, reader, "ArtifactService/DeleteArtifact", v, 200)
	if out = reader.Handle(t.Context(), Origin, q, nil); out.Status != 404 {
		t.Fatal(out)
	}
}

func TestCacheSurvivesServiceRestart(t *testing.T) {
	t.Parallel()
	cache := DiskCache(t.TempDir())
	s := New(cache)
	j := s.Job()
	v := map[string]any{"key": "linux-one", "version": "tar-v1"}
	up := call(t, j, "CacheService/CreateCacheEntry", v, 200)["signed_upload_url"].(string)
	call(t, s.Job(), "CacheService/CreateCacheEntry", v, 409)
	data := []byte{0, 1, 0, 0xff}
	put(t, j, up, data, 201)
	v["size_bytes"] = "4"
	call(t, j, "CacheService/FinalizeCacheEntryUpload", v, 200)
	cold := New(cache).Job()
	call(t, cold, "CacheService/CreateCacheEntry", v, 409)
	v["key"] = "unknown"
	v["restore_keys"] = []string{"other", "linux-"}
	hit := call(t, cold, "CacheService/GetCacheEntryDownloadURL", v, 200)
	if hit["matched_key"] != "linux-one" {
		t.Fatal(hit)
	}
	out := cold.Handle(t.Context(), Origin, Request{Method: http.MethodGet, URL: strings.TrimPrefix(hit["signed_download_url"].(string), Origin)}, nil)
	if out.Status != 200 || !bytes.Equal(out.Data, data) {
		t.Fatal(out)
	}
	v["version"] = "tar-v2"
	if miss := call(t, cold, "CacheService/GetCacheEntryDownloadURL", v, 200); miss["ok"] != false {
		t.Fatal(miss)
	}
	call(t, cold, "CacheService/CreateCacheEntry", v, 200)
	cold.Close()
	call(t, cold.s.Job(), "CacheService/CreateCacheEntry", v, 200)
	q := Request{Method: http.MethodPost, URL: "/twirp/github.actions.results.api.v1.CacheService/CreateCacheEntry", Authorization: "Bearer " + j.token}
	if out = cold.Handle(t.Context(), Origin, q, []byte("{}")); out.Status != 401 {
		t.Fatal(out)
	}
}

func TestFinalizeReleasesUnusedBlocks(t *testing.T) {
	t.Parallel()
	s := New(nil)
	j := s.Job()
	v := map[string]any{"workflow_run_backend_id": s.id, "workflow_job_run_backend_id": j.id, "name": "report", "size": "1"}
	url := call(t, j, "ArtifactService/CreateArtifact", v, 200)["signed_upload_url"].(string)
	put(t, j, url+"?comp=block&blockid=staged", []byte("unused block"), 201)
	put(t, j, url, []byte("x"), 201)
	call(t, j, "ArtifactService/FinalizeArtifact", v, 200)
	j.Close()
	if s.size != 1 {
		t.Errorf("retained %d bytes for a one-byte artifact", s.size)
	}
}

func TestCacheReservationDuringExternalCommit(t *testing.T) {
	t.Parallel()
	cache := DiskCache(t.TempDir())
	local, external := New(cache).Job(), New(cache).Job()
	v := map[string]any{"key": "shared", "version": "v1", "size_bytes": "4"}
	for _, j := range []*Job{local, external} {
		url := call(t, j, "CacheService/CreateCacheEntry", v, 200)["signed_upload_url"].(string)
		data := "lose"
		if j == external {
			data = "wins"
		}
		put(t, j, url, []byte(data), 201)
	}
	call(t, external, "CacheService/FinalizeCacheEntryUpload", v, 200)
	hit := call(t, local, "CacheService/GetCacheEntryDownloadURL", v, 200)
	q := Request{Method: http.MethodGet, URL: strings.TrimPrefix(hit["signed_download_url"].(string), Origin)}
	out := local.Handle(t.Context(), Origin, q, nil)
	if out.Status != 200 || string(out.Data) != "wins" {
		t.Fatalf("restore during reservation: status %d, data %q", out.Status, out.Data)
	}
	call(t, local, "CacheService/FinalizeCacheEntryUpload", v, 409)
	out = local.Handle(t.Context(), Origin, q, nil)
	if out.Status != 200 || string(out.Data) != "wins" {
		t.Fatalf("restore after reservation: status %d, data %q", out.Status, out.Data)
	}
}

func TestDiskCacheRejectsUnreadableMetadata(t *testing.T) {
	t.Parallel()
	cache := DiskCache(t.TempDir())
	entry := CacheEntry{Key: strings.Repeat("x", 8192), Version: "v1"}
	if ok, err := cache.Save(t.Context(), entry, nil); err == nil || ok {
		t.Fatalf("saved oversized cache metadata: %v, %v", ok, err)
	}
	entries, err := cache.Entries(t.Context())
	if err != nil || len(entries) != 0 {
		t.Fatalf("rejected entry affected listing: %+v, %v", entries, err)
	}
}
