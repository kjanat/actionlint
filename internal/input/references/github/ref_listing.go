package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"mime"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"actionlint.kjanat.dev/v2/internal/base/sha256hex"
	"actionlint.kjanat.dev/v2/internal/input/references"
	"actionlint.kjanat.dev/v2/internal/model/availability"
	gitremoterefs "github.com/kjanat/git-remote-refs/go"
)

const (
	maxCachedDecodedListingBytes = 16 << 20
	maxCachedRefListings         = 64
)

var (
	errEnvironment          = errors.New("GitHub Git or raw file host is unavailable")
	errUnsupportedObjectIDs = errors.New("repository does not use SHA-1 object IDs")
	errInvalidRefListing    = errors.New("invalid Git reference listing")
)

type refListing struct {
	repository   string
	observedAt   string
	digest       string
	listingBytes int
	refs         map[string]string
	objects      map[string]references.RepositoryObject
	peeled       map[string]string
}

func splitRepository(name string) (string, string, bool) {
	owner, repo, ok := strings.Cut(name, "/")
	if !ok || owner == "" || repo == "" || strings.Contains(repo, "/") || strings.ContainsAny(name, "?#%\\\x00\r\n") || owner == "." || owner == ".." || repo == "." || repo == ".." {
		return "", "", false
	}
	return owner, repo, true
}

func (g *GitHub) fetchRefListing(ctx context.Context, name string) (*refListing, *availability.Unavailability, error) {
	return g.readRefListing(ctx, name, nil)
}

func (g *GitHub) readRefListing(ctx context.Context, name string, transferReady chan<- struct{}) (*refListing, *availability.Unavailability, error) {
	owner, repo, ok := splitRepository(name)
	if !ok {
		reason := availability.Failed()
		return nil, &reason, nil
	}
	client, err := sharedGitRemoteRefsClient(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", errEnvironment, err)
	}
	ctx = g.withGitSmartHTTPRequestOptions(ctx)
	observedAt := time.Now().UTC().Format(time.RFC3339Nano)
	if err := g.acquireTransfer(ctx, transferReady); err != nil {
		return nil, nil, err
	}
	// Keep the slot while both the downloaded body and decoded maps are live.
	defer g.requests.Release(1)
	listed, err := client.ListRefs(ctx, gitSmartHTTPRepositoryURL(owner, repo))
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		failure, answered := errors.AsType[*gitremoterefs.Error](err)
		if !answered {
			return nil, nil, fmt.Errorf("%w: reference listing request failed: %w", errEnvironment, err)
		}
		if failure.Status != 0 {
			return nil, unavailableStatus(failure.Status), environmentStatus(failure.Status)
		}
		if failure.Code == gitremoterefs.CodeUnsupportedObjectFormat {
			reason := availability.UnsupportedObjectFormat()
			return nil, &reason, nil
		}
		return nil, nil, fmt.Errorf("%w: unexpected reference listing response: %w", errEnvironment, err)
	}
	listing, err := newRefListing(listed)
	if errors.Is(err, errUnsupportedObjectIDs) {
		reason := availability.UnsupportedObjectFormat()
		return nil, &reason, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", errEnvironment, err)
	}
	listing.repository, listing.observedAt = name, observedAt
	if g.token == "" {
		g.listings.observeVisibility(name, new(false))
	}
	return listing, nil, nil
}

func mediaType(header http.Header) string {
	if value, _, err := mime.ParseMediaType(header.Get("Content-Type")); err == nil {
		return value
	}
	return ""
}

func environmentStatus(status int) error {
	if status >= 500 || status == http.StatusTooManyRequests || status == http.StatusUnauthorized || status == http.StatusForbidden {
		return fmt.Errorf("%w: status %d", errEnvironment, status)
	}
	return nil
}

func unavailableStatus(status int) *availability.Unavailability {
	if environmentStatus(status) != nil {
		return nil
	}
	reason := availability.Failed()
	if status == http.StatusNotFound {
		reason = availability.Inaccessible()
	}
	return &reason
}

