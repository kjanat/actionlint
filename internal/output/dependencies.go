package output

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"io"
	"slices"
	"strings"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/input/references/actions"
	"actionlint.kjanat.dev/v2/internal/model/calls/callreferences"
	"actionlint.kjanat.dev/v2/internal/model/severity"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/outline"
)

type dependencyRevision struct {
	repository, directory, commit string
}

type dependencyCallSite struct {
	path, uses string
	start      *sourcetext.Position
}

func (site dependencyCallSite) String() string {
	location := site.path
	if site.start != nil {
		location = fmt.Sprintf("%s:%d:%d", site.path, site.start.Line, site.start.Column)
	}
	return location + " (" + site.uses + ")"
}

func compareDependencyCallSites(a, b dependencyCallSite) int {
	var aLine, aColumn, bLine, bColumn int
	if a.start != nil {
		aLine, aColumn = a.start.Line, a.start.Column
	}
	if b.start != nil {
		bLine, bColumn = b.start.Line, b.start.Column
	}
	return cmp.Or(strings.Compare(a.path, b.path), cmp.Compare(aLine, bLine), cmp.Compare(aColumn, bColumn), strings.Compare(a.uses, b.uses))
}

func dependencyCallSites(documents outline.Outlines, metadata []actions.MetadataReport) map[dependencyRevision][]dependencyCallSite {
	type writtenReference struct{ repository, directory, ref string }
	commits := make(map[writtenReference]string)
	for _, report := range metadata {
		_, ref, written := strings.Cut(report.Reference, "@")
		if report.Commit == "" || report.Host != "github.com" || !written {
			continue
		}
		commits[writtenReference{strings.ToLower(report.Repository), report.Directory, ref}] = report.Commit
	}
	sites := make(map[dependencyRevision][]dependencyCallSite)
	var visit func(path string, steps []outline.StepOutline)
	visit = func(path string, steps []outline.StepOutline) {
		for _, step := range steps {
			visit(path, step.Steps)
			reference, remote := step.Reference().(callreferences.RepositoryReference)
			if !remote || reference.HostSource != callreferences.HostSourceDefault {
				continue
			}
			repository := strings.ToLower(reference.Owner + "/" + reference.Repo)
			commit, resolved := commits[writtenReference{repository, reference.Subpath, reference.Ref}]
			if !resolved {
				continue
			}
			revision := dependencyRevision{repository, reference.Subpath, commit}
			sites[revision] = append(sites[revision], dependencyCallSite{path: path, uses: step.Uses, start: step.Start})
		}
	}
	for _, document := range documents {
		switch document := document.(type) {
		case outline.WorkflowOutline:
			for _, job := range document.Jobs {
				visit(document.Path, job.Steps)
			}
		case outline.Action:
			if runs, composite := document.Runs.(outline.CompositeRuns); composite {
				visit(document.Path, runs.Steps)
			}
		}
	}
	return sites
}

func printDependencySummary(out io.Writer, diagnostics []results.PublishedDiagnostic, documents outline.Outlines, metadata []actions.MetadataReport) error {
	type sourceKey struct {
		action, unknown string
		digest          [sha256.Size]byte
	}
	type dependency struct {
		repository, directory   string
		pins                    []string
		errors, warnings, infos int
	}
	groups := make(map[sourceKey]*dependency)
	var order []sourceKey
	for _, d := range diagnostics {
		if d.Origin != results.DependencyOrigin {
			continue
		}
		key := sourceKey{action: d.Path}
		source, pin, recognized := results.DependencyAddress(d.Path)
		if recognized {
			key.action = strings.TrimSuffix(strings.TrimSuffix(source, "/action.yml"), "/action.yaml")
		}
		if d.Source.Content == nil {
			key.unknown = d.Path
		} else {
			key.digest = sha256.Sum256(d.Source.Content)
		}
		group := groups[key]
		if group == nil {
			group = &dependency{}
			if recognized {
				owner, rest, _ := strings.Cut(key.action, "/")
				repo, directory, _ := strings.Cut(rest, "/")
				group.repository, group.directory = strings.ToLower(owner+"/"+repo), directory
			}
			groups[key] = group
			order = append(order, key)
		}
		addPin := func(value string) {
			if value != "" && !slices.Contains(group.pins, value) {
				group.pins = append(group.pins, value)
			}
		}
		addPin(pin)
		for _, related := range d.Related {
			if related.Message == results.IdenticalDependencyLocation {
				_, otherPin, ok := results.DependencyAddress(related.Path)
				if ok {
					addPin(otherPin)
				}
			}
		}
		switch d.Severity.Effective() {
		case severity.Error:
			group.errors++
		case severity.Warning:
			group.warnings++
		case severity.Info:
			group.infos++
		}
	}
	if len(order) == 0 {
		return nil
	}
	slices.SortFunc(order, func(a, b sourceKey) int {
		return strings.Compare(a.action+strings.Join(groups[a].pins, ","), b.action+strings.Join(groups[b].pins, ","))
	})
	callSites := dependencyCallSites(documents, metadata)
	for _, key := range order {
		group := groups[key]
		slices.Sort(group.pins)
		label := terminalText(key.action)
		if len(group.pins) > 0 {
			label += "@" + terminalText(strings.Join(group.pins, ", "))
		}
		if _, err := fmt.Fprintf(out, "dependency: %s: %d errors, %d warnings, %d info\n", label, group.errors, group.warnings, group.infos); err != nil {
			return err
		}
		var sites []dependencyCallSite
		if group.repository != "" {
			for _, pin := range group.pins {
				sites = append(sites, callSites[dependencyRevision{group.repository, group.directory, pin}]...)
			}
		}
		slices.SortFunc(sites, compareDependencyCallSites)
		for _, site := range slices.CompactFunc(sites, func(a, b dependencyCallSite) bool { return compareDependencyCallSites(a, b) == 0 }) {
			if _, err := fmt.Fprintf(out, "  used by %s\n", terminalText(site.String())); err != nil {
				return err
			}
		}
	}
	_, err := fmt.Fprint(out, "Show full dependency findings with: actionlint check --dependency-findings=full\n\n")
	return err
}
