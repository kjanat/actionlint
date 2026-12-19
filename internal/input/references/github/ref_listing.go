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
	"actionlint.kjanat.dev/v2/internal/model/repository"
	gitremoterefs "github.com/kjanat/git-remote-refs/go"
)

const (
	maxCachedDecodedListingBytes = 16 << 20
	maxCachedRefListings         = 64
)

var (
	errEnvironment          = errors.New("GitHub Git or raw file host is unavailable")
	errUnsupportedObjectIDs = errors.New("repository uses an unsupported Git object format")
	errInvalidRefListing    = errors.New("invalid Git reference listing")
)

type refListing struct {
	objectFormat gitremoterefs.ObjectFormat
	legacy       bool
	covered      map[string]bool
	exact        map[string]bool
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
	return g.readRefListing(ctx, name, nil, nil)
}

func (g *GitHub) readRefListing(ctx context.Context, name string, transferReady chan<- struct{}, entry *refListingEntry) (*refListing, *availability.Unavailability, error) {
	owner, repo, ok := splitRepository(name)
	if !ok {
		reason := availability.Failed()
		return nil, &reason, nil
	}
	client, err := g.gitClient()
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", errEnvironment, err)
	}
	ctx = g.withGitSmartHTTPRequestOptions(ctx)
	observedAt := time.Now().UTC().Format(time.RFC3339Nano)
	var listing *refListing
	discover := func(ready chan<- struct{}) error {
		if err := g.acquireTransfer(ctx, ready); err != nil {
			return err
		}
		defer g.requests.Release(1)
		return client.WithSession(ctx, gitSmartHTTPRepositoryURL(owner, repo), func(session *gitremoterefs.Session) error {
			var readErr error
			listing, readErr = readSessionRefs(session, g.listings.snapshot(entry), entry != nil && entry.refsOnly)
			if readErr == nil && entry != nil && !entry.refsOnly {
				listing.fetchCandidates(session)
			}
			return readErr
		})
	}
	err = discover(transferReady)
	if err != nil && entry != nil && entry.purpose == requiredRefListing && transientListingFailure(ctx, err) {
		if err := g.waitBeforeRetry(ctx); err != nil {
			return nil, nil, err
		}
		err = discover(nil)
	}
	if errors.Is(err, errUnsupportedObjectIDs) {
		reason := availability.UnsupportedObjectFormat()
		return nil, &reason, nil
	}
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
	listing.repository, listing.observedAt = name, observedAt
	if g.token == "" {
		g.listings.observeVisibility(name, new(false))
	}
	return listing, nil, nil
}

func transientListingFailure(ctx context.Context, err error) bool {
	if failure, ok := errors.AsType[*gitremoterefs.Error](err); ok {
		return failure.Status != 0 && transientRequestFailure(ctx, exchanged{status: failure.Status}, nil)
	}
	if errors.Is(err, errInvalidRefListing) || errors.Is(err, errUnsupportedObjectIDs) {
		return false
	}
	return transientRequestFailure(ctx, exchanged{}, err)
}

// Coalesce names that arrive while discovery is in flight. Once published,
// the set is immutable. A nil set requests a complete listing.
func (l *refListings) snapshot(entry *refListingEntry) map[string]bool {
	if entry == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	entry.started = true
	return entry.wanted
}

func readSessionRefs(session *gitremoterefs.Session, wanted map[string]bool, exactOnly bool) (*refListing, error) {
	listed, err := session.Advertisement()
	if err != nil {
		return nil, err
	}
	legacy := listed != nil
	var exact map[string]bool
	if !legacy {
		format, err := session.ObjectFormat()
		if err != nil {
			return nil, err
		}
		if wanted != nil {
			exact = make(map[string]bool)
			for name := range wanted {
				// The resolver requested a literal name.
				if exactOnly {
					exact[name] = true
					continue
				}
				if objectIDMatchesFormat(name, format) {
					continue
				}
				candidates, err := session.Candidates(name)
				if err != nil {
					return nil, err
				}
				for _, candidate := range candidates {
					exact[candidate] = true
				}
			}
		}
		// An OID-only lookup goes straight from discovery to fetch.
		if wanted != nil && len(exact) == 0 {
			listed = &gitremoterefs.RefList{ObjectFormat: format}
		} else {
			listed, err = session.ListRefs(slices.Sorted(maps.Keys(exact))...)
		}
		if err != nil {
			return nil, err
		}
	}
	listing, err := newRefListing(listed)
	if err != nil {
		return nil, err
	}
	listing.legacy = legacy
	if !legacy && wanted != nil {
		listing.covered, listing.exact = wanted, exact
	}
	return listing, nil
}

