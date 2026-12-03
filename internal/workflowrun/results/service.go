package results

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	MaxRPC       = 64 << 10
	maxStored    = 256 << 20
	Origin       = "http://127.0.0.1:49280"
	BridgeOrigin = "http://172.29.0.1:49280"
)

type Service struct {
	mu      sync.Mutex
	cache   Cache
	id      string
	next    int
	size    int
	entries map[string]*entry
	blobs   map[string]*entry
	key     []byte
}
type entry struct {
	mimeType                                       string
	kind, name, version, job, id, upload, download string
	created                                        time.Time
	committed, assembled                           bool
	data                                           []byte
	blocks                                         map[string][]byte
	blockList                                      []string
	digest                                         string
}
type Job struct {
	s         *Service
	id, token string
}
type (
	Request  struct{ Method, URL, Authorization, Range string }
	Response struct {
		Status  int
		Headers map[string]string
		Data    []byte `json:"-"`
	}
)

func reply(status int, data any) Response {
	b, _ := json.Marshal(data)
	return Response{status, map[string]string{"Content-Type": "application/json"}, b}
}

func fail(status int, code, msg string) Response {
	return reply(status, map[string]string{"code": code, "msg": msg})
}

func New(cache Cache) *Service {
	return &Service{cache: cache, id: rand.Text(), key: []byte(rand.Text()), entries: map[string]*entry{}, blobs: map[string]*entry{}}
}

func (s *Service) Job() *Job {
	id := rand.Text()
	enc := base64.RawURLEncoding.EncodeToString
	claims, _ := json.Marshal(map[string]any{"scp": "Actions.Results:" + s.id + ":" + id, "exp": time.Now().Add(24 * time.Hour).Unix()})
	payload := enc([]byte(`{"alg":"HS256","typ":"JWT"}`)) + "." + enc(claims)
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(payload))
	return &Job{s, id, payload + "." + enc(mac.Sum(nil))}
}

func (j *Job) Environment(origin string) map[string]string {
	return map[string]string{"ACTIONS_RUNTIME_TOKEN": j.token, "ACTIONS_RESULTS_URL": origin + "/", "ACTIONS_RUNTIME_URL": origin + "/", "ACTIONS_CACHE_URL": origin + "/", "ACTIONS_CACHE_SERVICE_V2": "true"}
}

func (j *Job) Close() {
	j.s.mu.Lock()
	defer j.s.mu.Unlock()
	for k, e := range j.s.entries {
		if e.job == j.id && !e.committed {
			j.s.remove(k, e)
		}
	}
}

func (s *Service) remove(k string, e *entry) {
	delete(s.blobs, e.upload)
	delete(s.blobs, e.download)
	delete(s.entries, k)
	s.size -= len(e.data)
	for _, b := range e.blocks {
		s.size -= len(b)
	}
}

type rpc struct {
	MimeType   string          `json:"mime_type"`
	Key        string          `json:"key"`
	Version    json.RawMessage `json:"version"`
	Restore    []string        `json:"restore_keys"`
	Name       string          `json:"name"`
	Run        string          `json:"workflow_run_backend_id"`
	Job        string          `json:"workflow_job_run_backend_id"`
	Size       string          `json:"size"`
	SizeBytes  string          `json:"size_bytes"`
	Hash       string          `json:"hash"`
	NameFilter string          `json:"name_filter"`
	IDFilter   string          `json:"id_filter"`
}