func newRefListing(listed *gitremoterefs.RefList) (*refListing, error) {
	if listed.ObjectFormat != gitremoterefs.SHA1 {
		return nil, errUnsupportedObjectIDs
	}
	refs := make(map[string]string)
	peeled := make(map[string]string)
	var canonical strings.Builder
	for _, name := range slices.Sorted(maps.Keys(listed.Refs)) {
		ref := listed.Refs[name]
		canonical.WriteString(ref.OID)
		canonical.WriteByte(' ')
		canonical.WriteString(name)
		canonical.WriteByte(' ')
		canonical.WriteString(ref.Peeled)
		canonical.WriteByte('\n')
		if ref.Peeled != "" {
			if prior, exists := peeled[ref.OID]; exists && prior != ref.Peeled {
				return nil, fmt.Errorf("%w: one tag peels to two objects", errInvalidRefListing)
			}
			peeled[ref.OID] = ref.Peeled
		}
		if name == "HEAD" || validRef(name) {
			refs[name] = ref.OID
		}
	}
	objects := make(map[string]references.RepositoryObject, len(refs)+len(peeled))
	for name, id := range refs {
		if name == "HEAD" || strings.HasPrefix(name, "refs/heads/") {
			objects[id] = references.RepositoryCommit{}
		}
	}
	for tag, commit := range peeled {
		if _, isTag := peeled[commit]; isTag {
			return nil, fmt.Errorf("%w: peeled object is a tag", errInvalidRefListing)
		}
		if _, known := objects[commit]; known {
			objects[tag] = references.RepositoryPeeledTag{Commit: commit}
		}
	}
	return &refListing{refs: refs, objects: objects, peeled: peeled, digest: sha256hex.Digest([]byte(canonical.String())), listingBytes: canonical.Len()}, nil
}

type refListingPurpose uint8

const (
	requiredRefListing refListingPurpose = iota
	optionalRefListing
)

type refListings struct {
	mu                sync.Mutex
	cached            map[string]*refListingEntry
	flights           map[refListingFlight]*refListingEntry
	private           map[string]bool
	completed         []string
	completedBytes    int
	maxCompletedBytes int
}

type refListingFlight struct {
	repository string
	purpose    refListingPurpose
}

type refListingEntry struct {
	purpose       refListingPurpose
	ready         chan struct{}
	transferReady chan struct{}
	cancel        context.CancelFunc
	consumers     int
	complete      bool
	listing       *refListing
	missing       *availability.Unavailability
	err           error
}

func newRefListings() *refListings {
	return &refListings{
		cached: make(map[string]*refListingEntry), private: make(map[string]bool),
		flights:           make(map[refListingFlight]*refListingEntry),
		maxCompletedBytes: maxCachedDecodedListingBytes,
	}
}

func (l *refListings) get(ctx context.Context, g *GitHub, name string, purpose refListingPurpose) (*refListing, *availability.Unavailability, error) {
	entry, err := l.wait(ctx, g, name, purpose, true)
	if err != nil {
		return nil, nil, err
	}
	return l.listingResult(ctx, g, name, purpose, entry)
}

func (l *refListings) listingResult(ctx context.Context, g *GitHub, name string, purpose refListingPurpose, entry *refListingEntry) (*refListing, *availability.Unavailability, error) {
	if purpose == requiredRefListing && entry.purpose == optionalRefListing && entry.listing == nil {
		var err error
		entry, err = l.wait(ctx, g, name, purpose, false)
		if err != nil {
			return nil, nil, err
		}
	}
	return entry.listing, entry.missing, entry.err
}

func (l *refListings) wait(ctx context.Context, g *GitHub, name string, purpose refListingPurpose, joinOptional bool) (*refListingEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key := strings.ToLower(name)
	l.mu.Lock()
	if entry := l.cached[key]; entry != nil {
		l.mu.Unlock()
		return entry, ctx.Err()
	}
	flight := refListingFlight{repository: key, purpose: purpose}
	entry := l.flights[flight]
	if entry == nil && (joinOptional || purpose == optionalRefListing) {
		other := refListingFlight{repository: key, purpose: requiredRefListing}
		if purpose == requiredRefListing {
			other.purpose = optionalRefListing
		}
		if joined := l.flights[other]; joined != nil {
			flight, entry = other, joined
		}
	}
	if entry == nil {
		// Keep request attribution from the starter. Consumers control cancellation.
		shared, cancel := context.WithCancel(context.WithoutCancel(ctx))
		entry = &refListingEntry{purpose: purpose, ready: make(chan struct{}), transferReady: make(chan struct{}), cancel: cancel}
		l.flights[flight] = entry
		go l.load(shared, g, flight, name, entry)
	}
	entry.consumers++
	l.mu.Unlock()
	defer l.release(flight, entry)

	if err := waitForTransferResult(ctx, entry.transferReady, entry.ready); err != nil {
		return nil, err
	}
	return entry, nil
}

func (l *refListings) load(ctx context.Context, g *GitHub, flight refListingFlight, name string, entry *refListingEntry) {
	defer entry.cancel()
	listing, missing, err := g.readRefListing(ctx, name, entry.transferReady)
	l.mu.Lock()
	defer l.mu.Unlock()
	if canceled := ctx.Err(); canceled != nil {
		listing, missing, err = nil, nil, canceled
	}
	// An optional probe only caches usable listings. Required lookups keep
	// their existing failure policy within the same cache limits.
	discard := listing == nil && (entry.purpose == optionalRefListing || err != nil && !errors.Is(err, errEnvironment))
	entry.listing, entry.missing, entry.err = listing, missing, err
	entry.complete = true
	entry.cancel = nil
	if l.flights[flight] == entry {
		delete(l.flights, flight)
		if !discard {
			l.rememberCompleted(flight.repository, entry)
		}
	}
	close(entry.ready)
}

