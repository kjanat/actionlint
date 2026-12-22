package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/model/repository"
	gitremoterefs "github.com/kjanat/git-remote-refs"
)

// Git pack-objects over a commit containing empty one/Dockerfile and two/dockerfile.
const directoryCommit = "e12be57aef65ab3c4ffacbcf2a497742fa426cff"

func directoryPack(t *testing.T) string {
	t.Helper()
	pack, err := os.ReadFile("testdata/directories.pack")
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("000dpackfile\n%04x\x01%s0000", len(pack)+5, pack)
}

const (
	discoveryBody     = "000eversion 2\n0012fetch=shallow\n0000"
	advertisementType = "application/x-git-upload-pack-advertisement"
	resultType        = "application/x-git-upload-pack-result"
)

func TestConcurrentDirectoryLookups(t *testing.T) {
	t.Parallel()
	pack := directoryPack(t)
	first, second := ref(t, "example/action/one@"+directoryCommit), ref(t, "example/action/two@"+directoryCommit)
	synctest.Test(t, func(t *testing.T) {
		start := make(chan struct{})
		var wants []int
		hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
			if r.Method == http.MethodGet {
				select {
				case <-start:
				case <-r.Context().Done():
					return nil, r.Context().Err()
				}
				return respond(r, 200, advertisementType, discoveryBody), nil
			}
			data, err := io.ReadAll(r.Body)
			if err != nil {
				return nil, err
			}
			wants = append(wants, strings.Count(string(data), "want "))
			return respond(r, 200, resultType, pack), nil
		}}
		g, err := New(Options{Transport: hosts})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		go func() {
			if _, err := g.lookupDirectory(ctx, first, directoryCommit, repository.ID{}); !errors.Is(err, context.Canceled) {
				t.Errorf("canceled caller: %v", err)
			}
		}()
		synctest.Wait()
		for _, tc := range []struct {
			second bool
			want   string
		}{{false, "Dockerfile"}, {true, "dockerfile"}} {
			go func() {
				request := first
				if tc.second {
					request = second
				}
				got, err := g.lookupDirectory(t.Context(), request, directoryCommit, repository.ID{})
				if err != nil || got.filename != tc.want {
					t.Errorf("lookup = %+v, %v", got, err)
				}
			}()
		}
		synctest.Wait()
		cancel()
		synctest.Wait()
		close(start)
		synctest.Wait()
		if !slices.Equal(wants, []int{1, 1, 2}) || hosts.count("github.com") != 4 {
			t.Fatalf("requests %v, wants %v", hosts.recorded(), wants)
		}
		// A later probe must rediscover the repository.
		if _, found, err := g.peelRepositoryObject(t.Context(), first.Repository(), directoryCommit); err != nil || !found || hosts.count("github.com") != 6 {
			t.Fatalf("fresh probe: %v, %v, %v", found, err, hosts.recorded())
		}
	})
}

func TestDirectoryFailureIsolation(t *testing.T) {
	t.Parallel()
	for _, code := range []gitremoterefs.Code{gitremoterefs.CodeMissingObject, gitremoterefs.CodeAuthRequired} {
		a, b, c := &directoryLookup{directory: "a"}, &directoryLookup{directory: "b"}, &directoryLookup{directory: "file"}
		calls := 0
		get := func(ids ...string) ([]gitremoterefs.Object, error) {
			calls++
			if ids[0] == "root" {
				return []gitremoterefs.Object{&gitremoterefs.Tree{Entries: []gitremoterefs.TreeEntry{
					{Mode: gitTreeMode, Name: "a", OID: "a"}, {Mode: gitTreeMode, Name: "b", OID: "b"}, {Mode: gitRegularFileMode, Name: "file", OID: "c"},
				}}}, nil
			}
			if len(ids) > 1 || ids[0] == "b" {
				return nil, &gitremoterefs.Error{Code: code}
			}
			return []gitremoterefs.Object{&gitremoterefs.Tree{Entries: []gitremoterefs.TreeEntry{{Mode: gitRegularFileMode, Name: "Dockerfile"}}}}, nil
		}
		walkDirectories(t.Context(), get, "root", []*directoryLookup{a, b, c})
		if !b.failed || c.failed || c.filename != "" || code == gitremoterefs.CodeMissingObject && (a.filename != "Dockerfile" || calls != 4) || code == gitremoterefs.CodeAuthRequired && (!a.failed || calls != 2) {
			t.Fatalf("%v: paths %v %v %v, calls %d", code, a, b, c, calls)
		}
	}
}

type watchedGitBody struct {
	io.Reader
	closed bool
	n      int
}

func (b *watchedGitBody) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	b.n += n
	return n, err
}
func (b *watchedGitBody) Close() error { b.closed = true; return nil }

