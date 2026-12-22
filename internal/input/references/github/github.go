// Package github downloads action and reusable-workflow metadata.
package github

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"actionlint.kjanat.dev/v2/internal/integrations/network"

	"actionlint.kjanat.dev/v2/internal/base/files"
	"actionlint.kjanat.dev/v2/internal/base/sha256hex"
	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp/accounting"
	"actionlint.kjanat.dev/v2/internal/model/availability"
	"actionlint.kjanat.dev/v2/internal/model/repository"
	gitremoterefs "github.com/kjanat/git-remote-refs"
	"golang.org/x/sync/semaphore"
)

type Mode string

const (
	Off     Mode = "off"
	Offline Mode = "offline"
	Online  Mode = "online"
)

// Options never lets a token reach the cache or a returned failure.
type Options struct {
	Mode                     Mode
	CacheDir                 string
	Token                    string
	Resolver                 func() references.Resolver
	Transport                http.RoundTripper
	Mirrors                  references.MirrorAccess
	ReferenceCollisionPolicy ReferenceCollisionPolicy
}

type GitHub struct {
	mode                       Mode
	cacheDir, token            string
	resolver                   func() references.Resolver
	client                     *http.Client
	gitRemoteRefs              *gitremoterefs.Client
	listings                   *refListings
	directories                *directoryBatches
	selections                 *namedSelections
	verifiedCommits            *verifiedCommitsOfRepositories
	requests                   *semaphore.Weighted
	mirrors                    references.MirrorAccess
	referenceCollisionPolicy   ReferenceCollisionPolicy
	excludedMirrorRepositories []string

	pauseBeforeRetryingTransientFailure time.Duration
}

const (
	maxBody             = 1 << 20
	maxCache            = 8 << 20
	concurrentTransfers = 16
	lookupBudget        = 30 * time.Second
	requestTimeout      = 15 * time.Second
)

