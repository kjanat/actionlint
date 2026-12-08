package localactions

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"actionlint.kjanat.dev/v2/internal/input/runnerpaths"

	"actionlint.kjanat.dev/v2/internal/base/capture"
	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/calls/callreferences"
	"actionlint.kjanat.dev/v2/internal/model/contexts/value"
	"actionlint.kjanat.dev/v2/internal/model/parsing"
	"actionlint.kjanat.dev/v2/internal/model/runners"
	"actionlint.kjanat.dev/v2/internal/model/scripts"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/conditions"
	"actionlint.kjanat.dev/v2/internal/model/workflows/execution"
	"actionlint.kjanat.dev/v2/internal/model/workflows/mappings"
)

type ActionDefinitionLookup interface {
	FindDefinition(string) (actionmeta.Definition, error)
}

type ActionMetadataDocumentLookup interface {
	FindMetadataDocument(string) (MetadataResult, bool, SourceDocument, error)
}

// Resolver shares metadata and consulted sources with composite children and keeps checkout state per frame.
type Resolver struct {
	repositorySource     func(string) MetadataResult
	runners              *runners.Knowledge
	base                 *ManifestCache
	prepared             preparedAction
	mu                   sync.RWMutex
	sourceMappings       map[string]string
	documents            *resolverDocuments
	activeChild          *Resolver
	branch               *compositeBranch
	retired              bool
	checkout             execution.CheckoutPlacement
	platform             runners.Platform
	caseInsensitive      bool
	runnerPathsUnknown   bool
	checkoutEnvUnknown   bool
	persistentEnvUnknown bool
	shellEnvUnknown      bool
	checkoutShell        scripts.Shell
}

// Forks share one resolverDocuments and its mutex.
type resolverDocuments struct {
	mu   sync.RWMutex
	used map[string]SourceDocument
}

type SourceDocument struct {
	path     string
	address  string
	captured capture.CapturedDocument
	parsed   *parsing.ParsedSource
	files    actionmeta.ReferencedFiles
}

func (d SourceDocument) Path() string { return d.path }

func (d SourceDocument) Address() string { return d.address }

func (d SourceDocument) Content() []byte { return d.captured.Bytes() }

func (d SourceDocument) ReferencedFiles() actionmeta.ReferencedFiles { return d.files }

func (d SourceDocument) Capture() capture.CapturedDocument { return d.captured }

func (d SourceDocument) Parsed() *parsing.ParsedSource { return d.parsed }

func NewResolver(cache *ManifestCache, checkoutMappings map[string]string) *Resolver {
	return &Resolver{base: cache, sourceMappings: maps.Clone(checkoutMappings), documents: &resolverDocuments{used: make(map[string]SourceDocument)}}
}

// SetRunners must run before the resolver is used, and composite children inherit it.
func (c *Resolver) SetRunners(runners *runners.Knowledge) { c.runners = runners }

func (c *Resolver) sharedDocuments() *resolverDocuments {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.documents == nil {
		c.documents = &resolverDocuments{used: make(map[string]SourceDocument)}
	}
	return c.documents
}

func (c *Resolver) FindDefinition(spec string) (actionmeta.Definition, error) {
	result, _, _, err := c.FindMetadataDocument(spec)
	return result.Definition(), err
}

func (c *Resolver) FindMetadata(spec string) (*actionmeta.Metadata, bool, error) {
	result, cached, _, err := c.FindMetadataDocument(spec)
	return result.Metadata(), cached, err
}

func (c *Resolver) FindMetadataDocument(spec string) (MetadataResult, bool, SourceDocument, error) {
	result, cached := c.LookupMetadata(spec)
	document, _ := c.SourceDocument(result)
	if c == nil {
		return result, cached, document, result.Err()
	}
	return result, cached, document, c.base.reportMetadataError(result)
}