func TestStreamedGitFetch(t *testing.T) {
	t.Parallel()
	pack := directoryPack(t)
	var body strings.Builder
	body.WriteString("000dpackfile\n")
	for remaining := maxGitSmartHTTPResponseBytes - len(pack); remaining > 0; {
		size := min(remaining, 65520)
		fmt.Fprintf(&body, "%04x\x02%s", size, strings.Repeat("x", size-5))
		remaining -= size
	}
	body.WriteString(strings.TrimPrefix(pack, "000dpackfile\n"))
	for _, tc := range []struct {
		name, data  string
		code        gitremoterefs.Code
		readFailure bool
	}{
		{"exact", body.String(), "", false},
		{"over", body.String() + "x", gitremoterefs.CodeLimitExceeded, false},
		{"partial", pack[:len(pack)-1], gitremoterefs.CodeProtocol, false},
		{"invalid", "zzzz" + strings.Repeat("x", 128<<10), gitremoterefs.CodeProtocol, false},
		{"transport", pack[:len(pack)-1], "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, tracker := accounting.TrackRequests(t.Context())
			stream := &watchedGitBody{Reader: strings.NewReader(tc.data)}
			if tc.readFailure {
				stream.Reader = io.MultiReader(stream.Reader, truncatedBody{})
			}
			hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
				if r.Method == http.MethodGet {
					return respond(r, 200, advertisementType, discoveryBody), nil
				}
				reply := respond(r, 200, resultType, "")
				reply.Body = stream
				return reply, nil
			}}
			g, err := New(Options{Transport: hosts})
			if err != nil {
				t.Fatal(err)
			}
			_, found, err := g.peelRepositoryObject(ctx, "example/action", directoryCommit)
			if !stream.closed || tc.name == "invalid" && stream.n >= len(tc.data) || tc.name != "invalid" && stream.n != len(tc.data) {
				t.Fatalf("read %d of %d, closed=%t", stream.n, len(tc.data), stream.closed)
			}
			switch {
			case tc.readFailure:
				if !errors.Is(err, io.ErrUnexpectedEOF) || found {
					t.Fatalf("transport failure: %v, %v", found, err)
				}
			case tc.code != "":
				if failure, ok := errors.AsType[*gitremoterefs.Error](err); !ok || failure.Code != tc.code || found {
					t.Fatalf("failure: %v, %v", found, err)
				}
			case err != nil || !found:
				t.Fatalf("fetch: %v, %v", found, err)
			}
			groups := tracker.Statistics().Requests
			if len(groups) != 1 || groups[0].Attempts != 2 {
				t.Fatalf("requests=%+v", groups)
			}
			if tc.name == "over" || tc.readFailure {
				cause := accounting.ResponseTooLargeCause
				if tc.readFailure {
					cause = accounting.ConnectionClosedCause
				}
				if !slices.Equal(groups[0].FailureCauses, []accounting.FailureCause{{Cause: cause, Count: 1}}) {
					t.Errorf("failures=%+v", groups)
				}
			} else if groups[0].Failures != 0 {
				t.Errorf("unexpected HTTP failure: %+v", groups)
			}
		})
	}
}

func TestDirectoryProbesSeparateIdentitiesAndCancelTransport(t *testing.T) {
	t.Parallel()
	request := ref(t, "example/action/one@"+directoryCommit)
	known := knownRepositoryID(t, 42)
	synctest.Test(t, func(t *testing.T) {
		hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		}}
		g, err := New(Options{Transport: hosts})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		for _, id := range []repository.ID{{}, known} {
			go func() {
				if _, err := g.lookupDirectory(ctx, request, directoryCommit, id); !errors.Is(err, context.Canceled) {
					t.Errorf("lookup: %v", err)
				}
			}()
		}
		synctest.Wait()
		if hosts.count("github.com") != 2 {
			t.Fatalf("shared across repository identities: %v", hosts.recorded())
		}
		cancel()
		synctest.Wait()
		if len(g.directories.pending) != 0 {
			t.Fatal("canceled batch still accepts callers")
		}
	})
}

type canceledGitStream struct {
	ctx    context.Context
	cancel context.CancelFunc
}

func (s canceledGitStream) Read([]byte) (int, error) {
	s.cancel()
	<-s.ctx.Done()
	return 0, s.ctx.Err()
}

func TestCancellationDuringGitFetchClosesBody(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stream := &watchedGitBody{}
	hosts := &recorder{handle: func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet {
			return respond(r, 200, advertisementType, discoveryBody), nil
		}
		reply := respond(r, 200, resultType, "")
		stream.Reader = io.MultiReader(strings.NewReader("000dpackfile\n"), canceledGitStream{r.Context(), cancel})
		reply.Body = stream
		return reply, nil
	}}
	g, err := New(Options{Transport: hosts})
	if err != nil {
		t.Fatal(err)
	}
	_, found, err := g.peelRepositoryObject(ctx, "example/action", directoryCommit)
	if !errors.Is(err, context.Canceled) || found || !stream.closed {
		t.Fatalf("found=%v, err=%v, closed=%v", found, err, stream.closed)
	}
}
