package checking

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"

	"actionlint.kjanat.dev/v2/internal/base/capture"
	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/executor/composites"
	"actionlint.kjanat.dev/v2/internal/model/parsing"
	"actionlint.kjanat.dev/v2/internal/model/workflows/facts"
	"actionlint.kjanat.dev/v2/internal/results/finding"
)

type admissionRejectedError struct {
	count int
}

func (e *admissionRejectedError) Error() string {
	return fmt.Sprintf("admission-rejected: withheld %d finding(s) without admitted reported sources", e.count)
}

func (*admissionRejectedError) Code() string { return "admission-rejected" }
func (e *admissionRejectedError) Count() int { return e.count }

func (s *analysisSession) admitSourceDocuments(composed composites.Composition, references map[string]facts.SourceIndex) (map[string]bool, error) {
	rejected := map[string]bool{}
	var failure error
	for path, content := range composed.Sources {
		document, exists := composed.SourceDocuments[path]
		if !exists {
			failure = errors.Join(failure, fmt.Errorf("source %q has no parsed document", path))
			sourceRejected(rejected, path, capture.CapturedDocument{})
			address := path
			if path != "<stdin>" && !filepath.IsAbs(path) {
				address = filepath.Join(s.workingDir, path)
			}
			identity, err := s.captures.Canonical(s.ctx, address)
			if err != nil {
				failure = errors.Join(failure, fmt.Errorf("resolve rejected source %q: %w", path, err))
			} else {
				rejected[identity] = true
			}
			continue
		}
		if err := s.captures.Verify(document.Capture(), content); err != nil {
			failure = errors.Join(failure, err)
			sourceRejected(rejected, path, document.Capture())
			continue
		}
		nested, err := s.snapshots.Admit(document.Capture(), document.Parsed())
		if err != nil {
			failure = errors.Join(failure, fmt.Errorf("admit source %q: %w", path, err))
			sourceRejected(rejected, path, document.Capture())
			continue
		}
		references[path] = nested.BoundDocument().SourceIndex()
	}
	return rejected, failure
}

func (s *analysisSession) admitReportedSources(all []*finding.Finding, entryPath, sourcePath string, composed composites.Composition, rejected map[string]bool) ([]*finding.Finding, error) {
	var failure error
	count := 0
	metadataSources := make(map[sourcetext.Revision]bool, len(composed.SourceDocuments))
	for path, document := range composed.SourceDocuments {
		if _, consulted := composed.Sources[path]; consulted && s.captures.VerifyHandle(document.Capture()) == nil {
			metadataSources[document.Capture().Revision()] = true
		}
	}
	isEntryPath := func(path string) bool {
		if path == "" || path == entryPath || path == sourcePath {
			return true
		}
		if !composed.EntrySnapshot.Present() {
			return false
		}
		entry := composed.EntrySnapshot.Reference()
		if path == entry.Document {
			return true
		}
		if relative, err := filepath.Rel(s.workingDir, entry.Document); err == nil && path == relative {
			return true
		}
		address := path
		if !filepath.IsAbs(address) {
			address = filepath.Join(s.workingDir, address)
		}
		captured, state, err := s.captures.Lookup(address)
		return err == nil && state == capture.Captured && captured.Revision().Document() == entry.Document && captured.Revision().Digest() == entry.Revision
	}
	accepted := all[:0]
	for _, finding := range all {
		bad := rejected[finding.Path]
		if finding.Reference != nil {
			bad = bad || rejected[finding.Reference.Document]
		}
		if target := finding.MetadataParseSource; target.Valid() {
			bad = bad || rejected[target.Document()] || !metadataSources[target]
		}
		if bad {
			count++
			continue
		}
		if finding.Source.Unavailable.Present() {
			address := finding.Source.Unavailable.Address()
			if address != "<stdin>" && !filepath.IsAbs(address) {
				address = filepath.Join(s.workingDir, address)
			}
			document, err := s.captures.Canonical(s.ctx, address)
			if err != nil {
				failure = errors.Join(failure, err)
				count++
				continue
			}
			marker, err := finding.Source.Unavailable.BindDocument(document)
			if err != nil {
				failure = errors.Join(failure, err)
				count++
				continue
			}
			finding.Source.Unavailable = marker
			finding.Reference, finding.Fixes = nil, nil
		} else if !isEntryPath(finding.Path) {
			foreignEvidence := finding.Reference != nil
			if foreignEvidence && composed.EntrySnapshot.Present() {
				foreignEvidence = finding.Reference.Document != composed.EntrySnapshot.Reference().Document
			}
			if !foreignEvidence {
				count++
				continue
			}
		}
		accepted = append(accepted, finding)
	}
	clear(all[len(accepted):])
	if count != 0 {
		failure = errors.Join(failure, &admissionRejectedError{count: count})
	}
	return accepted, failure
}

func sourceRejected(rejected map[string]bool, path string, captured capture.CapturedDocument) {
	rejected[path] = true
	if captured.Valid() {
		rejected[captured.Revision().Document()] = true
		for _, alias := range captured.Aliases() {
			rejected[alias] = true
		}
	}
}

// admitCalledWorkflows returns sources together with the file of each finding that points into a
// called workflow, and adds that file to references. An inline suppression in that file then
// covers the finding.
func (s *analysisSession) admitCalledWorkflows(all []*finding.Finding, sources map[string][]byte, references map[string]facts.SourceIndex, settings *ruleConfigurations) (map[string][]byte, error) {
	published := sources
	for _, item := range all {
		revision := item.CalledWorkflowSource
		if _, admitted := published[item.Path]; admitted || !revision.Valid() {
			continue
		}
		address := item.Path
		if !filepath.IsAbs(address) {
			address = filepath.Join(s.workingDir, address)
		}
		captured, state, err := s.captures.Lookup(address)
		if err != nil || state != capture.Captured || !captured.Revision().Equal(revision) {
			return nil, fmt.Errorf("called workflow %q has no matching captured revision", item.Path)
		}
		snapshot, err := s.snapshots.Admit(captured, parsing.Workflow(captured.Bytes()).Parsed)
		if err != nil {
			return nil, fmt.Errorf("admit called workflow %q: %w", item.Path, err)
		}
		if _, err := settings.bindSource(item.Path); err != nil {
			return nil, err
		}
		if len(published) == len(sources) {
			published = maps.Clone(sources)
		}
		published[item.Path] = captured.Bytes()
		references[item.Path] = snapshot.BoundDocument().SourceIndex()
	}
	return published, nil
}
