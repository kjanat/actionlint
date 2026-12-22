package github

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/integrations/gitcommand"
	gitremoterefs "github.com/kjanat/git-remote-refs"
)

const (
	benchmarkCommit    = "e12be57aef65ab3c4ffacbcf2a497742fa426cff"
	benchmarkTree      = "1fb2e4d4034fb76fd7a2b82fdd9e813d73f144aa"
	benchmarkDiscovery = "000eversion 2\n0012fetch=shallow\n0000"
)

func benchmarkPackResponse(pack []byte) string {
	var body strings.Builder
	body.WriteString("000dpackfile\n")
	for chunk := range slices.Chunk(pack, 65515) {
		fmt.Fprintf(&body, "%04x\x01", len(chunk)+5)
		body.Write(chunk)
	}
	body.WriteString("0000")
	return body.String()
}

func benchmarkGitTransport(pack []byte, requests *int) transport {
	body := benchmarkPackResponse(pack)
	return transport(func(r *http.Request) (*http.Response, error) {
		*requests++
		if r.Method == http.MethodGet {
			return respond(r, 200, "application/x-git-upload-pack-advertisement", benchmarkDiscovery), nil
		}
		return respond(r, 200, "application/x-git-upload-pack-result", body), nil
	})
}

// Run the actual resolver with two uncached objects in a cached listing.
// Transport responses are local so the result measures processing, not WAN noise.
func BenchmarkResolutionObjectMisses(b *testing.B) {
	pack, err := os.ReadFile("testdata/directories.pack")
	if err != nil {
		b.Fatal(err)
	}
	var requests int
	g, err := New(Options{Transport: benchmarkGitTransport(pack, &requests)})
	if err != nil {
		b.Fatal(err)
	}
	listing := &refListing{
		objectFormat: gitremoterefs.SHA1, repository: "example/action", observedAt: "2026-12-18T00:00:00Z",
		refs: map[string]string{"refs/v1": benchmarkCommit, "refs/tags/v1": benchmarkTree}, objects: map[string]references.RepositoryObject{},
	}
	request := references.Request{Version: 1, Repository: listing.repository, Ref: "v1", Kind: "action"}
	resolver := references.BindRepositoryAccess(g.DefaultResolver(), &repositoryAccessOfOneLookup{github: g, listing: listing})
	b.ReportAllocs()
	for b.Loop() {
		result, err := resolver.Resolve(b.Context(), request)
		if err != nil || result.Commit != benchmarkCommit {
			b.Fatalf("result=%+v error=%v", result, err)
		}
	}
	b.ReportMetric(float64(requests)/float64(b.N), "requests/op")
}

// Build a real pack with a 4 MiB incompressible blob plus its tree and commit.
// git pack-objects runs outside the benchmark timer.
func benchmarkLargePack(b *testing.B) ([]byte, string) {
	b.Helper()
	dir := b.TempDir()
	git := func(input []byte, args ...string) []byte {
		cmd := gitcommand.Command(b.Context(), "git", dir, args...)
		cmd.Stdin = bytes.NewReader(input)
		cmd.Env = append(cmd.Env, "GIT_AUTHOR_NAME=Benchmark", "GIT_AUTHOR_EMAIL=bench@example.invalid", "GIT_COMMITTER_NAME=Benchmark", "GIT_COMMITTER_EMAIL=bench@example.invalid", "GIT_AUTHOR_DATE=2026-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2026-01-01T00:00:00Z")
		output, err := cmd.Output()
		if err != nil {
			b.Fatalf("git %v: %v", args, err)
		}
		return output
	}
	git(nil, "init", "--quiet", "--bare", "--object-format=sha1")
	data := make([]byte, 4<<20)
	random := rand.NewPCG(1, 2)
	for chunk := range slices.Chunk(data, 8) {
		binary.LittleEndian.PutUint64(chunk, random.Uint64())
	}
	blob := strings.TrimSpace(string(git(data, "hash-object", "-w", "--stdin")))
	tree := strings.TrimSpace(string(git(fmt.Appendf(nil, "100644 blob %s\tdata\n", blob), "mktree")))
	commit := strings.TrimSpace(string(git([]byte("benchmark\n"), "commit-tree", tree)))
	return git([]byte(commit+"\n"), "pack-objects", "--stdout", "--revs", "--quiet"), commit
}

func BenchmarkResolutionLargePack(b *testing.B) {
	pack, commit := benchmarkLargePack(b)
	var requests int
	g, err := New(Options{Transport: benchmarkGitTransport(pack, &requests)})
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(pack)))
	for b.Loop() {
		peeled, found, err := g.peelRepositoryObject(b.Context(), "example/action", commit)
		if err != nil || !found || peeled.Target.ObjectID() != commit {
			b.Fatalf("found=%t error=%v", found, err)
		}
	}
	b.ReportMetric(float64(requests)/float64(b.N), "requests/op")
}
