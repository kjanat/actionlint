package github

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/gitwire"
	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/integrations/gitcommand"
	"actionlint.kjanat.dev/v2/internal/integrations/network"
	gitremoterefs "github.com/kjanat/git-remote-refs"
)

func TestGitAdvertisementDoesNotIdentifyTagTargetTypes(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	git := func(input string, args ...string) string {
		t.Helper()
		command := gitcommand.Command(t.Context(), "git", directory, append([]string{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "-c", "tag.gpgsign=false"}, args...)...)
		command.Stdin = strings.NewReader(input)
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
		return string(output)
	}
	git("", "init", "--initial-branch=main")
	blob := strings.TrimSpace(git("contents", "hash-object", "-w", "--stdin"))
	tree := strings.TrimSpace(git("100644 blob "+blob+"\tfile\n", "mktree"))
	commit := strings.TrimSpace(git("initial\n", "commit-tree", tree))
	git("", "update-ref", "refs/heads/main", commit)
	for _, target := range []struct{ name, id string }{{"tree", tree}, {"blob", blob}} {
		git("", "tag", target.name, target.id)
		git("", "tag", "-a", target.name+"-annotated", target.id, "-m", target.name)
	}
	parsed, err := refListingOfAdvertisement(t, "001e# service=git-upload-pack\n0000"+git("", "upload-pack", "--advertise-refs", "."))
	if err != nil {
		t.Fatal(err)
	}
	if parsed.objects[commit] != (references.RepositoryCommit{}) {
		t.Fatalf("branch tip was not recognized as a commit: %v", parsed.objects[commit])
	}
	for _, name := range []string{"tree", "blob", "tree-annotated", "blob-annotated"} {
		id := parsed.refs["refs/tags/"+name]
		if object, exists := parsed.objects[id]; exists {
			t.Errorf("Git tag %s points to %s, but the advertisement was interpreted as %T: %+v", name, strings.TrimSpace(git("", "cat-file", "-t", id)), object, object)
		}
	}
}

func TestV2ScopedListingFiltersBeforePeeling(t *testing.T) {
	t.Parallel()
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()
			testV2ScopedListingFiltersBeforePeeling(t, format)
		})
	}
}