func newHTTPClientRefusingRedirects(transport http.RoundTripper, timeout time.Duration) *http.Client {
	return &http.Client{Transport: transport, Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func New(options Options) (*GitHub, error) {
	if options.ReferenceCollisionPolicy > ReferenceCollisionWarnAll {
		return nil, errors.New("invalid GitHub reference collision policy")
	}
	if options.Mirrors > references.NoMirrors {
		return nil, errors.New("invalid metadata mirror access")
	}
	if options.Mode == "" {
		options.Mode = Online
	}
	if options.Mode != Off && options.Mode != Offline && options.Mode != Online {
		return nil, errors.New("action metadata mode must be off, offline or online")
	}
	if strings.ContainsAny(options.Token, "\r\n\x00") {
		return nil, errors.New("invalid GitHub credential header")
	}
	gitRemoteRefs, err := newGitRemoteRefsClient(options.Transport, options.Token, requestTimeout)
	if err != nil {
		return nil, err
	}
	return &GitHub{mode: options.Mode, cacheDir: options.CacheDir, token: options.Token, resolver: options.Resolver, client: newHTTPClientRefusingRedirects(accounting.TrackHTTPRequests(options.Transport), requestTimeout), gitRemoteRefs: gitRemoteRefs, listings: newRefListings(), directories: &directoryBatches{pending: make(map[directoryRevision]*directoryBatch)}, selections: &namedSelections{}, verifiedCommits: &verifiedCommitsOfRepositories{}, requests: semaphore.NewWeighted(concurrentTransfers), mirrors: options.Mirrors, referenceCollisionPolicy: options.ReferenceCollisionPolicy, pauseBeforeRetryingTransientFailure: 250 * time.Millisecond}, nil
}

func fullObjectID(value string) bool {
	if len(value) != 40 && len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func sameObjectFormat(id, other string) bool {
	return len(id) == len(other) && fullObjectID(id) && fullObjectID(other)
}

// Lookup natively acquires full Git object IDs; named refs use a resolver.
func (g *GitHub) Lookup(ctx context.Context, ref actions.Reference) (actions.Manifest, error) {
	file, err := g.lookupFile(ctx, ref, "action", []string{"action.yml", "action.yaml"})
	if err != nil {
		return actions.Manifest{}, err
	}
	if !file.Available() {
		return actions.UnavailableManifest(file.missing), nil
	}
	if file.dockerfileOnly() {
		return actions.DockerfileOnly(file.selection)
	}
	return actions.NewManifestFile(file.selection, file.filename, []byte(file.content))
}

func (g *GitHub) lookupFile(ctx context.Context, ref actions.Reference, kind string, filenames []string) (repositoryFile, error) {
	if err := ctx.Err(); err != nil {
		return repositoryFile{}, err
	}
	if g.mode == Off {
		return unavailableFile(availability.LookupDisabled()), nil
	}
	if ref.Host() != "github.com" {
		return unavailableFile(availability.UnsupportedHost()), nil
	}
	evidence := g.selections.repository(ref.Repository())
	if evidence.isReplaced() {
		return unavailableFile(availability.Failed()), nil
	}
	if g.mode == Offline || network.Settings(ctx).Offline {
		var file repositoryFile
		var err error
		if !fullObjectID(ref.Ref()) {
			file, err = g.offlineNamed(ctx, ref, kind, filenames)
		} else {
			file, err = g.offline(ctx, ref, filenames)
			if err == nil && !file.Available() && file.missing.Reason() == availability.CacheMissReason {
				named, namedErr := g.offlineNamed(ctx, ref, kind, filenames)
				if namedErr != nil || named.Available() {
					file, err = named, namedErr
				}
			}
		}
		return evidence.accept(file, err)
	}
	if !fullObjectID(ref.Ref()) && g.resolver == nil {
		return unavailableFile(availability.ResolverNotConfigured()), nil
	}
	budgeted, stop := network.StartLookupBudget(ctx, lookupBudget)
	defer stop()
	var (
		file repositoryFile
		err  error
	)
	if fullObjectID(ref.Ref()) {
		file, err = g.lookupCommitFile(budgeted, ref, kind, filenames)
	} else {
		file, err = g.lookupNamedFile(budgeted, ref, kind, filenames)
	}
	if errors.Is(err, errEnvironment) {
		fallback, _ := errors.AsType[restFallbackAfterListingError](err)
		file, err = g.lookupFileREST(budgeted, ref, kind, filenames, fallback)
	}
	if err != nil && ctx.Err() == nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		return unavailableFile(availability.Failed()), nil
	}
	return evidence.accept(file, err)
}

func (g *GitHub) lookupCommitFile(ctx context.Context, ref actions.Reference, kind string, filenames []string) (repositoryFile, error) {
	if pinned, ok := g.selections.lookup(ref, kind); ok {
		return g.fetchResolvedFile(ctx, ref, kind, filenames, pinned)
	}
	if len(ref.Ref()) == 64 {
		listing, missing, err := g.listings.getForRef(ctx, g, ref.Repository(), requiredRefListing, ref.Ref())
		if errors.Is(err, errEnvironment) {
			err = restFallbackAfterListingError{cause: err}
		}
		if err != nil || missing != nil {
			return unavailable(missing, err)
		}
		if !objectIDMatchesFormat(ref.Ref(), listing.objectFormat) {
			if g.resolver == nil {
				return unavailableFile(availability.ResolverNotConfigured()), nil
			}
			return g.resolveListedFile(ctx, ref, kind, filenames, listing, repository.ID{})
		}
	}
	if kind == "workflow" && ref.Ref() != strings.ToLower(ref.Ref()) {
		return unavailableFile(availability.Failed()), nil
	}
	commit := strings.ToLower(ref.Ref())
	record, exists, err := g.cached(ctx, ref, repository.ID{}, commit, filenames)
	if err != nil && ctx.Err() != nil {
		return repositoryFile{}, ctx.Err()
	}
	if exists {
		if file, valid := cachedRepositoryFile(ref, record); valid {
			return file, nil
		}
	}
	return g.fetchSelectedFile(ctx, ref, kind, filenames, repository.ID{}, commit, commit, actions.ObjectRoute(), time.Now().UTC().Format(time.RFC3339Nano))
}

func (g *GitHub) lookupNamedFile(ctx context.Context, ref actions.Reference, kind string, filenames []string) (repositoryFile, error) {
	if pinned, ok := g.selections.lookup(ref, kind); ok {
		return g.fetchResolvedFile(ctx, ref, kind, filenames, pinned)
	}
	listing, missing, err := g.listings.getForRef(ctx, g, ref.Repository(), requiredRefListing, ref.Ref())
	if errors.Is(err, errEnvironment) {
		err = restFallbackAfterListingError{cause: err}
	}
	if err != nil || missing != nil {
		return unavailable(missing, err)
	}
	return g.resolveListedFile(ctx, ref, kind, filenames, listing, repository.ID{})
}

func (g *GitHub) resolveListedFile(ctx context.Context, ref actions.Reference, kind string, filenames []string, listing *refListing, expectedID repository.ID) (repositoryFile, error) {
	resolved, err := g.resolveWithRepositoryAccess(ctx, &repositoryAccessOfOneLookup{github: g, listing: listing}, references.Request{Version: 1, Repository: ref.Repository(), Ref: ref.Ref(), Kind: kind, ExpectedRepositoryID: expectedID})
	if err != nil {
		return unavailableError(err)
	}
	commit, object, route, missing := selectResolution(ref, kind, resolved, expectedID)
	if missing != nil {
		return unavailableFile(*missing), nil
	}
	if !objectIDMatchesFormat(commit, listing.objectFormat) || object != "" && !objectIDMatchesFormat(object, listing.objectFormat) {
		return unavailableFile(availability.InvalidResolverResult()), nil
	}
	candidate := namedSelection{
		resolverRepositoryID: resolved.RepositoryID, commit: commit, object: object, observedAt: resolved.ObservedAt, route: route,
	}
	if candidate.resolverRepositoryID.IsZero() && expectedID.IsZero() && g.selections.repository(ref.Repository()).hasObservedIdentity() {
		verified, missing, err := g.admittedRESTRepositoryIdentity(withRESTMetadataRequestOptions(ctx, kind), ref)
		if err != nil {
			return unavailable(nil, err)
		}
		if missing == nil {
			candidate.restConfirmedRepositoryID = verified.id
		} else if g.selections.repository(ref.Repository()).isReplaced() {
			return unavailableFile(availability.Failed()), nil
		}
	}
	selection, compatible := g.selections.pin(ref, kind, candidate)
	if !compatible {
		return unavailableFile(availability.Failed()), nil
	}
	return g.fetchResolvedFile(ctx, ref, kind, filenames, selection)
}

func (g *GitHub) fetchResolvedFile(ctx context.Context, ref actions.Reference, kind string, filenames []string, selection namedSelection) (repositoryFile, error) {
	evidence := g.selections.repository(ref.Repository())
	id := selection.resolverRepositoryID
	if !evidence.compatible(id) {
		return unavailableFile(availability.Failed()), nil
	}
	if id.IsZero() {
		id = selection.restConfirmedRepositoryID
	}
	record, exists, err := g.cached(ctx, ref, id, selection.commit, filenames)
	if err != nil && ctx.Err() != nil {
		return repositoryFile{}, ctx.Err()
	}
	if exists {
		if !strings.EqualFold(record.Commit, selection.commit) {
			return unavailableFile(availability.Failed()), nil
		}
		if id.IsZero() {
			id = record.RepositoryID
		}
		file, valid := selectedFile(ref, ref.Repository(), kind, id, selection.commit, selection.object, selection.route, selection.observedAt)
		if !valid {
			return unavailableFile(availability.Failed()), nil
		}
		file.filename, file.content = record.Filename, record.Content
		return g.publishFile(ctx, file, false)
	}
	return g.fetchSelectedFile(ctx, ref, kind, filenames, id, selection.commit, selection.object, selection.route, selection.observedAt)
}

func selectResolution(ref actions.Reference, kind string, resolved references.ResolutionRecord, learned repository.ID) (string, string, actions.Route, *availability.Unavailability) {
	invalid := availability.InvalidResolverResult()
	if resolved.Version != 1 || resolved.Error != "" || resolved.RepositoryID.Conflicts(learned) || !strings.EqualFold(resolved.Repository, ref.Repository()) || !fullObjectID(resolved.Commit) || resolved.Tree != "" || resolved.ObservedAt == "" || len(resolved.FetchLog) == 0 {
		return "", "", actions.Route{}, &invalid
	}
	route := actions.ObjectRoute()
	if kind == "action" {
		if !sameObjectFormat(resolved.SelectedObject, resolved.Commit) {
			return "", "", actions.Route{}, &invalid
		}
		if resolved.SelectedRef != "" || !strings.EqualFold(ref.Ref(), resolved.SelectedObject) {
			var err error
			if route, err = actions.RefRoute(resolved.SelectedRef); err != nil {
				return "", "", actions.Route{}, &invalid
			}
		}
	}
	return resolved.Commit, resolved.SelectedObject, route, nil
}

func selectedFile(ref actions.Reference, repository, kind string, id repository.ID, commit, object string, route actions.Route, observed string) (repositoryFile, bool) {
	identity, err := actions.NewIdentity(ref.Host(), repository, id, commit, ref.Directory())
	if err == nil && kind != "action" {
		return repositoryFile{reference: ref, identity: identity, observedAt: observed}, true
	}
	if err == nil {
		if selection, err := actions.NewReferenceSelection(ref, identity, object, route, observed); err == nil {
			return repositoryFile{reference: ref, identity: identity, selection: selection, observedAt: observed}, true
		}
	}
	return repositoryFile{}, false
}

func (g *GitHub) fetchSelectedFile(ctx context.Context, ref actions.Reference, kind string, filenames []string, id repository.ID, commit, object string, route actions.Route, observed string) (repositoryFile, error) {
	filename, content, missing, err := g.fetchRawFile(ctx, ref, commit, kind, filenames)
	if err == nil && missing != nil && missing.Reason() == availability.InaccessibleReason {
		tagEligible := fullObjectID(ref.Ref()) && strings.EqualFold(commit, ref.Ref()) && g.resolver != nil && ctx.Value(rawNotFoundKey{}) == nil
		if kind == "action" && slices.Equal(filenames, []string{"action.yml", "action.yaml"}) {
			var listing *refListing
			filename, id, listing, missing, err = g.confirmDockerfileAfterRawManifestMisses(ctx, ref, commit, id, tagEligible)
			if listing != nil {
				return g.resolveListedFile(context.WithValue(ctx, rawNotFoundKey{}, true), ref, kind, filenames, listing, id)
			}
		} else if tagEligible {
			listing, unavailableListing, listingErr := g.listings.getForRef(ctx, g, ref.Repository(), optionalRefListing, commit)
			if listingErr != nil || unavailableListing != nil {
				return unavailable(unavailableListing, listingErr)
			}
			if listingIdentifiesTagObject(listing, commit) {
				return g.resolveListedFile(context.WithValue(ctx, rawNotFoundKey{}, true), ref, kind, filenames, listing, id)
			}
		}
	}
	if err != nil || missing != nil {
		return unavailable(missing, err)
	}
	file, valid := selectedFile(ref, ref.Repository(), kind, id, commit, object, route, observed)
	if !valid {
		return unavailableFile(availability.Failed()), nil
	}
	file.filename, file.content = filename, content
	return g.publishFile(ctx, file, false)
}

func withRESTMetadataRequestOptions(ctx context.Context, kind string) context.Context {
	return accounting.WithRequestOptions(ctx, accounting.RequestOptions{Purpose: kind + "-metadata", Priority: accounting.Enrichment, RequestKind: accounting.REST, QuotaPool: "core"})
}

func (g *GitHub) admittedRESTRepositoryIdentity(ctx context.Context, ref actions.Reference) (verifiedActionRepository, *availability.Unavailability, error) {
	if session := accounting.RequestTrackerFromContext(ctx); session != nil {
		request, err := g.request(ctx, repositoryURL(ref), false)
		if err != nil {
			return verifiedActionRepository{}, nil, err
		}
		if err := session.LoadGitHubRateLimits(ctx, g.client, request); err != nil {
			return verifiedActionRepository{}, nil, err
		}
		if missing, err := admitBatch(ctx, session, request); err != nil || missing != nil {
			return verifiedActionRepository{}, missing, err
		}
	}
	id, name, missing, err := g.repository(ctx, ref)
	if err != nil || missing != nil {
		return verifiedActionRepository{}, missing, err
	}
	return verifiedActionRepository{id: id, name: name}, nil, nil
}

func (g *GitHub) lookupFileREST(ctx context.Context, ref actions.Reference, kind string, filenames []string, fallback restFallbackAfterListingError) (repositoryFile, error) {
	ctx = withRESTMetadataRequestOptions(ctx, kind)
	observedRepo, missing, err := g.admittedRESTRepositoryIdentity(ctx, ref)
	if err != nil || missing != nil {
		return unavailable(missing, err)
	}
	repoID, repoName := observedRepo.id, observedRepo.name
	if !g.selections.repository(ref.Repository()).compatible(repoID) {
		return unavailableFile(availability.Failed()), nil
	}
	selection, pinned := g.selections.lookup(ref, kind)
	if !pinned {
		commit := strings.ToLower(ref.Ref())
		selection = namedSelection{commit: commit, object: commit, route: actions.ObjectRoute(), observedAt: time.Now().UTC().Format(time.RFC3339Nano)}
		if g.resolver != nil {
			access := &repositoryAccessOfOneLookup{github: g, listingKnownUnavailable: fallback.cause != nil}
			resolved, resolveErr := g.resolveWithRepositoryAccess(ctx, access, references.Request{Version: 1, Repository: ref.Repository(), Ref: ref.Ref(), Kind: kind, ExpectedRepositoryID: repoID})
			switch {
			case resolveErr == nil:
				var invalid *availability.Unavailability
				selection.commit, selection.object, selection.route, invalid = selectResolution(ref, kind, resolved, repoID)
				if invalid != nil {
					return unavailableFile(*invalid), nil
				}
				selection.observedAt = resolved.ObservedAt
			case !fullObjectID(ref.Ref()) || !access.listingUnavailableToResolver.Load() || ctx.Err() != nil:
				return unavailableError(resolveErr)
			}
		}
	}
	selection, compatible := g.selections.pin(ref, kind, selection)
	if !compatible || selection.resolverRepositoryID.Conflicts(repoID) {
		return unavailableFile(availability.Failed()), nil
	}
	commit := selection.commit
	cached, exists, cacheErr := g.cached(ctx, ref, repoID, commit, filenames)
	if cacheErr == nil && exists && !strings.EqualFold(cached.Commit, commit) {
		// A concurrent writer may have resolved a pinned tag object after our first miss.
		if !strings.EqualFold(ref.Ref(), commit) || !strings.EqualFold(cached.TagObject, selection.object) {
			return unavailableFile(availability.Failed()), nil
		}
		commit = cached.Commit
	}
	file, valid := selectedFile(ref, repoName, kind, repoID, commit, selection.object, selection.route, selection.observedAt)
	if !valid {
		return unavailableFile(availability.Failed()), nil
	}
	if cacheErr == nil && exists {
		if !g.selections.repository(ref.Repository()).compatible(repoID) {
			return unavailableFile(availability.Failed()), nil
		}
		g.selections.bindRESTConfirmedRepositoryToSelectedCommit(ref, kind, commit, repoID)
		file.filename, file.content = cached.Filename, cached.Content
		return g.publishFile(ctx, file, true)
	}
	verification := commitOfRepository{repository: repoID, commit: commit}
	commitRemembered := g.verifiedCommits.rememberedAsVerified(verification)
	reads := uint64(2 + len(filenames))
	if commitRemembered {
		reads--
	}
	if missing, err := g.admitMetadataReads(ctx, ref, reads); missing != nil || err != nil {
		missing, err = restReadUnavailability(ctx, missing, err)
		return unavailable(missing, err)
	}
	if !commitRemembered {
		missing, err = g.verifiedCommits.verifyOnceForConcurrentLookups(ctx, verification, func(ctx context.Context, transferReady chan<- struct{}) (*availability.Unavailability, error) {
			_, missing, err := g.verifiedCommit(ctx, ref, commit, transferReady)
			return missing, err
		})
		if missing, err := restReadUnavailability(ctx, missing, err); err != nil || missing != nil {
			return unavailable(missing, err)
		}
	}
	filename := filenames[0]
	content, missing, err := g.get(ctx, manifestURL(ref, commit, filename), true)
	if err != nil {
		return repositoryFile{}, err
	}
	if missing != nil && missing.Reason() == availability.InaccessibleReason && len(filenames) > 1 {
		filename = filenames[1]
		content, missing, err = g.get(ctx, manifestURL(ref, commit, filename), true)
	}
	if err != nil || missing != nil {
		return unavailable(missing, err)
	}
	if missing, err := g.recheckRepository(ctx, ref, observedRepo); missing != nil || err != nil {
		return unavailable(missing, err)
	}
	g.verifiedCommits.rememberAsVerified(verification)
	g.selections.bindRESTConfirmedRepositoryToSelectedCommit(ref, kind, commit, repoID)
	file.filename, file.content = filename, string(content)
	return g.publishFile(ctx, file, false)
}

func admitBatch(ctx context.Context, session *accounting.RequestTracker, request *http.Request) (*availability.Unavailability, error) {
	return unavailableBatch(ctx, session.CheckBatchQuota(request, 1))
}

func isQuotaRejection(err error) bool {
	return errors.Is(err, accounting.ErrBudget) || errors.Is(err, accounting.ErrRateLimited)
}

func unavailableBatch(ctx context.Context, err error) (*availability.Unavailability, error) {
	switch {
	case err == nil:
		return nil, nil
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case isQuotaRejection(err):
		reason := availability.Limit()
		return &reason, nil
	}
	reason := availability.Failed()
	return &reason, nil
}

func (g *GitHub) verifiedCommit(ctx context.Context, ref actions.Reference, commit string, transferReady chan<- struct{}) (commitProbeOutcome, *availability.Unavailability, error) {
	content, missing, err := g.getWithTransferReady(ctx, repositoryURL(ref)+"/git/commits/"+commit, false, transferReady)
	if err != nil || missing != nil {
		outcome := commitUnverified
		if missing != nil && missing.Reason() == availability.InaccessibleReason {
			outcome = commitObjectNotFound
		}
		return outcome, missing, err
	}
	var object struct {
		SHA  string
		Tree struct{ SHA string }
	}
	if json.Unmarshal(content, &object) == nil && strings.EqualFold(object.SHA, commit) && (object.Tree.SHA == "" || sameObjectFormat(object.Tree.SHA, commit)) {
		return commitVerified, nil, nil
	}
	reason := availability.Failed()
	return commitEvidenceInvalid, &reason, nil
}

func (g *GitHub) repository(ctx context.Context, ref actions.Reference) (repository.ID, string, *availability.Unavailability, error) {
	content, missing, err := g.get(ctx, repositoryURL(ref), false)
	if err != nil || missing != nil {
		return repository.ID{}, "", missing, err
	}
	var repo repositoryResponse
	if json.Unmarshal(content, &repo) == nil {
		if id, ok := g.observeRepository(ref.Repository(), repo); ok {
			g.listings.observeVisibility(repo.Name, repo.Private)
			return id, repo.Name, nil, nil
		}
	}
	failed := availability.Failed()
	return repository.ID{}, "", &failed, nil
}

func (g *GitHub) recheckRepository(ctx context.Context, ref actions.Reference, observed verifiedActionRepository) (*availability.Unavailability, error) {
	id, name, missing, err := g.repository(ctx, ref)
	if err != nil || missing != nil {
		return missing, err
	}
	if id != observed.id || !strings.EqualFold(name, observed.name) || !g.selections.repository(ref.Repository()).compatible(id) {
		failed := availability.Failed()
		return &failed, nil
	}
	return nil, nil
}

func (g *GitHub) observeRepository(requestedName string, repo repositoryResponse) (repository.ID, bool) {
	id, err := repository.KnownID(repo.ID)
	if _, _, valid := splitRepository(repo.Name); err != nil || !valid {
		return repository.ID{}, false
	}
	evidence := g.selections.repository(requestedName)
	return id, evidence.observe(id, strings.EqualFold(repo.Name, requestedName))
}

func repositoryURL(ref actions.Reference) string {
	parts := strings.Split(ref.Repository(), "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return "https://api.github.com/repos/" + strings.Join(parts, "/")
}

func manifestURL(ref actions.Reference, commit, filename string) string {
	var parts []string
	if ref.Directory() != "" {
		parts = strings.Split(ref.Directory(), "/")
	}
	if filename != "" {
		parts = append(parts, filename)
	}
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return repositoryURL(ref) + "/contents/" + strings.Join(parts, "/") + "?ref=" + url.QueryEscape(commit)
}

func (g *GitHub) request(ctx context.Context, address string, raw bool) (*http.Request, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, errors.New("invalid GitHub metadata request")
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	if raw {
		request.Header.Set("Accept", "application/vnd.github.raw+json")
	}
	request.Header.Set("X-GitHub-Api-Version", "2026-03-10")
	request.Header.Set("User-Agent", "actionlint")
	if g.token != "" {
		request.Header.Set("Authorization", "Bearer "+g.token)
	}
	return request, nil
}

func (g *GitHub) get(ctx context.Context, address string, raw bool) ([]byte, *availability.Unavailability, error) {
	data, missing, err := g.getWithTransferReady(ctx, address, raw, nil)
	missing, err = restReadUnavailability(ctx, missing, err)
	return data, missing, err
}

func (g *GitHub) admitMetadataReads(ctx context.Context, ref actions.Reference, count uint64) (*availability.Unavailability, error) {
	session := accounting.RequestTrackerFromContext(ctx)
	if session == nil {
		return nil, nil
	}
	request, err := g.request(ctx, repositoryURL(ref), false)
	if err != nil {
		return nil, err
	}
	err = session.CheckBatchQuota(request, count)
	if isQuotaRejection(err) {
		return nil, err
	}
	return unavailableBatch(ctx, err)
}

func restReadUnavailability(ctx context.Context, missing *availability.Unavailability, err error) (*availability.Unavailability, error) {
	if isQuotaRejection(err) {
		return unavailableBatch(ctx, err)
	}
	return missing, err
}

func (g *GitHub) getWithTransferReady(ctx context.Context, address string, raw bool, transferReady chan<- struct{}) ([]byte, *availability.Unavailability, error) {
	request, err := g.request(ctx, address, raw)
	if err != nil {
		return nil, nil, err
	}
	response, err := g.exchangeRESTRetryingOneTransientFailure(ctx, request, maxBody, transferReady)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if isQuotaRejection(err) {
			return nil, nil, err
		}
		reason := availability.Failed()
		return nil, &reason, nil
	}
	if response.status != http.StatusOK {
		reason := availability.Failed()
		switch response.status {
		case http.StatusUnauthorized, http.StatusForbidden:
			reason = availability.Denied()
			if response.status == http.StatusForbidden && (response.header.Get("X-RateLimit-Remaining") == "0" || response.header.Get("Retry-After") != "") {
				reason = availability.Limit()
			}
		case http.StatusNotFound:
			reason = availability.Inaccessible()
		case http.StatusTooManyRequests:
			reason = availability.Limit()
		}
		return nil, &reason, nil
	}
	if len(response.body) > maxBody {
		reason := availability.Limit()
		return nil, &reason, nil
	}
	return response.body, nil, nil
}

func unavailable(missing *availability.Unavailability, err error) (repositoryFile, error) {
	if err != nil {
		return repositoryFile{}, err
	}
	if missing == nil {
		return unavailableFile(availability.Failed()), nil
	}
	return unavailableFile(*missing), nil
}

func unavailableError(err error) (repositoryFile, error) {
	if errors.Is(err, context.Canceled) {
		return repositoryFile{}, context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return repositoryFile{}, context.DeadlineExceeded
	}
	return unavailableFile(availability.Failed()), nil
}

type cacheRecord struct {
	Version      int           `json:"version"`
	Host         string        `json:"host"`
	Repository   string        `json:"repository"`
	RepositoryID repository.ID `json:"repository_id,omitzero"`
	Commit       string        `json:"commit"`
	TagObject    string        `json:"tag_object,omitzero"`
	Directory    string        `json:"directory"`
	ObservedAt   string        `json:"observed_at"`
	Filename     string        `json:"filename"`
	Content      string        `json:"content"`
	SHA256       string        `json:"sha256"`
}

const (
	cacheVersion               = 2
	cacheFilename              = "metadata.json"
	dockerfileEvidenceVersion  = 1
	dockerfileEvidenceFilename = "dockerfile-evidence-v1.json"
)

func (g *GitHub) bucket(ref actions.Reference, commit string) string {
	return filepath.Join(g.cacheDir, sha256hex.Digest([]byte(ref.Host()+"\x00"+strings.ToLower(ref.Repository())+"\x00"+strings.ToLower(commit)+"\x00"+ref.Directory())))
}

func (g *GitHub) cached(ctx context.Context, ref actions.Reference, learned repository.ID, object string, filenames []string) (cacheRecord, bool, error) {
	if g.cacheDir == "" {
		return cacheRecord{}, false, nil
	}
	if err := ctx.Err(); err != nil {
		return cacheRecord{}, false, err
	}
	record, exists, err := g.readCacheRecord(ctx, ref, learned, object, filenames, cacheFilename)
	// Earlier builds put Dockerfile evidence in the YAML cache slot. Only
	// use the separate record, which an online lookup can renew.
	if err == nil && (!exists || isDockerfileName(record.Filename)) && slices.Equal(filenames, []string{"action.yml", "action.yaml"}) {
		record, exists, err = g.readCacheRecord(ctx, ref, learned, object, []string{"Dockerfile", "dockerfile"}, dockerfileEvidenceFilename)
	}
	if ctx.Err() == nil {
		accounting.RecordCacheLookup(ctx, "repository-metadata", exists && err == nil)
	}
	return record, exists, err
}

func (g *GitHub) readCacheRecord(ctx context.Context, ref actions.Reference, learned repository.ID, object string, filenames []string, cacheFile string) (cacheRecord, bool, error) {
	reader := files.New(ctx, nil, nil)
	file, err := reader.Open(filepath.Join(g.bucket(ref, object), cacheFile))
	if errors.Is(err, os.ErrNotExist) {
		return cacheRecord{}, false, nil
	}
	if err != nil {
		return cacheRecord{}, false, err
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, maxCache+1))
	if err != nil {
		return cacheRecord{}, false, err
	}
	version := cacheVersion
	if cacheFile == dockerfileEvidenceFilename {
		version = dockerfileEvidenceVersion
	}
	var record cacheRecord
	if len(content) > maxCache || json.Unmarshal(content, &record) != nil || record.Version != version || record.Host != ref.Host() || !strings.EqualFold(record.Repository, ref.Repository()) || record.RepositoryID.Conflicts(learned) || !record.selectedBy(object) || record.Directory != ref.Directory() || record.SHA256 != sha256hex.Digest([]byte(record.Content)) || len(record.Content) > maxBody {
		return cacheRecord{}, false, errors.New("invalid repository metadata cache record")
	}
	legacyDockerfile := cacheFile == cacheFilename && slices.Equal(filenames, []string{"action.yml", "action.yaml"}) && isDockerfileName(record.Filename)
	if !legacyDockerfile && !slices.Contains(filenames, record.Filename) {
		return cacheRecord{}, false, errors.New("invalid repository metadata cache record")
	}
	if (legacyDockerfile || cacheFile == dockerfileEvidenceFilename) && (record.Content != "" || record.RepositoryID.IsZero() || !fullObjectID(record.Commit) || (record.TagObject != "" && !fullObjectID(record.TagObject))) {
		return cacheRecord{}, false, errors.New("invalid Dockerfile evidence cache record")
	}
	if _, err := time.Parse(time.RFC3339Nano, record.ObservedAt); err != nil {
		return cacheRecord{}, false, errors.New("invalid repository metadata cache observation")
	}
	if err := ctx.Err(); err != nil {
		return cacheRecord{}, false, err
	}
	return record, true, nil
}

func (r cacheRecord) selectedBy(object string) bool {
	if r.TagObject == "" {
		return fullObjectID(r.Commit) && strings.EqualFold(r.Commit, object)
	}
	return strings.EqualFold(r.TagObject, object) && sameObjectFormat(r.Commit, object) && !strings.EqualFold(r.Commit, object)
}

func (g *GitHub) offline(ctx context.Context, ref actions.Reference, filenames []string) (repositoryFile, error) {
	if g.cacheDir == "" {
		return unavailableFile(availability.CacheMiss()), nil
	}
	record, exists, err := g.cached(ctx, ref, repository.ID{}, ref.Ref(), filenames)
	if err != nil {
		if ctx.Err() != nil {
			return repositoryFile{}, ctx.Err()
		}
		return unavailableFile(availability.Failed()), nil
	}
	if !exists {
		return unavailableFile(availability.CacheMiss()), nil
	}
	file, valid := cachedRepositoryFile(ref, record)
	if !valid {
		return unavailableFile(availability.Failed()), nil
	}
	return file, nil
}

func cachedRepositoryFile(ref actions.Reference, record cacheRecord) (repositoryFile, bool) {
	identity, err := actions.NewIdentity(record.Host, record.Repository, record.RepositoryID, record.Commit, record.Directory)
	if err != nil {
		return repositoryFile{}, false
	}
	var selection actions.ReferenceSelection
	if record.Filename != "" {
		if selection, err = actions.NewReferenceSelection(ref, identity, strings.ToLower(ref.Ref()), actions.ObjectRoute(), record.ObservedAt); err != nil {
			return repositoryFile{}, false
		}
	}
	return repositoryFile{reference: ref, identity: identity, selection: selection, observedAt: record.ObservedAt, filename: record.Filename, content: record.Content}, true
}

func (g *GitHub) store(ctx context.Context, manifest repositoryFile) error {
	if err := g.storeAt(ctx, manifest, ""); err != nil {
		return err
	}
	return g.storeSelection(ctx, manifest)
}

func (g *GitHub) publishFile(ctx context.Context, file repositoryFile, selectionOnly bool) (repositoryFile, error) {
	evidence := g.selections.repository(file.reference.Repository())
	evidence.mu.Lock()
	defer evidence.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return repositoryFile{}, err
	}
	if !evidence.matches(file.identity.RepositoryID()) {
		return unavailableFile(availability.Failed()), nil
	}
	store := g.store
	if selectionOnly {
		store = g.storeSelection
	}
	if err := store(ctx, file); err != nil && (ctx.Err() != nil || network.Settings(ctx).WarmCache) {
		return repositoryFile{}, err
	}
	return file, nil
}