// A prefix may also match unrelated tags. Fetch only exact candidates that
// the listing cannot already type. A failed batch leaves individual lookups
// available to the resolver, including siblings of a missing object.
func (l *refListing) fetchCandidates(session *gitremoterefs.Session) {
	ids := map[string]bool{}
	for ref := range l.covered {
		if objectIDMatchesFormat(ref, l.objectFormat) {
			ids[strings.ToLower(ref)] = true
		}
	}
	for name := range l.exact {
		if id := l.refs[name]; id != "" && l.objects[id] == nil {
			ids[id] = true
		}
	}
	if len(ids) == 0 {
		return
	}
	chains, err := session.PeelMany(slices.Sorted(maps.Keys(ids))...)
	if err != nil {
		return
	}
	for _, chain := range chains {
		if objects, err := repositoryObjectsOfPeeledChain(chain); err == nil {
			maps.Copy(l.objects, objects)
			for _, link := range chain.Chain {
				if tag, ok := link.(*gitremoterefs.Tag); ok {
					l.peeled[tag.OID] = chain.Target.ObjectID()
				}
			}
		}
	}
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

func objectIDMatchesFormat(id string, format gitremoterefs.ObjectFormat) bool {
	return fullObjectID(id) && (format == gitremoterefs.SHA1 && len(id) == 40 || format == gitremoterefs.SHA256 && len(id) == 64)
}

func newRefListing(listed *gitremoterefs.RefList) (*refListing, error) {
	if listed.ObjectFormat != gitremoterefs.SHA1 && listed.ObjectFormat != gitremoterefs.SHA256 {
		return nil, errUnsupportedObjectIDs
	}
	refs := make(map[string]string)
	peeled := make(map[string]string)
	var canonical strings.Builder
	for _, name := range slices.Sorted(maps.Keys(listed.Refs)) {
		ref := listed.Refs[name]
		if !objectIDMatchesFormat(ref.OID, listed.ObjectFormat) || ref.Peeled != "" && !objectIDMatchesFormat(ref.Peeled, listed.ObjectFormat) {
			return nil, fmt.Errorf("%w: object ID does not match repository format", errInvalidRefListing)
		}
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
	return &refListing{objectFormat: listed.ObjectFormat, refs: refs, objects: objects, peeled: peeled, digest: sha256hex.Digest([]byte(canonical.String())), listingBytes: canonical.Len()}, nil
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
	wanted        map[string]bool
	refsOnly      bool
	started       bool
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
	return l.getForRef(ctx, g, name, purpose, "")
}

func (l *refListings) getForRef(ctx context.Context, g *GitHub, name string, purpose refListingPurpose, ref string) (*refListing, *availability.Unavailability, error) {
	for {
		entry, err := l.wait(ctx, g, name, purpose, true, ref)
		if err != nil {
			return nil, nil, err
		}
		entry, err = l.requiredResult(ctx, g, name, purpose, entry, ref)
		if err != nil {
			return nil, nil, err
		}
		// A caller can join after another flight has already sent its prefixes.
		if entry.covers(ref) {
			return entry.listing, entry.missing, entry.err
		}
	}
}

func (e *refListingEntry) covers(ref string) bool {
	if e.listing == nil {
		return !e.started || e.wanted == nil || e.wanted[ref]
	}
	return e.listing.covered == nil || e.listing.covered[ref]
}

func (l *refListings) requiredResult(ctx context.Context, g *GitHub, name string, purpose refListingPurpose, entry *refListingEntry, ref string) (*refListingEntry, error) {
	if purpose == requiredRefListing && entry.purpose == optionalRefListing && entry.listing == nil {
		return l.wait(ctx, g, name, purpose, false, ref)
	}
	return entry, nil
}

func (l *refListings) wait(ctx context.Context, g *GitHub, name string, purpose refListingPurpose, joinOptional bool, ref string) (*refListingEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key := strings.ToLower(name)
	l.mu.Lock()
	if entry := l.cached[key]; entry != nil && entry.covers(ref) {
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
		if ref != "" {
			entry.wanted = map[string]bool{ref: true}
		}
		l.flights[flight] = entry
		go l.load(shared, g, flight, name, entry)
	} else if !entry.started && entry.wanted != nil {
		if ref == "" {
			entry.wanted = nil
		} else {
			entry.wanted[ref] = true
		}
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
	listing, missing, err := g.readRefListing(ctx, name, entry.transferReady, entry)
	l.mu.Lock()
	defer l.mu.Unlock()
	if canceled := ctx.Err(); canceled != nil {
		listing, missing, err = nil, nil, canceled
	}
	// A failed scoped query says nothing about the rest of the repository.
	// Discovery failures and full required listings share the repository cache.
	discard := listing == nil && (entry.started && entry.wanted != nil || entry.purpose == optionalRefListing || err != nil && !errors.Is(err, errEnvironment))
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
		if entry.listing == nil || previous.listing != nil && previous.listing.covered == nil {
			return
		}
		l.completedBytes -= previous.decodedSize()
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
	size := listing.listingBytes + listingOverhead + mapEntryOverhead*mapCapacity
	for name := range listing.exact {
		size += len(name) + mapEntryOverhead
	}
	return size + mapEntryOverhead*(len(listing.covered)+max(0, len(listing.objects)-mapCapacity))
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
	id        repository.ID
	kind      string
	listing   *refListing
	name      string
	log       []string
	finished  bool
	github    *GitHub
	fetched   map[string]references.RepositoryObject
	observed  map[string]string
	extraRefs map[string]string
}

func (s *listingSession) Repository() references.RepositoryIdentity {
	return references.RepositoryIdentity{Host: "github.com", Name: s.name, ID: s.id, ObservedAt: s.listing.observedAt}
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
	if s.listing.exact != nil && !s.listing.exact[name] {
		var err error
		id, err = s.extraReference(ctx, name)
		if err != nil {
			return "", false, err
		}
		found = id != ""
	}
	if s.observed != nil {
		if prior, ok := s.observed[name]; ok && prior != id {
			return "", false, errors.New("reference changed during Git resolution")
		}
		s.observed[name] = id
	}
	s.log = append(s.log, "reference "+name)
	return id, found, nil
}

// Keep literal lookups in this session so they cannot replace a shared
// listing that covers all candidates for a short name.
func (s *listingSession) extraReference(ctx context.Context, name string) (string, error) {
	if id, ok := s.extraRefs[name]; ok {
		return id, s.verifyRepository(ctx)
	}
	extra, err := s.openRefListing(ctx, name, true)
	if err != nil {
		return "", err
	}
	if extra.objectFormat != s.listing.objectFormat {
		return "", errors.New("repository object format changed during Git resolution")
	}
	s.log = append(s.log, "listing sha256:"+extra.digest)
	id := extra.refs[name]
	if s.id.IsZero() {
		if s.extraRefs == nil {
			s.extraRefs = make(map[string]string)
		}
		s.extraRefs[name] = id
	}
	return id, nil
}

func (s *listingSession) Object(ctx context.Context, id string) (references.RepositoryObject, bool, error) {
	if s.finished {
		return nil, false, errors.New("repository session is finished")
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if !fullObjectID(id) {
		return nil, false, errors.New("invalid Git object ID")
	}
	if !objectIDMatchesFormat(id, s.listing.objectFormat) {
		return nil, false, nil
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
	if s.listing.legacy {
		return s.legacyObject(ctx, id)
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
	if s.observed != nil {
		if err := s.recheckObservations(ctx); err != nil {
			return nil, err
		}
	}
	return json.Marshal(struct {
		Host         string   `json:"host"`
		Observations []string `json:"observations"`
	}{Host: "github.com", Observations: s.log})
}

func (s *listingSession) recheckObservations(ctx context.Context) error {
	if len(s.observed) != 0 {
		wanted := make(map[string]bool, len(s.observed))
		for name := range s.observed {
			wanted[name] = true
		}
		// Recheck at the server without using the cache that supplied the observations.
		if err := s.verifyRepository(ctx); err != nil {
			return err
		}
		fresh, missing, err := s.github.readRefListing(ctx, s.name, nil,
			&refListingEntry{purpose: requiredRefListing, wanted: wanted, refsOnly: true})
		if err != nil {
			return err
		}
		if missing != nil {
			return fmt.Errorf("GitHub reference listing is unavailable: %s", missing.Reason())
		}
		if fresh.objectFormat != s.listing.objectFormat {
			return errors.New("repository object format changed during Git resolution")
		}
		for name, id := range s.observed {
			if fresh.refs[name] != id {
				return errors.New("reference changed during Git resolution")
			}
		}
		s.log = append(s.log, "listing sha256:"+fresh.digest)
	}
	return s.verifyRepository(ctx)
}