// rememberCompleted runs with l.mu held. The entry limit also counts
// negative results, which hold no advertisement.
func (l *refListings) rememberCompleted(key string, entry *refListingEntry) {
	size := entry.decodedSize()
	if size > l.maxCompletedBytes {
		return
	}
	if previous := l.cached[key]; previous != nil {
		if previous.listing != nil || entry.listing == nil {
			return
		}
		// Usable data may replace a negative result from the other flight.
		index := slices.Index(l.completed, key)
		l.completed = slices.Delete(l.completed, index, index+1)
	}
	for len(l.completed) >= maxCachedRefListings || l.completedBytes+size > l.maxCompletedBytes {
		oldest := l.completed[0]
		l.completed[0] = ""
		l.completed = l.completed[1:]
		l.completedBytes -= l.cached[oldest].decodedSize()
		// Current waiters keep their entry. Only completed keys join this queue.
		delete(l.cached, oldest)
	}
	l.completed = append(l.completed, key)
	l.completedBytes += size
	l.cached[key] = entry
}

func (e *refListingEntry) decodedSize() int {
	if e.listing == nil {
		return 0
	}
	listing := e.listing
	// Listing bytes cover retained strings. The object map reserves room for
	// every ref and peeled tag.
	const listingOverhead, mapEntryOverhead = 512, 128
	mapCapacity := 2 * (len(listing.refs) + len(listing.peeled))
	return listing.listingBytes + listingOverhead + mapEntryOverhead*mapCapacity
}

func (l *refListings) release(flight refListingFlight, entry *refListingEntry) {
	l.mu.Lock()
	entry.consumers--
	last := entry.consumers == 0 && !entry.complete
	if last {
		delete(l.flights, flight)
		entry.cancel()
	}
	l.mu.Unlock()
	if last {
		<-entry.ready
	}
}

type refListingKey struct{}

func withRefListing(ctx context.Context, listing *refListing) context.Context {
	return context.WithValue(ctx, refListingKey{}, listing)
}

func refListingFromContext(ctx context.Context) *refListing {
	listing, _ := ctx.Value(refListingKey{}).(*refListing)
	return listing
}

type listingSession struct {
	listing  *refListing
	name     string
	log      []string
	finished bool
	github   *GitHub
	fetched  map[string]references.RepositoryObject
}

func newListingSession(github *GitHub, listing *refListing, request references.Request) *listingSession {
	return &listingSession{github: github, listing: listing, name: request.Repository, log: []string{"listing sha256:" + listing.digest}}
}

func (s *listingSession) Repository() references.RepositoryIdentity {
	return references.RepositoryIdentity{Host: "github.com", Name: s.name, ObservedAt: s.listing.observedAt}
}

func (s *listingSession) Reference(ctx context.Context, name string) (string, bool, error) {
	if s.finished {
		return "", false, errors.New("repository session is finished")
	}
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	if name != "HEAD" && !validRef(name) {
		return "", false, errors.New("invalid exact Git reference")
	}
	id, found := s.listing.refs[name]
	s.log = append(s.log, "reference "+name)
	return id, found, nil
}

func (s *listingSession) Object(ctx context.Context, id string) (references.RepositoryObject, bool, error) {
	if s.finished {
		return nil, false, errors.New("repository session is finished")
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if len(id) == 64 {
		return nil, false, errors.New("repository object access does not support SHA-256 object IDs")
	}
	if !validSHA(id) {
		return nil, false, errors.New("invalid Git object ID")
	}
	id = strings.ToLower(id)
	object, found := s.listing.objects[id]
	s.log = append(s.log, "object "+id)
	if found {
		return object, true, nil
	}
	if object, found = s.fetched[id]; found {
		return object, true, nil
	}
	peeled, found, err := s.github.peelRepositoryObject(ctx, s.name, id)
	if err != nil || !found {
		return nil, false, err
	}
	objects, err := repositoryObjectsOfPeeledChain(peeled)
	if err != nil {
		return nil, false, err
	}
	if s.fetched == nil {
		s.fetched = make(map[string]references.RepositoryObject, len(objects))
	}
	for _, link := range peeled.Chain {
		s.fetched[link.ObjectID()] = objects[link.ObjectID()]
		s.log = append(s.log, "git "+string(link.Kind())+" "+link.ObjectID())
	}
	return s.fetched[id], true, nil
}

func (s *listingSession) Finish(ctx context.Context) (json.RawMessage, error) {
	if s.finished {
		return nil, errors.New("repository session is finished")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.finished = true
	return json.Marshal(struct {
		Host         string   `json:"host"`
		Observations []string `json:"observations"`
	}{Host: "github.com", Observations: s.log})
}