// LookupMetadata looks up action metadata without emitting validation diagnostics.
func (c *Resolver) LookupMetadata(spec string) (MetadataResult, bool) {
	if c == nil || c.base == nil {
		return MetadataResult{status: MetadataLookupDisabled}, false
	}
	if local, ok := callreferences.SelfRepositoryLocal(spec); ok {
		if c.repositorySource != nil {
			return c.lookupRepositorySource(local), false
		}
		return c.findRepositoryMetadata(local, true)
	}
	local, ok := c.localSpec(spec)
	if !ok {
		status := MetadataNonLocal
		if strings.HasPrefix(spec, "./") {
			status = MetadataNotFetched
		}
		return MetadataResult{status: status}, false
	}
	certain := true
	if state := c.CheckoutState(); state.Present() {
		placement := state.Matching(spec)
		if !placement.Present() {
			placement = state
		}
		certain = placement.Details().Directory.Kind != execution.DirectoryUnknown
	}
	return c.findRepositoryMetadata(local, certain)
}

func (c *Resolver) Sources() map[string][]byte {
	shared := c.sharedDocuments()
	shared.mu.RLock()
	defer shared.mu.RUnlock()
	cloned := make(map[string][]byte, len(shared.used))
	for path, document := range shared.used {
		cloned[path] = document.Content()
	}
	return cloned
}

func (c *Resolver) SourceDocuments() map[string]SourceDocument {
	shared := c.sharedDocuments()
	shared.mu.RLock()
	defer shared.mu.RUnlock()
	return maps.Clone(shared.used)
}

func (c *Resolver) SourceDocument(result MetadataResult) (SourceDocument, bool) {
	if result.document.captured.Valid() {
		return result.document, true
	}
	if c == nil || c.base == nil {
		return SourceDocument{}, false
	}
	return c.base.SourceDocument(result)
}

// SetRepositorySource selects the repository for $/ references, and ./ references keep the caller's checkout.
func (c *Resolver) SetRepositorySource(load func(string) MetadataResult) {
	c.repositorySource = load
}

func (c *Resolver) lookupRepositorySource(spec string) MetadataResult {
	result := c.repositorySource(spec)
	if document := result.document; document.captured.Valid() {
		shared := c.sharedDocuments()
		shared.mu.Lock()
		shared.used[document.path] = document
		shared.mu.Unlock()
	}
	return result
}

func (c *Resolver) ApplyCheckout(paths execution.Paths) execution.Paths {
	checkout := c.currentCheckout()
	paths.Checkout, paths.CheckoutUnknown = checkout.Path, checkout.Kind == execution.DirectoryUnknown
	paths.Placements = c.CheckoutState()
	paths.CaseInsensitive = c.caseInsensitive
	return paths
}

func (c *Resolver) Platform() runners.Platform { return c.platform }

// InvalidateCheckout discards checkout assumptions after opaque or concurrent execution.
func (c *Resolver) InvalidateCheckout() {
	c.setCheckout(execution.Directory{Kind: execution.DirectoryUnknown})
}

type UnresolvedError string

func (e UnresolvedError) Error() string { return string(e) }

type MappingError struct{ cause error }

func (e MappingError) Error() string { return e.cause.Error() }
func (e MappingError) Unwrap() error { return e.cause }

