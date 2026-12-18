// Package edits validates complete edit transactions before preview or application.
package edits

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"actionlint.kjanat.dev/v2/internal/base/files"
	"actionlint.kjanat.dev/v2/internal/base/sha256hex"
	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/languages/byteoffset"
	"actionlint.kjanat.dev/v2/internal/model/applicability"
	"actionlint.kjanat.dev/v2/internal/results"
)

type Change struct {
	Path     string `json:"path"`
	Before   string `json:"before"`
	After    string `json:"after"`
	Revision string `json:"revision"`
}
type SkipReason string

const (
	SkipReviewRequired SkipReason = "review-required"
	SkipRemoteSource   SkipReason = "remote-source"
	SkipSharedWorkflow SkipReason = "shared-workflow"
)

type Skipped struct {
	Rule          string                      `json:"rule"`
	Code          string                      `json:"code,omitempty"`
	Path          string                      `json:"path"`
	Start         sourcetext.Position         `json:"start"`
	Reason        SkipReason                  `json:"reason"`
	Applicability applicability.Applicability `json:"applicability"`
	Description   string                      `json:"description"`
	Edits         []results.Edit              `json:"edits"`
}

type Plan struct {
	Changes []Change  `json:"changes"`
	Skipped []Skipped `json:"skipped"`
}
type edit struct {
	start, end int
	text       string
}

// Build requires explicit inclusion for review-required fixes. Missing or
// inconsistent revisions are errors.
func Build(ctx context.Context, findings []results.Diagnostic, reader *files.Reader, includeSuggested bool) (Plan, error) {
	return BuildWithTargets(ctx, findings, reader, includeSuggested, nil)
}

// Target identifies the shared plan entry for aliases of one file.
type Target struct {
	Path     string
	ReadOnly bool
}

// BuildWithTargets skips a whole fix if it edits a shared workflow. A later
// alternative for the same finding may still be applicable.
func BuildWithTargets(ctx context.Context, findings []results.Diagnostic, reader *files.Reader, includeSuggested bool, target func(string) Target) (Plan, error) {
	p := Plan{Changes: []Change{}, Skipped: []Skipped{}}
	edits := map[string][]edit{}
	sources := map[string][]byte{}
	for _, finding := range findings {
		var skipped []Skipped
		applied := false
		skip := func(candidate results.Fix, reason SkipReason) {
			skipped = append(skipped, Skipped{
				Rule: finding.Rule, Code: finding.Code, Path: finding.Path, Start: finding.Start, Reason: reason,
				Applicability: candidate.Applicability, Description: candidate.Description, Edits: candidate.Edits,
			})
		}
		for _, candidate := range finding.Fixes {
			if len(candidate.Edits) == 0 {
				return Plan{}, errors.New("fix has no edits")
			}
			if !candidate.Applicability.Valid() {
				return Plan{}, errors.New("fix has invalid applicability")
			}
			if slices.ContainsFunc(candidate.Edits, func(e results.Edit) bool { return sourcetext.RemoteAddress(e.Path) }) {
				skip(candidate, SkipRemoteSource)
				continue
			}
			if target != nil && slices.ContainsFunc(candidate.Edits, func(e results.Edit) bool { return target(e.Path).ReadOnly }) {
				skip(candidate, SkipSharedWorkflow)
				continue
			}
			if !candidate.Applicability.Automatic() && !includeSuggested {
				skip(candidate, SkipReviewRequired)
				continue
			}
			for _, e := range candidate.Edits {
				if err := ctx.Err(); err != nil {
					return Plan{}, err
				}
				if e.Path == "" || e.Path == "<stdin>" {
					return Plan{}, errors.New("fix has no writable source path")
				}
				name := e.Path
				if target != nil {
					name = target(name).Path
				}
				path, err := filepath.Abs(name)
				if err != nil {
					return Plan{}, err
				}
				content, ok := sources[path]
				if !ok {
					content, err = reader.ReadFile(path)
					if err != nil {
						return Plan{}, err
					}
					sources[path] = content
				}
				revision := candidate.Revisions[e.Path]
				if revision == "" || revision != sha256hex.Digest(content) {
					return Plan{}, fmt.Errorf("fix for %s has a missing or stale source revision", e.Path)
				}
				start, end, err := byteoffset.Range(content, sourcetext.YAML, e.Start, e.End)
				if err != nil {
					return Plan{}, fmt.Errorf("%s: %w", path, err)
				}
				edits[path] = append(edits[path], edit{start, end, e.Replacement})
			}
			applied = true
			break
		}
		if !applied {
			p.Skipped = append(p.Skipped, skipped...)
		}
	}
	for _, path := range slices.Sorted(maps.Keys(edits)) {
		items := edits[path]
		slices.SortFunc(items, func(a, b edit) int {
			if a.start != b.start {
				return a.start - b.start
			}
			return a.end - b.end
		})
		items = slices.Compact(items)
		for i := 1; i < len(items); i++ {
			if items[i].start < items[i-1].end || items[i].start == items[i-1].start {
				return Plan{}, fmt.Errorf("overlapping fixes in %s", path)
			}
		}
		before := sources[path]
		var after bytes.Buffer
		cursor := 0
		for _, e := range items {
			after.Write(before[cursor:e.start])
			after.WriteString(e.text)
			cursor = e.end
		}
		after.Write(before[cursor:])
		if after.String() != string(before) {
			p.Changes = append(p.Changes, Change{path, string(before), after.String(), sha256hex.Digest(before)})
		}
	}
	return p, nil
}
