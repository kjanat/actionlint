package references_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/checking/rules/security"
	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/input/references/github"
	"actionlint.kjanat.dev/v2/internal/model/checkinputs"
	"actionlint.kjanat.dev/v2/internal/model/repository"
	"actionlint.kjanat.dev/v2/internal/model/workflows/facts"
	"actionlint.kjanat.dev/v2/internal/results"
)

type pinMetadataTransport func(*http.Request) (*http.Response, error)

func (f pinMetadataTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type movingPinResolver struct {
	calls                 atomic.Int32
	checked, moved, stamp string
}

func (r *movingPinResolver) Resolve(_ context.Context, req references.Request) (references.ResolutionRecord, error) {
	r.calls.Add(1)
	commit := r.moved
	if req.ExpectedRepositoryID == knownRepositoryID(42) {
		commit = r.checked
	}
	return references.ResolutionRecord{Version: 1, Repository: req.Repository, Commit: commit, SelectedObject: commit, SelectedRef: "refs/tags/v1", ObservedAt: r.stamp, FetchLog: json.RawMessage(`{}`)}, nil
}

func TestCommitPinUsesTheRevisionCheckedForInputs(t *testing.T) {
	t.Parallel()
	const repo = "example/action"
	for _, tc := range []struct {
		name, path, uses, jobs, manifest, inputRule string
		rejected                                    bool
	}{
		{
			name: "action", path: "action.yml", uses: repo + "@v1", inputRule: "unknown-input",
			jobs:     "  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: %s\n        with: {extra: value}\n",
			manifest: "name: test\ndescription: test\ninputs:\n  token: {description: token}\nruns: {using: composite, steps: []}\n",
		},
		{
			name: "workflow", path: ".github/workflows/build.yml", uses: repo + "/.github/workflows/build.yml@v1", inputRule: "workflow-call",
			jobs:     "  test:\n    uses: %s\n    with: {extra: value}\n",
			manifest: "on: {workflow_call: {inputs: {token: {type: string}}}}\njobs: {test: {runs-on: ubuntu-latest, steps: [{run: echo ok}]}}\n",
		},
		{
			name: "rejected action withholds its pin", path: "action.yml", uses: repo + "@v1", inputRule: "unknown-input",
			jobs:     "  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: %s\n        with: {extra: value}\n",
			manifest: "name: &label rejected\ndescription: rejected\ninputs: {token: {description: token}}\nruns: {using: node24, main: index.js}\n",
			rejected: true,
		},
		{
			name: "rejected workflow withholds its pin", path: ".github/workflows/build.yml", uses: repo + "/.github/workflows/build.yml@v1", inputRule: "workflow-call",
			jobs:     "  test:\n    uses: %s\n    with: {extra: value}\n",
			manifest: "on: push\njobs: {test: {runs-on: ubuntu-latest, steps: [{run: echo ok}]}}\n",
			rejected: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			resolver := &movingPinResolver{checked: strings.Repeat("a", 40), moved: strings.Repeat("b", 40), stamp: "2026-11-12T00:00:00Z"}
			provider, err := github.New(github.Options{Mirrors: references.NoMirrors, Transport: pinMetadataTransport(func(req *http.Request) (*http.Response, error) {
				status, body := http.StatusOK, ""
				const api = "api.github.com/repos/" + repo
				switch req.URL.Host + req.URL.RequestURI() {
				case "github.com/" + repo + ".git/info/refs?service=git-upload-pack":
					status = http.StatusServiceUnavailable
				case "api.github.com/rate_limit":
					body = fmt.Sprintf(`{"resources":{"core":{"remaining":10,"reset":%d}}}`, time.Now().Add(time.Hour).Unix())
				case api:
					body = `{"id":42,"full_name":"example/action"}`
				case api + "/git/commits/" + resolver.checked:
					body = fmt.Sprintf(`{"sha":%q}`, resolver.checked)
				case api + "/contents/" + tc.path + "?ref=" + resolver.checked:
					body = tc.manifest
				default:
					t.Errorf("unexpected request %s", req.URL)
					return nil, errors.New("unexpected request")
				}
				return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			content := "on: push\npermissions: {}\njobs:\n" + fmt.Sprintf(tc.jobs, tc.uses)
			result, err := checking.Check(t.Context(), checking.Options{WorkingDir: t.TempDir(), SkipProjectConfig: true, RemoteActions: provider, Resolver: resolver, SuggestCommitPins: true}, checkrequest.Request{Kind: checkrequest.Stdin, Name: "workflow.yml", Reader: strings.NewReader(content)})
			if err != nil {
				t.Fatal(err)
			}
			var inputFinding, pinFinding, rejectionFinding bool
			wantProvenance := "commit " + resolver.checked + " (repository ID 42, observed " + resolver.stamp + ")"
			wantEdit := strconv.Quote(strings.TrimSuffix(tc.uses, "@v1") + "@" + resolver.checked)
			for _, diagnostic := range result.Diagnostics {
				if strings.Contains(diagnostic.Message, "has invalid metadata") && strings.Contains(diagnostic.Message, "anchor") ||
					diagnostic.Rule == "workflow-call" && strings.Contains(diagnostic.Message, "error while parsing reusable workflow") {
					rejectionFinding = true
				}
				if diagnostic.Rule == tc.inputRule && strings.Contains(diagnostic.Message, `input "extra" is not defined`) {
					inputFinding = true
				}
				if diagnostic.Rule != "remote-resolution" {
					continue
				}
				pinFinding = true
				if !strings.Contains(diagnostic.Message, wantProvenance) {
					t.Errorf("pin provenance = %q, want %q", diagnostic.Message, wantProvenance)
				}
				if tc.rejected {
					if diagnostic.Code != "pin-withheld" || len(diagnostic.Fixes) != 0 {
						t.Errorf("rejected metadata generated a pin edit: %+v", diagnostic)
					}
				} else if diagnostic.Code != "pin-available" ||
					len(diagnostic.Fixes) != 1 || len(diagnostic.Fixes[0].Edits) != 1 || diagnostic.Fixes[0].Edits[0].Replacement != wantEdit {
					t.Errorf("pin diagnostic = %+v, want edit %s", diagnostic, wantEdit)
				}
			}
			if !pinFinding || inputFinding == tc.rejected || rejectionFinding != tc.rejected || resolver.calls.Load() != 1 {
				t.Errorf("resolver calls = %d, diagnostics = %+v", resolver.calls.Load(), result.Diagnostics)
			}
			if tc.rejected && tc.inputRule == "unknown-input" {
				address := "https://github.com/" + repo + "/blob/" + resolver.checked + "/action.yml"
				if got := string(result.CapturedSources[address].Content); got != tc.manifest {
					t.Errorf("captured rejected action = %q", got)
				}
			}
		})
	}
}

type fakeResolver struct {
	requests []references.Request
	err      error
	tree     bool
	ids      []repository.ID
}

func knownRepositoryID(value uint64) repository.ID {
	id, err := repository.KnownID(value)
	if err != nil {
		panic(err)
	}
	return id
}

func TestCheckingSessionPreparesResolverFacts(t *testing.T) {
	t.Parallel()
	for _, partial := range []bool{false, true} {
		name := "complete"
		if partial {
			name = "partial"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			provider := &fakeResolver{}
			wantRequests := 1
			steps := "      - uses: owner/repo@v1\n"
			if partial {
				wantRequests = 2
				provider.ids = []repository.ID{knownRepositoryID(42), knownRepositoryID(43)}
				steps += "      - uses: owner/repo@v2\n"
			}
			content := "on: push\npermissions: {}\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n" + steps
			result, err := checking.Check(t.Context(), checking.Options{WorkingDir: t.TempDir(), SkipProjectConfig: true, Resolver: provider, SuggestCommitPins: true}, checkrequest.Request{Kind: checkrequest.Stdin, Reader: strings.NewReader(content)})
			if (err != nil) != partial || result == nil {
				t.Fatalf("wrong session outcome: %v", err)
			}
			count := 0
			for _, finding := range result.Diagnostics {
				if finding.Rule != "remote-resolution" {
					continue
				}
				count++
				if finding.Reference == nil || finding.Reference.Revision == "" || len(finding.Fixes) != 1 {
					t.Fatalf("resolution lost captured identity or fix: %+v", finding)
				}
			}
			if count != 1 || len(provider.requests) != wantRequests {
				t.Fatalf("prepared resolutions not checked: count=%d requests=%v error=%v", count, provider.requests, err)
			}
		})
	}
}

func TestDisabledResolutionDoesNotCallProvider(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	config := filepath.Join(root, "actionlint.yml")
	if err := os.WriteFile(config, []byte("lint: {rules: {security: {remote-resolution: off}}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	provider := &fakeResolver{err: errors.New("disabled resolution called provider")}
	content := "on: push\npermissions: {}\njobs: {test: {runs-on: ubuntu-latest, steps: [{uses: owner/repo@v1}]}}\n"
	_, err := checking.Check(t.Context(), checking.Options{WorkingDir: root, ConfigFile: config, Resolver: provider, SuggestCommitPins: true}, checkrequest.Request{Kind: checkrequest.Stdin, Reader: strings.NewReader(content)})
	if err != nil || len(provider.requests) != 0 {
		t.Fatalf("disabled resolution acquired input: requests=%v error=%v", provider.requests, err)
	}
}

func (f *fakeResolver) Resolve(_ context.Context, r references.Request) (references.ResolutionRecord, error) {
	f.requests = append(f.requests, r)
	result := references.ResolutionRecord{Version: 1, Repository: r.Repository, FetchLog: json.RawMessage(`{}`), RepositoryID: knownRepositoryID(42), ObservedAt: "2026-10-16T00:00:00Z"}
	if len(f.ids) >= len(f.requests) {
		result.RepositoryID = f.ids[len(f.requests)-1]
	}
	if !f.tree {
		result.Commit = strings.Repeat("a", 40)
	} else {
		result.Tree = strings.Repeat("b", 40)
	}
	return result, f.err
}

func TestConsumerAndPinProvenance(t *testing.T) {
	t.Parallel()
	provider := &fakeResolver{}
	rule := newReferenceCheck(provider)
	ref := sourcetext.Reference{Document: "workflow.yml", Revision: "revision", Node: "step", Address: "jobs.build.steps[0]"}
	input := checkinputs.AnalyzerInput{Path: "workflow.yml", Reference: ref, Dependencies: []facts.Dependency{
		{Reference: ref, Uses: "owner/repo/path@v1", Kind: "action", Start: sourcetext.Position{Line: 1, Column: 1}, End: sourcetext.Position{Line: 1, Column: 24}},
		{Reference: ref, Uses: "owner/repo/.github/workflows/build.yml@v1", Kind: "workflow"},
		{Uses: "./local", Kind: "action"},
	}}
	findings, err := rule.AnalyzeDocument(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	if len(provider.requests) != 2 || provider.requests[0].Kind != "action" || provider.requests[1].Kind != "workflow" {
		t.Fatal(provider.requests)
	}
	if len(findings) != 2 || findings[0].Reference.Node != "step" || findings[0].Fixes[0].Revisions[input.Path] != "revision" || !strings.Contains(findings[0].Fixes[0].Edits[0].Replacement, "owner/repo/path@"+strings.Repeat("a", 40)) {
		t.Fatal(findings)
	}
	provider.tree = true
	findings, err = rule.AnalyzeDocument(t.Context(), input)
	if err != nil || len(findings) != 0 {
		t.Fatalf("tree became commit fix: %v %v", findings, err)
	}
}

func TestRepositoryIdentityAcrossDocuments(t *testing.T) {
	t.Parallel()
	provider := &fakeResolver{ids: []repository.ID{knownRepositoryID(42), knownRepositoryID(43), knownRepositoryID(43)}}
	rule := newReferenceCheck(provider)
	first := checkinputs.AnalyzerInput{Dependencies: []facts.Dependency{{Uses: "Owner/Repo@v1", Kind: "action"}}}
	second := checkinputs.AnalyzerInput{Dependencies: []facts.Dependency{{Uses: "owner/repo/.github/workflows/build.yml@v2", Kind: "workflow"}}}
	if findings, err := rule.AnalyzeDocument(t.Context(), first); err != nil || len(findings) != 1 {
		t.Fatalf("initial resolution failed: %v, %v", findings, err)
	}
	if findings, err := rule.AnalyzeDocument(t.Context(), second); err == nil || len(findings) != 0 {
		t.Fatalf("repository identity changed: %v, %v", findings, err)
	}
	if !provider.requests[0].ExpectedRepositoryID.IsZero() || provider.requests[1].ExpectedRepositoryID != knownRepositoryID(42) {
		t.Fatalf("repository identity not forwarded: %+v", provider.requests)
	}
	fresh := newReferenceCheck(provider)
	if findings, err := fresh.AnalyzeDocument(t.Context(), second); err != nil || len(findings) != 1 || !provider.requests[2].ExpectedRepositoryID.IsZero() {
		t.Fatalf("identity leaked into fresh session: %v, %v, %+v", findings, err, provider.requests)
	}
}

func TestUnknownRepositoryIDsAreComparedByName(t *testing.T) {
	t.Parallel()
	provider := &fakeResolver{ids: []repository.ID{{}, knownRepositoryID(42), {}, knownRepositoryID(42)}}
	rule := newReferenceCheck(provider)
	for _, uses := range []string{"Owner/Repo@v1", "owner/repo@v2", "owner/repo@v3", "OWNER/REPO@v4"} {
		findings, err := rule.AnalyzeDocument(t.Context(), checkinputs.AnalyzerInput{Dependencies: []facts.Dependency{{Uses: uses, Kind: "action"}}})
		if err != nil || len(findings) != 1 {
			t.Fatalf("%s: %v, %v", uses, findings, err)
		}
		if uses == "Owner/Repo@v1" && findings[0].Message != "Owner/Repo@v1 resolves to commit "+strings.Repeat("a", 40)+" (observed 2026-10-16T00:00:00Z)" {
			t.Fatalf("message without repository ID = %q", findings[0].Message)
		}
	}
	want := []repository.ID{{}, {}, knownRepositoryID(42), knownRepositoryID(42)}
	for i, request := range provider.requests {
		if request.ExpectedRepositoryID != want[i] {
			t.Fatalf("request %d expected repository ID = %+v, want %+v", i, request.ExpectedRepositoryID, want[i])
		}
	}
}

func TestRepositoryIdentityRetainsPartialFindings(t *testing.T) {
	t.Parallel()
	provider := &fakeResolver{ids: []repository.ID{knownRepositoryID(42), knownRepositoryID(43)}}
	rule := newReferenceCheck(provider)
	input := checkinputs.AnalyzerInput{Dependencies: []facts.Dependency{{Uses: "Owner/Repo@v1", Kind: "action"}, {Uses: "owner/repo@v2", Kind: "action"}}}
	findings, err := rule.AnalyzeDocument(t.Context(), input)
	if err == nil || len(findings) != 1 {
		t.Fatalf("inconsistent pins accepted or partial findings lost: %v, %v", findings, err)
	}
}

func TestCheckedRepositoryIdentitiesPrecedeStandaloneResolution(t *testing.T) {
	t.Parallel()
	checked := facts.Dependency{Uses: "Owner/Repo/checked@v1", Kind: "action"}
	gap := facts.Dependency{Uses: "owner/repo/gap@v2", Kind: "action"}
	independent := facts.Dependency{Uses: "another/action@v3", Kind: "action"}
	for _, tc := range []struct {
		name         string
		dependencies []facts.Dependency
	}{
		{"unchecked first", []facts.Dependency{gap, checked, independent}},
		{"checked first", []facts.Dependency{checked, gap, independent}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			provider := &fakeResolver{ids: []repository.ID{knownRepositoryID(43)}}
			check := newReferenceCheck(provider)
			input := checkinputs.AnalyzerInput{Dependencies: tc.dependencies, ResolvedDependencies: []facts.ResolvedDependency{
				checkedSelection(checked, "v1", 42),
				checkedSelection(independent, "v3", 99),
			}}
			findings, err := check.AnalyzeDocument(t.Context(), input)
			if err == nil || !strings.Contains(err.Error(), gap.Uses) || len(provider.requests) != 1 || provider.requests[0].ExpectedRepositoryID != knownRepositoryID(42) {
				t.Fatalf("standalone resolution = %v, requests = %+v", err, provider.requests)
			}
			if len(findings) != 2 || !strings.Contains(findings[0].Message, checked.Uses) || !strings.Contains(findings[1].Message, independent.Uses) {
				t.Errorf("expected both checked suggestions, got %+v", findings)
			}
		})
	}
}

func TestCheckedRepositoryConflictAcrossDocuments(t *testing.T) {
	t.Parallel()
	provider := &fakeResolver{ids: []repository.ID{knownRepositoryID(43)}}
	check := newReferenceCheck(provider)
	gap := facts.Dependency{Uses: "owner/repo/gap@v2", Kind: "action"}
	checked := facts.Dependency{Uses: "Owner/Repo/checked@v1", Kind: "action"}
	independent := facts.Dependency{Uses: "another/action@v3", Kind: "action"}
	standalone := checkinputs.AnalyzerInput{Dependencies: []facts.Dependency{gap}}
	if findings, err := check.AnalyzeDocument(t.Context(), standalone); err != nil || len(findings) != 1 {
		t.Fatalf("standalone document = %+v, %v", findings, err)
	}
	input := checkinputs.AnalyzerInput{Dependencies: []facts.Dependency{checked, independent}, ResolvedDependencies: []facts.ResolvedDependency{
		checkedSelection(checked, "v1", 42),
		checkedSelection(independent, "v3", 99),
	}}
	if findings, err := check.AnalyzeDocument(t.Context(), input); err == nil || !strings.Contains(err.Error(), checked.Uses) ||
		len(findings) != 1 || !strings.Contains(findings[0].Message, independent.Uses) {
		t.Errorf("conflicting checked document = %+v, %v", findings, err)
	}
	if findings, err := check.AnalyzeDocument(t.Context(), standalone); err == nil || len(findings) != 0 || len(provider.requests) != 1 {
		t.Errorf("later standalone document = %+v, %v, requests = %+v", findings, err, provider.requests)
	}
}

func checkedSelection(dependency facts.Dependency, ref string, id uint64) facts.ResolvedDependency {
	return facts.ResolvedDependency{
		Dependency: dependency, Ref: ref, RepositoryID: knownRepositoryID(id),
		Commit: strings.Repeat("b", 40), ObservedAt: "2026-11-12T00:00:00Z",
	}
}

type concurrentIdentityResolver struct {
	started chan struct{}
	release chan struct{}
	count   atomic.Uint64
}

func (r *concurrentIdentityResolver) Resolve(ctx context.Context, request references.Request) (references.ResolutionRecord, error) {
	id := r.count.Add(1)
	r.started <- struct{}{}
	select {
	case <-r.release:
		return references.ResolutionRecord{Version: 1, Repository: request.Repository, RepositoryID: knownRepositoryID(id), Commit: strings.Repeat("a", 40), ObservedAt: "2026-10-16T00:00:00Z", FetchLog: json.RawMessage(`{}`)}, nil
	case <-ctx.Done():
		return references.ResolutionRecord{}, ctx.Err()
	}
}

func TestRepositoryIdentityConcurrentFirstResults(t *testing.T) {
	t.Parallel()
	provider := &concurrentIdentityResolver{started: make(chan struct{}, 2), release: make(chan struct{})}
	rule := newReferenceCheck(provider)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	type outcome struct {
		findings []results.Diagnostic
		err      error
	}
	results := make(chan outcome, 2)
	for _, uses := range []string{"Owner/Repo@v1", "owner/repo@v2"} {
		go func() {
			findings, err := rule.AnalyzeDocument(ctx, checkinputs.AnalyzerInput{Dependencies: []facts.Dependency{{Uses: uses, Kind: "action"}}})
			results <- outcome{findings: findings, err: err}
		}()
	}
	for range 2 {
		select {
		case <-provider.started:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	close(provider.release)
	succeeded, rejected, findings := 0, 0, 0
	for range 2 {
		result := <-results
		findings += len(result.findings)
		if result.err == nil {
			succeeded++
		} else {
			rejected++
		}
	}
	if succeeded != 1 || rejected != 1 || findings != 1 {
		t.Fatalf("concurrent identities mixed: successes=%d rejected=%d findings=%d", succeeded, rejected, findings)
	}
}

func TestConsumerSkipsUnsupportedReferences(t *testing.T) {
	t.Parallel()
	for _, uses := range []string{
		"owner/@v1", "https://host/owner/repo@v1", "owner/repo@", "/repo@v1",
		"owner/repo", "owner/repo/../action@v1", "owner/repo@${{ inputs.ref }}",
		"./local", "$/action@v1", "docker://alpine:3", "self:owner/repo@v1",
	} {
		t.Run(uses, func(t *testing.T) {
			t.Parallel()
			provider := &fakeResolver{err: errors.New("unsupported reference reached provider")}
			rule := newReferenceCheck(provider)
			findings, err := rule.AnalyzeDocument(t.Context(), checkinputs.AnalyzerInput{Dependencies: []facts.Dependency{{Uses: uses, Kind: "action"}}})
			if err != nil || len(findings) != 0 || len(provider.requests) != 0 {
				t.Fatalf("unsupported reference resolved: requests=%v findings=%v error=%v", provider.requests, findings, err)
			}
		})
	}
}

// The runner drops empty path segments, so owner//repo@v1 runs owner/repo@v1.
func TestConsumerResolvesEmptyPathSegmentsLikeRunner(t *testing.T) {
	t.Parallel()
	provider := &fakeResolver{}
	rule := newReferenceCheck(provider)
	findings, err := rule.AnalyzeDocument(t.Context(), checkinputs.AnalyzerInput{Dependencies: []facts.Dependency{{Uses: "owner//repo@v1", Kind: "action"}}})
	if err != nil || len(findings) != 1 || len(provider.requests) != 1 {
		t.Fatalf("reference not resolved: %v %v %+v", findings, err, provider.requests)
	}
	want := references.Request{Version: 1, Repository: "owner/repo", Ref: "v1", Kind: "action"}
	if provider.requests[0] != want {
		t.Fatalf("request = %+v, want %+v", provider.requests[0], want)
	}
}

func TestConsumerPreservesSubpathAndRef(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"action", "workflow"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			provider := &fakeResolver{}
			rule := newReferenceCheck(provider)
			uses := "Owner/Repo/.github/workflows/build.yml@feature/release"
			findings, err := rule.AnalyzeDocument(t.Context(), checkinputs.AnalyzerInput{Dependencies: []facts.Dependency{{Uses: uses, Kind: kind}}})
			if err != nil || len(findings) != 1 || len(provider.requests) != 1 {
				t.Fatalf("valid reference not resolved: %v %v %+v", findings, err, provider.requests)
			}
			want := references.Request{Version: 1, Repository: "Owner/Repo", Ref: "feature/release", Kind: kind}
			if provider.requests[0] != want {
				t.Fatalf("request = %+v, want %+v", provider.requests[0], want)
			}
		})
	}
}

type referenceCheck struct {
	session *references.ResolutionSession
	rule    results.Analyzer
}

func newReferenceCheck(provider references.Resolver) referenceCheck {
	return referenceCheck{session: references.NewResolutionSession(provider), rule: security.NewResolvedReferenceCheck()}
}

func (check referenceCheck) AnalyzeDocument(ctx context.Context, input checkinputs.AnalyzerInput) ([]results.Diagnostic, error) {
	resolved, preparationErr := check.session.ResolveDependencies(ctx, input.Dependencies, input.ResolvedDependencies...)
	input.ResolvedDependencies = resolved
	findings, checkErr := check.rule.AnalyzeDocument(ctx, input)
	return findings, errors.Join(preparationErr, checkErr)
}