func (g *GitHub) storeSelection(ctx context.Context, manifest repositoryFile) error {
	if err := g.storeTagObject(ctx, manifest); err != nil {
		return err
	}
	return g.storeNamed(ctx, manifest)
}

func (g *GitHub) storeTagObject(ctx context.Context, manifest repositoryFile) error {
	requested := strings.ToLower(manifest.reference.Ref())
	if sameObjectFormat(requested, manifest.Identity().Commit()) && requested != manifest.Identity().Commit() {
		return g.storeAt(ctx, manifest, requested)
	}
	return nil
}

func (g *GitHub) storeAt(ctx context.Context, manifest repositoryFile, tagObject string) error {
	if g.cacheDir == "" {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	i := manifest.Identity()
	version, cacheFile := cacheVersion, cacheFilename
	if manifest.dockerfileOnly() {
		version, cacheFile = dockerfileEvidenceVersion, dockerfileEvidenceFilename
	}
	record := cacheRecord{Version: version, Host: i.Host(), Repository: i.Repository(), RepositoryID: i.RepositoryID(), Commit: i.Commit(), TagObject: tagObject, Directory: i.Directory(), ObservedAt: manifest.observedAt, Filename: manifest.Filename(), Content: manifest.Content(), SHA256: sha256hex.Digest([]byte(manifest.Content()))}
	content, err := json.Marshal(record)
	if err != nil {
		return err
	}
	key := i.Commit()
	if tagObject != "" {
		key = tagObject
	}
	bucket := g.bucket(manifest.reference, key)
	if err := os.MkdirAll(bucket, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(bucket, ".metadata-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(content)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(bucket, cacheFile))
}