func (j *Job) Handle(ctx context.Context, origin string, q Request, data []byte) Response {
	u, err := url.ParseRequestURI(q.URL)
	if err != nil || u.IsAbs() {
		return fail(400, "invalid_argument", "invalid request target")
	}
	s := j.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if token, ok := strings.CutPrefix(u.Path, "/blob/"); ok {
		return s.blob(q, token, u.Query(), data)
	}
	const prefix = "/twirp/github.actions.results.api.v1."
	route, ok := strings.CutPrefix(u.Path, prefix)
	if !ok || q.Method != http.MethodPost {
		return fail(404, "not_found", "unknown Results endpoint")
	}
	if q.Authorization != "Bearer "+j.token {
		return fail(401, "unauthenticated", "invalid local runtime token")
	}
	var v rpc
	if len(data) > MaxRPC || json.Unmarshal(data, &v) != nil {
		return fail(400, "invalid_argument", "invalid request")
	}
	var version string
	if strings.HasPrefix(route, "CacheService/") {
		if json.Unmarshal(v.Version, &version) != nil || version == "" || len(version) > 512 || v.Key == "" || len(v.Key) > 512 || strings.ContainsRune(v.Key, 0) {
			return fail(400, "invalid_argument", "invalid cache key or version")
		}
	}
	if strings.HasPrefix(route, "ArtifactService/") && v.Run != s.id {
		return fail(403, "permission_denied", "invalid workflow run")
	}
	kind, key := "artifact", "artifact:"+v.Name
	if strings.HasPrefix(route, "CacheService/") {
		kind, key = "cache", "cache:"+CacheEntry{Key: v.Key, Version: version}.ID()
	}
	e := s.entries[key]
	blobURL := func(token string) string { return origin + "/blob/" + token }
	switch route {
	case "ArtifactService/CreateArtifact", "CacheService/CreateCacheEntry":
		if kind == "artifact" && (v.Job != j.id || v.Name == "" || v.Name == "." || v.Name == ".." || len(v.Name) > 512 || strings.ContainsAny(v.Name, `/\`) || strings.IndexFunc(v.Name, unicode.IsControl) >= 0) {
			return fail(400, "invalid_argument", "invalid artifact")
		}
		if e != nil {
			return fail(409, "already_exists", "entry already exists")
		}
		if len(s.entries) >= 4096 {
			return fail(429, "resource_exhausted", "local results entry limit")
		}
		if kind == "cache" && s.cache != nil {
			existing, err := s.cache.Entries(ctx)
			if err != nil {
				return fail(500, "internal", err.Error())
			}
			for _, c := range existing {
				if c.Key == v.Key && c.Version == version {
					return fail(409, "already_exists", "cache already exists")
				}
			}
		}
		s.next++
		name := v.Name
		if kind == "cache" {
			name = v.Key
		}
		e = &entry{kind: kind, name: name, version: version, job: j.id, id: strconv.Itoa(s.next), upload: rand.Text(), download: rand.Text(), blocks: map[string][]byte{}}
		if kind == "artifact" {
			e.mimeType = "application/zip"
			if v.MimeType != "" {
				media, _, err := mime.ParseMediaType(v.MimeType)
				if err != nil {
					return fail(400, "invalid_argument", "invalid artifact media type")
				}
				e.mimeType = media
			}
		}
		s.entries[key] = e
		s.blobs[e.upload] = e
		return reply(200, map[string]any{"ok": true, "signed_upload_url": blobURL(e.upload)})
	case "ArtifactService/FinalizeArtifact", "CacheService/FinalizeCacheEntryUpload":
		if e == nil || e.job != j.id || e.committed || !e.assembled {
			return fail(400, "failed_precondition", "upload incomplete")
		}
		size := v.Size
		if kind == "cache" {
			size = v.SizeBytes
		}
		if size != strconv.Itoa(len(e.data)) {
			return fail(400, "invalid_argument", "upload size mismatch")
		}
		hash := sha256.Sum256(e.data)
		e.digest = hex.EncodeToString(hash[:])
		if v.Hash != "" && strings.TrimPrefix(v.Hash, "sha256:") != e.digest {
			return fail(400, "invalid_argument", "upload digest mismatch")
		}
		e.created = time.Now().UTC()
		if kind == "cache" && s.cache != nil {
			ok, err := s.cache.Save(ctx, CacheEntry{e.name, version, e.created}, e.data)
			if err != nil {
				return fail(500, "internal", err.Error())
			}
			if !ok {
				s.remove(key, e)
				return fail(409, "already_exists", "cache already published")
			}
		}
		for _, block := range e.blocks {
			s.size -= len(block)
		}
		e.blocks = nil
		e.blockList = nil
		e.committed = true
		delete(s.blobs, e.upload)
		s.blobs[e.download] = e
		field := "artifact_id"
		if kind == "cache" {
			field = "entry_id"
		}
		return reply(200, map[string]any{"ok": true, field: e.id})
	case "CacheService/GetCacheEntryDownloadURL":
		list := []CacheEntry{}
		if s.cache != nil {
			list, err = s.cache.Entries(ctx)
			if err != nil {
				return fail(500, "internal", err.Error())
			}
		}
		for _, x := range s.entries {
			if x.kind == "cache" && x.committed {
				list = append(list, CacheEntry{x.name, x.version, x.created})
			}
		}
		hit, ok := match(list, v.Key, version, v.Restore)
		if !ok {
			return reply(200, map[string]bool{"ok": false})
		}
		key = "cache:" + hit.ID()
		e = s.entries[key]
		if e == nil || !e.committed {
			key = "restored:" + hit.ID()
			e = s.entries[key]
		}
		if e == nil {
			b, err := s.cache.Load(ctx, hit)
			if err != nil {
				return fail(500, "internal", err.Error())
			}
			if len(b) > maxStored-s.size {
				return fail(413, "resource_exhausted", "local results quota")
			}
			e = &entry{kind: "cache", name: hit.Key, version: version, created: hit.Created, data: b, download: rand.Text(), committed: true}
			s.entries[key] = e
			s.blobs[e.download] = e
			s.size += len(b)
		}
		return reply(200, map[string]any{"ok": true, "matched_key": e.name, "signed_download_url": blobURL(e.download)})
	case "ArtifactService/ListArtifacts":
		list := []map[string]string{}
		for _, x := range s.entries {
			if x.kind != "artifact" || !x.committed || (v.NameFilter != "" && v.NameFilter != x.name) || (v.IDFilter != "" && v.IDFilter != x.id) {
				continue
			}
			list = append(list, map[string]string{"workflow_run_backend_id": s.id, "workflow_job_run_backend_id": x.job, "database_id": x.id, "name": x.name, "size": strconv.Itoa(len(x.data)), "created_at": x.created.Format(time.RFC3339Nano), "digest": "sha256:" + x.digest})
		}
		sort.Slice(list, func(i, k int) bool { return list[i]["created_at"] > list[k]["created_at"] })
		return reply(200, map[string]any{"artifacts": list})
	case "ArtifactService/GetSignedArtifactURL", "ArtifactService/DeleteArtifact":
		if e == nil || !e.committed || v.Job != e.job {
			return fail(404, "not_found", "unknown artifact")
		}
		if strings.HasSuffix(route, "/DeleteArtifact") {
			s.remove(key, e)
			return reply(200, map[string]any{"ok": true, "artifact_id": e.id})
		}
		return reply(200, map[string]string{"signed_url": blobURL(e.download)})
	default:
		return fail(404, "not_found", "unknown Results method")
	}
}

func (s *Service) blob(q Request, token string, params url.Values, data []byte) Response {
	e := s.blobs[token]
	if e == nil {
		return fail(404, "not_found", "unknown blob")
	}
	modified := e.created
	if modified.IsZero() {
		modified = time.Now().UTC()
	}
	headers := map[string]string{"ETag": `"` + e.download + `"`, "Last-Modified": modified.Format(http.TimeFormat), "x-ms-request-id": rand.Text(), "x-ms-version": "2023-11-03", "x-ms-blob-type": "BlockBlob", "Accept-Ranges": "bytes"}
	if q.Method == http.MethodPut && !e.committed && token == e.upload {
		switch params.Get("comp") {
		case "block":
			id := params.Get("blockid")
			if id == "" || len(id) > 256 || len(e.blocks) >= 50000 {
				return fail(400, "invalid_argument", "invalid block ID")
			}
			delta := len(data) - len(e.blocks[id])
			if delta > maxStored-s.size {
				return fail(413, "resource_exhausted", "local results quota")
			}
			e.blocks[id] = data
			s.size += delta
		case "blocklist":
			var x struct {
				IDs []string `xml:"Latest"`
			}
			if len(data) > 4<<20 || xml.Unmarshal(data, &x) != nil {
				return fail(400, "invalid_argument", "invalid block list")
			}
			if e.blockList != nil && len(e.blocks) == 0 && slices.Equal(e.blockList, x.IDs) {
				return Response{201, headers, nil}
			}
			var b bytes.Buffer
			for _, id := range x.IDs {
				v, ok := e.blocks[id]
				if !ok || len(v) > MaxBlob-b.Len() {
					return fail(400, "invalid_argument", "unknown or oversized block")
				}
				b.Write(v)
			}
			released := len(e.data)
			for _, v := range e.blocks {
				released += len(v)
			}
			if b.Len()-released > maxStored-s.size {
				return fail(413, "resource_exhausted", "local results quota")
			}
			s.size += b.Len() - released
			e.blockList = x.IDs
			e.data = b.Bytes()
			e.blocks = map[string][]byte{}
			e.assembled = true
		case "":
			delta := len(data) - len(e.data)
			if len(data) > MaxBlob || delta > maxStored-s.size {
				return fail(413, "resource_exhausted", "local results quota")
			}
			s.size += delta
			e.blockList = nil
			e.data = data
			e.assembled = true
		default:
			return fail(400, "invalid_argument", "unsupported blob operation")
		}
		return Response{201, headers, nil}
	}
	if (q.Method != http.MethodGet && q.Method != http.MethodHead) || !e.committed || token != e.download {
		return fail(403, "permission_denied", "invalid blob operation")
	}
	b := e.data
	status := 200
	if q.Range != "" {
		span, ok := strings.CutPrefix(q.Range, "bytes=")
		first, last, found := strings.Cut(span, "-")
		start, err := strconv.Atoi(first)
		end := len(b) - 1
		if last != "" {
			var err error
			end, err = strconv.Atoi(last)
			if err != nil {
				return fail(416, "out_of_range", "invalid byte range")
			}
		}
		if first == "" && last != "" {
			start, err = max(0, len(b)-end), nil
			if end <= 0 {
				return fail(416, "out_of_range", "invalid suffix range")
			}
			end = len(b) - 1
		}
		if !ok || !found || err != nil || start < 0 || start >= len(b) || end < start {
			return fail(416, "out_of_range", "invalid byte range")
		}
		end = min(end, len(b)-1)
		headers["Content-Range"] = fmt.Sprintf("bytes %d-%d/%d", start, end, len(b))
		b = b[start : end+1]
		status = 206
	}
	headers["Content-Length"] = strconv.Itoa(len(b))
	headers["Content-Type"] = "application/octet-stream"
	if e.kind == "artifact" {
		headers["Content-Type"] = e.mimeType
		headers["Content-Disposition"] = mime.FormatMediaType("attachment", map[string]string{"filename": e.name})
	}
	if q.Method == http.MethodHead {
		b = nil
	}
	return Response{status, headers, b}
}