func testV2ScopedListingFiltersBeforePeeling(t *testing.T, format string) {
	t.Helper()
	directory := t.TempDir()
	git := func(input string, args ...string) string {
		t.Helper()
		command := gitcommand.Command(t.Context(), "git", directory, append([]string{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "-c", "tag.gpgsign=false"}, args...)...)
		command.Stdin = strings.NewReader(input)
		output, err := command.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return string(output)
	}
	git("", "init", "--initial-branch=main", "--object-format="+format)
	tree := strings.TrimSpace(git("", "mktree"))
	commit := strings.TrimSpace(git("initial\n", "commit-tree", tree))
	git("", "update-ref", "refs/heads/main", commit)
	git("", "tag", "-a", "v1", commit, "-m", "v1")
	tag := strings.TrimSpace(git("", "rev-parse", "refs/tags/v1"))
	pack := git(tag+"\n"+commit+"\n", "pack-objects", "--stdout")
	packet := func(payload string) string { return fmt.Sprintf("%04x%s", len(payload)+4, payload) }
	discovery := packet("version 2\n") + packet("ls-refs\n") + packet("fetch=shallow\n") + packet("object-format="+format+"\n") + "0000"
	branchTip := strings.Repeat("b", len(commit))
	branch := strings.TrimSpace(git("branch revision\n", "commit-tree", tree))
	git("", "update-ref", "refs/heads/v1", branch)
	cache := t.TempDir()
	listings, fetches := 0, 0
	client, err := New(Options{CacheDir: cache, Transport: transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "raw.githubusercontent.com" && r.URL.Path == "/example/action/"+commit+"/action.yml" {
			return respond(r, http.StatusOK, rawText, actionSource), nil
		}
		if r.Method == http.MethodGet && r.URL.Host+r.URL.RequestURI() == gitDiscoveryRequest {
			return respond(r, http.StatusOK, gitwire.ContentType, discovery), nil
		}
		if r.Method != http.MethodPost || r.URL.Host+r.URL.Path != "github.com/example/action.git/git-upload-pack" {
			return nil, fmt.Errorf("unexpected Git request %s %s", r.Method, r.URL)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		switch {
		case strings.Contains(string(body), "command=ls-refs"):
			listings++
			if !strings.Contains(string(body), "ref-prefix refs/tags/v1\n") || !strings.Contains(string(body), "ref-prefix refs/heads/v1\n") {
				t.Errorf("unexpected lookup prefixes: %q", body)
			}
			// A server may return extra refs. main must be filtered, and
			// the prefix match v10 must not become an object fetch candidate.
			return respond(r, http.StatusOK, "application/x-git-upload-pack-result", packet(commit+" refs/heads/main\n")+packet(tag+" refs/tags/v1 peeled:"+commit+"\n")+packet(branch+" refs/heads/v1\n")+packet(branchTip+" refs/tags/v10\n")+"0000"), nil
		case strings.Contains(string(body), "command=fetch"):
			fetches++
			if !strings.Contains(string(body), "want "+tag+"\n") || strings.Contains(string(body), "want "+branchTip+"\n") || strings.Count(string(body), "want ") != 1 {
				t.Errorf("unexpected object wants: %q", body)
			}
			return respond(r, http.StatusOK, "application/x-git-upload-pack-result", packet("packfile\n")+packet("\x01"+pack)+"0000"), nil
		default:
			return nil, fmt.Errorf("unexpected Git command %q", body)
		}
	})})
	if err != nil {
		t.Fatal(err)
	}
	listed, missing, err := client.listings.getForRef(t.Context(), client, "example/action", requiredRefListing, "v1")
	if err != nil || missing != nil || listed == nil {
		t.Fatalf("listing = %v, %v, %v", listed, missing, err)
	}
	if _, found := listed.refs["refs/heads/main"]; found {
		t.Error("unrequested branch survived filtering")
	}
	if listed.refs["refs/tags/v1"] != tag || listed.refs["refs/tags/v10"] != branchTip || listed.covered["v10"] || listed.exact["refs/tags/v10"] {
		t.Errorf("incorrect scoped coverage: %+v", listed)
	}
	if listed.objects[tag] != (references.RepositoryPeeledTag{Commit: commit}) || listed.objects[commit] != (references.RepositoryCommit{}) {
		t.Errorf("tag and commit not classified from verified pack: %v", listed.objects)
	}
	if _, found := listed.objects[branchTip]; found {
		t.Error("prefix-only match was fetched")
	}
	cached, missing, err := client.listings.getForRef(t.Context(), client, "example/action", requiredRefListing, "v1")
	if err != nil || missing != nil || cached != listed || listings != 1 || fetches != 1 {
		t.Fatalf("cached listing = %v, %v, %v; listings = %d, fetches = %d", cached, missing, err, listings, fetches)
	}

	ctx, netSession := network.WithSession(t.Context(), network.Options{})
	resolver := references.BindRepositoryAccess(nativeResolver{}, &repositoryAccessOfOneLookup{github: client, listing: listed})
	result, err := resolver.Resolve(ctx, references.Request{Version: 1, Repository: "example/action", Ref: "v1", Kind: "action"})
	if err != nil || result.Commit != commit || result.SelectedObject != tag || result.SelectedRef != "refs/tags/v1" {
		t.Fatalf("native resolution = %+v, %v", result, err)
	}
	client.resolver = func() references.Resolver { return resolver }
	request := ref(t, "example/action@v1")
	manifest, err := client.Lookup(ctx, request)
	if err != nil || !manifest.Available() || manifest.Identity().Commit() != commit || manifest.Selection().Object() != tag {
		t.Fatalf("manifest = %v, %v", manifest, err)
	}
	offline, err := New(Options{Mode: Offline, CacheDir: cache})
	if err != nil {
		t.Fatal(err)
	}
	warm, err := offline.Lookup(ctx, request)
	if err != nil || !warm.Available() || warm.Selection().Object() != tag || warm.Identity().Commit() != commit {
		t.Fatalf("offline manifest = %v, %v", warm, err)
	}
	if warnings := netSession.Warnings(); len(warnings) != 1 || !strings.Contains(warnings[0], "refs/heads/v1") || !strings.Contains(warnings[0], "refs/tags/v1") {
		t.Fatalf("warnings = %v", warnings)
	}
}