func (c *Resolver) findRepositoryMetadata(spec string, certain bool) (MetadataResult, bool) {
	original := spec
	mapped := false
	if normalized, err := actionmeta.NormalizeLocalActionDirectory(spec); err == nil {
		if source, exists := c.sourceMappings[normalized]; exists {
			spec, mapped = source, true
		}
		if c.caseInsensitive && execution.ASCIIPath(normalized) {
			matches := 0
			for alias, source := range c.sourceMappings {
				if execution.ASCIIPath(alias) && strings.EqualFold(alias, normalized) {
					matches++
					spec, mapped = source, true
				}
			}
			if matches > 1 {
				return MetadataResult{status: MetadataMappingFailed, cause: MappingError{fmt.Errorf("source mapping for local action %q is ambiguous under case-insensitive lookup", original)}}, false
			}
		}
	}
	explicit, err := c.base.hasExplicitAction(spec)
	if err != nil {
		return MetadataResult{status: MetadataReadFailed, cause: err}, false
	}
	if c.caseInsensitive && c.base.root != "" && !c.base.customReader && !explicit {
		local, err := runnerpaths.CaseInsensitiveRepositoryPath(c.base.sourceRoot, spec, c.base.reader)
		if err != nil {
			_, ambiguous := errors.AsType[runnerpaths.AmbiguousPathError](err)
			if !errors.Is(err, os.ErrNotExist) && !ambiguous {
				return MetadataResult{status: MetadataReadFailed, cause: fmt.Errorf("resolve local action %q: %w", original, err)}, false
			}
			if mapped {
				if errors.Is(err, os.ErrNotExist) {
					return MetadataResult{status: MetadataMappingFailed, cause: c.missingMappedLocalAction(original, spec)}, false
				}
				return MetadataResult{status: MetadataMappingFailed, cause: MappingError{fmt.Errorf("source mapping for local action %q: cannot resolve source %q under case-insensitive lookup: %w", original, spec, err)}}, false
			}
			if !certain && errors.Is(err, os.ErrNotExist) {
				return MetadataResult{status: MetadataPlacementUncertain}, false
			}
			if errors.Is(err, os.ErrNotExist) {
				if buildOutput, ignored := c.base.buildOutputLocalAction(spec); ignored {
					return MetadataResult{status: MetadataMissingManifest, cause: buildOutput}, false
				}
			}
			return MetadataResult{status: MetadataMissingManifest, cause: UnresolvedError(fmt.Sprintf("cannot resolve local action %q: its path is missing or ambiguous under case-insensitive lookup", spec))}, false
		}
		spec = local
	}
	if mapped && c.base.root != "" && !c.base.customReader && !explicit {
		if err := checkMappedSource(c.base.sourceRoot, spec); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return MetadataResult{status: MetadataMappingFailed, cause: c.missingMappedLocalAction(original, spec)}, false
			}
			return MetadataResult{status: MetadataMappingFailed, cause: MappingError{fmt.Errorf("source mapping for local action %q: %w", original, err)}}, false
		}
	}
	result, cached := c.base.LookupMetadata(spec)
	if _, missing := errors.AsType[UnresolvedError](result.Err()); missing {
		if mapped {
			result.status, result.cause = MetadataMappingFailed, c.missingMappedLocalAction(original, spec)
		} else if !certain {
			result.status, result.cause = MetadataPlacementUncertain, nil
		}
	}
	if mapped && result.metadata != nil {
		mappedMetadata := *result.metadata
		mappedMetadata.SourceMapped = true
		result.metadata = &mappedMetadata
	}
	c.base.mu.RLock()
	source, exists := c.base.sources[spec]
	c.base.mu.RUnlock()
	if exists {
		shared := c.sharedDocuments()
		shared.mu.Lock()
		shared.used[source.path] = SourceDocument(source)
		shared.mu.Unlock()
	}
	return result, cached
}

func (c *Resolver) missingMappedLocalAction(alias, source string) error {
	advice := fmt.Sprintf("map %q to the checked-in directory that holds its action.yml", alias)
	for _, name := range []string{"action.yml", "action.yaml"} {
		manifest := strings.TrimSuffix(alias, "/") + "/" + name
		if exists, err := c.base.reader.PathExists(filepath.Join(c.base.sourceRoot, filepath.FromSlash(manifest))); err == nil && exists {
			advice = fmt.Sprintf("delete this mapping to read %q", manifest)
			break
		}
	}
	return UnresolvedError(fmt.Sprintf("source mapping for local action %q: local action %q has no action.yml, action.yaml, Dockerfile or dockerfile; %s", alias, source, advice))
}

func (c *Resolver) currentCheckout() execution.Directory {
	return c.CheckoutState().Details().Directory
}

func (c *Resolver) CheckoutState() execution.CheckoutPlacement {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.checkout
}

func (c *Resolver) setCheckout(checkout execution.Directory) {
	var placement execution.CheckoutPlacement
	if checkout.Kind != execution.DirectoryUnspecified {
		placement = execution.NewCheckoutPlacement(execution.Checkout{Directory: checkout}, execution.CheckoutPlacement{})
	}
	c.restoreCheckout(placement)
}

func (c *Resolver) restoreCheckout(placement execution.CheckoutPlacement) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.checkout = placement
}

func (c *Resolver) localSpec(spec string) (string, bool) {
	if !strings.HasPrefix(spec, "./") {
		return "", false
	}
	state := c.CheckoutState()
	if !state.Present() {
		return spec, true
	}
	placement := state.Matching(spec)
	if !placement.Present() {
		return spec, state.Details().Directory.Kind == execution.DirectoryUnknown
	}
	details := placement.Details()
	checkout := details.Directory
	if details.Foreign || details.Redirected || details.PathsBelowCheckoutRootUnknown {
		return "", false
	}
	if checkout.Kind == execution.DirectoryUnknown {
		return spec, true
	}
	if checkout.Path == "" || checkout.Path == "." {
		return spec, true
	}
	if relative, ok := placement.Relative(spec); ok {
		return "./" + relative, true
	}
	return "", false
}

func (c *Resolver) ObserveCheckout(step workflows.BoundStep) {
	enabled, known := conditions.Condition(step.Condition())
	if known && !enabled {
		return
	}
	if _, parallel := step.ParallelSteps(); parallel {
		c.setCheckout(execution.Directory{Kind: execution.DirectoryUnknown})
		return
	}
	action, ok := step.Action()
	if !ok || action.Uses == nil {
		return
	}
	name, _, versioned := strings.Cut(action.Uses.Text(), "@")
	if !versioned || !strings.EqualFold(name, "actions/checkout") {
		return
	}
	redirected := execution.NewCheckoutPlacement(execution.Checkout{Directory: execution.Directory{Kind: execution.DirectoryUnknown}, Redirected: true}, execution.CheckoutPlacement{})
	if c.checkoutEnvUnknown || c.persistentEnvUnknown || execution.CheckoutEnvironmentUnknown(workflows.Environment(step.Env), c.platform) {
		// Git may write outside the requested path or execute a wrapper.
		c.restoreCheckout(redirected)
		return
	}
	checkoutPath, pathKnown := checkoutInput(workflows.ResolvedInputs(action), "path")
	checkoutPath, representable := execution.RunnerRelativePath(checkoutPath, c.platform)
	if c.runnerPathsUnknown && (!pathKnown || !representable || path.Clean(checkoutPath) != ".") {
		c.restoreCheckout(redirected)
		return
	}
	if !pathKnown || !representable {
		c.setCheckout(execution.Directory{Kind: execution.DirectoryUnknown})
		return
	}
	checkout := execution.Directory{Kind: execution.DirectoryKnown, Path: checkoutPath}
	if checkout.Path != "" {
		checkout.Path = path.Clean(checkout.Path)
		if checkout.Path == ".." || strings.HasPrefix(checkout.Path, "../") {
			c.setCheckout(execution.Directory{Kind: execution.DirectoryUnknown})
			return
		}
	}
	certain := known && !conditions.BoolMayBeTrue(workflows.Bool(step.ContinueOnError)) && !conditions.BoolMayBeTrue(workflows.Bool(step.Background))
	if !certain {
		checkout.Kind = execution.DirectoryUnknown
	}
	foreign, self := false, true
	for _, key := range []string{"repository", "ref", "sparse-checkout", "github-server-url"} {
		item, inputKnown := checkoutInput(workflows.ResolvedInputs(action), key)
		if !inputKnown || item != "" {
			checkout.Kind = execution.DirectoryUnknown
			self = false
		}
		if certain && (key == "repository" || key == "github-server-url" || key == "ref") && inputKnown && item != "" {
			// A specified revision need not contain the analyzed working-tree metadata.
			foreign = true
		}
	}
	previous := c.CheckoutState()
	if self && !known && !conditions.BoolMayBeTrue(workflows.Bool(step.ContinueOnError)) && !conditions.BoolMayBeTrue(workflows.Bool(step.Background)) && !conditions.CanRunAfterFailure(step.Condition()) {
		// Skipping or refreshing the same self checkout preserves its placement.
		if previous.SameSelfCheckout(checkout.Path) {
			checkout.Kind = execution.DirectoryKnown
		}
	}
	c.restoreCheckout(execution.NewCheckoutPlacement(execution.Checkout{Directory: checkout, CaseInsensitive: c.caseInsensitive, Foreign: foreign, PathsBelowCheckoutRootUnknown: c.runnerPathsUnknown}, previous))
}

func checkoutInput(inputs mappings.Mapping, name string) (string, bool) {
	item := inputs.Lookup(name)
	if item.State() == value.Missing {
		return "", true
	}
	text, known := item.ScalarString()
	return strings.TrimSpace(text), known
}