func TestV2ExactRecheckValidatesEntireResponse(t *testing.T) {
	t.Parallel()
	packet := func(payload string) string { return fmt.Sprintf("%04x%s", len(payload)+4, payload) }
	discovery := packet("version 2\n") + packet("ls-refs\n") + "0000"
	for _, tc := range []struct {
		name, extra string
		wantError   bool
	}{
		{"unrequested branch", packet(sha + " refs/heads/other\n"), false},
		{"duplicate unrequested branch", packet(sha+" refs/heads/other\n") + packet(branchTip+" refs/heads/other\n"), true},
		{"invalid unrequested object", packet("invalid refs/heads/other\n"), true},
		{"empty ref name", packet(sha + " \n"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			listings := 0
			client, err := New(Options{Transport: transport(func(r *http.Request) (*http.Response, error) {
				if r.Method == http.MethodGet && r.URL.Host+r.URL.RequestURI() == gitDiscoveryRequest {
					return respond(r, http.StatusOK, gitwire.ContentType, discovery), nil
				}
				if r.Method != http.MethodPost || r.URL.Host+r.URL.Path != "github.com/example/action.git/git-upload-pack" {
					return nil, fmt.Errorf("unexpected Git request %s %s", r.Method, r.URL)
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					return nil, err
				}
				listings++
				if !strings.Contains(string(body), "ref-prefix refs/heads/main\n") {
					t.Errorf("missing branch prefix: %q", body)
				}
				if listings == 1 {
					if !strings.Contains(string(body), "ref-prefix refs/tags/main\n") {
						t.Errorf("initial short-name resolution lost tag candidate: %q", body)
					}
					return respond(r, http.StatusOK, "application/x-git-upload-pack-result", packet(branchTip+" refs/heads/main\n")+"0000"), nil
				}
				if strings.Count(string(body), "ref-prefix ") != 1 {
					t.Errorf("exact recheck expanded literal name: %q", body)
				}
				return respond(r, http.StatusOK, "application/x-git-upload-pack-result", packet(branchTip+" refs/heads/main\n")+tc.extra+"0000"), nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			session, err := client.Open(ctx, references.Request{Version: 1, Repository: "example/action", Ref: "main"})
			if err != nil {
				t.Fatal(err)
			}
			if id, found, err := session.Reference(ctx, "refs/heads/main"); err != nil || !found || id != branchTip {
				t.Fatalf("reference = %q, %t, %v", id, found, err)
			}
			_, err = session.Finish(ctx)
			if tc.wantError != (err != nil) || tc.wantError && !errors.Is(err, errEnvironment) || listings != 2 {
				t.Fatalf("Finish error = %v; listings = %d", err, listings)
			}
		})
	}
}

func TestV2OIDOnlyListingUsesDiscoveredObjectFormat(t *testing.T) {
	t.Parallel()
	packet := func(payload string) string { return fmt.Sprintf("%04x%s", len(payload)+4, payload) }
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()
			id := sha
			if format == "sha256" {
				id = strings.Repeat("a", 64)
			}
			requests := 0
			client, err := New(Options{Transport: transport(func(r *http.Request) (*http.Response, error) {
				requests++
				if r.Method != http.MethodGet || r.URL.Host+r.URL.RequestURI() != gitDiscoveryRequest {
					return nil, fmt.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				// Do not advertise fetch: this test exercises the listing fast path only.
				discovery := packet("version 2\n") + packet("ls-refs\n") + packet("object-format="+format+"\n") + "0000"
				return respond(r, http.StatusOK, gitwire.ContentType, discovery), nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			listed, missing, err := client.listings.getForRef(t.Context(), client, "example/action", requiredRefListing, id)
			if err != nil || requests != 1 {
				t.Fatalf("listing = %v, %v, %v; requests = %d", listed, missing, err, requests)
			}
			if listed == nil || missing != nil || listed.objectFormat != gitremoterefs.ObjectFormat(format) || !listed.covered[id] || len(listed.exact) != 0 {
				t.Fatalf("%s OID-only listing = %v, %v", format, listed, missing)
			}
		})
	}
}

func TestNativeResolverDoesNotWarnForSameTarget(t *testing.T) {
	t.Parallel()
	for _, width := range []int{40, 64} {
		id := strings.Repeat("a", width)
		format := "sha1"
		if width == 64 {
			format = "sha256"
		}
		packet := func(payload string) string { return fmt.Sprintf("%04x%s", len(payload)+4, payload) }
		advertisement := packet("# service=git-upload-pack\n") + "0000" +
			packet(id+" HEAD\x00object-format="+format+"\n") +
			packet(id+" refs/heads/v1\n") + packet(id+" refs/tags/v1\n") +
			packet(id+" refs/heads/v2\n") +
			packet(strings.Repeat("b", width)+" refs/tags/v2\n") +
			packet(id+" refs/tags/v2^{}\n") +
			packet(strings.Repeat("b", width)+" refs/tags/heads/v2\n") +
			packet(id+" refs/tags/heads/v2^{}\n") + "0000"
		client := newListingClient(t, Options{Transport: transport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "github.com" {
				return respond(r, http.StatusOK, gitwire.ContentType, advertisement), nil
			}
			return nil, fmt.Errorf("unexpected request %s", r.URL)
		})}, nativeResolver{})
		ctx, session := network.WithSession(t.Context(), network.Options{})
		resolver := references.BindRepositoryAccess(nativeResolver{}, client)
		for _, tc := range []struct{ kind, name, want string }{
			{"action", "refs/heads/v1", "refs/heads/v1"},
			{"action", "refs/tags/v1", "refs/tags/v1"},
			{"action", "v1", "refs/tags/v1"},
			{"action", "v2", "refs/tags/v2"},
			{"action", "heads/v2", "refs/heads/v2"},
			{"workflow", "v1", "refs/tags/v1"},
			{"workflow", "v2", "refs/tags/v2"},
		} {
			result, err := resolver.Resolve(ctx, references.Request{Version: 1, Repository: "example/action", Ref: tc.name, Kind: tc.kind})
			if err != nil || result.SelectedRef != tc.want || result.Commit != id {
				t.Fatalf("%s/%s: %+v, %v", tc.kind, tc.name, result, err)
			}
			if len(session.Warnings()) != 0 {
				t.Fatalf("same target produced warning: %v", session.Warnings())
			}
		}
	}
}

func TestV2SupplementalReferenceIsLiteral(t *testing.T) {
	t.Parallel()
	packet := func(payload string) string { return fmt.Sprintf("%04x%s", len(payload)+4, payload) }
	discovery := packet("version 2\n") + packet("ls-refs\n") + packet("fetch=shallow\n") + "0000"
	const name = "refs/tags/other"
	listings := 0
	client, err := New(Options{Transport: transport(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet && r.URL.Host+r.URL.RequestURI() == gitDiscoveryRequest {
			return respond(r, http.StatusOK, gitwire.ContentType, discovery), nil
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		if !strings.Contains(string(body), "command=ls-refs") {
			t.Errorf("unexpected object request: %q", body)
			return nil, errors.New("unexpected object request")
		}
		listings++
		const result = "application/x-git-upload-pack-result"
		if listings == 1 {
			return respond(r, http.StatusOK, result, packet(branchTip+" refs/heads/main\n")+"0000"), nil
		}
		if strings.Count(string(body), "ref-prefix ") != 1 || !strings.Contains(string(body), "ref-prefix "+name+"\n") {
			t.Errorf("expected only %s, got %q", name, body)
		}
		return respond(r, http.StatusOK, result, packet(tagObject+" "+name+"\n")+"0000"), nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	request := references.Request{Version: 1, Repository: "example/action", Ref: "main"}
	session, err := client.Open(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if id, found, err := session.Reference(ctx, name); err != nil || !found || id != tagObject {
			t.Fatalf("reference = %q, %t, %v", id, found, err)
		}
	}
	if _, err := session.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Open(ctx, request); err != nil {
		t.Fatal(err)
	}
	if listings != 3 {
		t.Fatalf("got %d listings, want initial lookup, literal lookup and recheck", listings)
	}
}
