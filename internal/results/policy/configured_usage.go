package policy

import (
	"fmt"
	"path/filepath"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/finding"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

type ConfiguredIgnoreInventory struct {
	known bool
	paths []string
	err   error
}

func KnownConfiguredIgnoreFiles(paths []string) ConfiguredIgnoreInventory {
	return ConfiguredIgnoreInventory{known: true, paths: paths}
}

func FailedConfiguredIgnoreInventory(err error) ConfiguredIgnoreInventory {
	return ConfiguredIgnoreInventory{err: err}
}

func configuredIgnorePosition(cfg *configuration.Config, index int) report.ConfiguredIgnoreLocation {
	location := cfg.IgnoreLocation(index)
	position := location.Key
	if position.Line == 0 {
		position = location.Value
	}
	return report.ConfiguredIgnoreLocation{File: physicalConfiguredIgnoreDeclarationPath(location.File), Position: position}
}

func physicalConfiguredIgnoreDeclarationPath(path string) string {
	if physical, err := filepath.EvalSymlinks(path); err == nil {
		return physical
	}
	return path
}

func UncheckedConfiguredIgnores(configs ...*configuration.Config) []report.ConfiguredIgnoreEvidence {
	var evidence []report.ConfiguredIgnoreEvidence
	for _, cfg := range configs {
		if cfg == nil {
			continue
		}
		for index := range cfg.Ignores {
			location := configuredIgnorePosition(cfg, index)
			if location.File != "" && location.Position.Line > 0 {
				evidence = append(evidence, report.UncheckedConfiguredIgnore(location))
			}
		}
	}
	return evidence
}

type configuredCoverage struct {
	covered bool
	enabled bool
}

type configuredSelector struct {
	pattern         string
	rule            string
	callerJobScoped bool
}

type configuredProject struct {
	inventory ConfiguredIgnoreInventory
	checked   map[string]evaluatedBatch
	selectors map[configuredSelector]configuredCoverage
	ruleSet   configuration.RuleSet
}

type configuredIncomplete struct {
	sources map[checkRevision]bool
	rules   map[checkRule]bool
}

func indexConfiguredIncomplete(checks []report.IncompleteCheck) configuredIncomplete {
	index := configuredIncomplete{make(map[checkRevision]bool), make(map[checkRule]bool)}
	for _, check := range checks {
		for _, ref := range []sourcetext.Reference{check.Source, check.Invocation.Entry} {
			if check.Rule == "" {
				index.sources[checkRevision{ref.Document, ref.Revision}] = true
			} else {
				index.rules[checkRule{ref.Document, ref.Revision, check.Rule}] = true
			}
		}
	}
	return index
}

func (p *configuredProject) coverage(ignore configuration.IgnoreConfig, name string, incomplete configuredIncomplete) configuredCoverage {
	key := configuredSelector{pattern: ignore.File, rule: name, callerJobScoped: ignore.Job != ""}
	if coverage, ok := p.selectors[key]; ok {
		return coverage
	}
	if !p.inventory.known {
		return configuredCoverage{}
	}
	all, matching := configuredCoverage{covered: true}, configuredCoverage{covered: true}
	hasTarget, matchesAction := false, false
	for _, path := range p.inventory.paths {
		target, checked := p.checked[path]
		matchesAction = matchesAction || checked && target.Action && configuredIgnoreMatchesFile(ignore, path)
		ran := false
		if checked {
			ref := target.Source
			checked = !incomplete.sources[checkRevision{ref.Document(), ref.Digest()}] &&
				!incomplete.rules[checkRule{ref.Document(), ref.Digest(), name}]
			if checked && target.Policy.Scope.DiagnosticLevel(name) != "off" {
				checked, ran = configuredRuleCoverage(target, name)
			}
		}
		all.covered = all.covered && checked
		all.enabled = all.enabled || ran
		if configuredIgnoreMatchesFile(ignore, path) {
			hasTarget = true
			matching.covered = matching.covered && checked
			matching.enabled = matching.enabled || ran
		}
	}
	if key.callerJobScoped && matchesAction {
		matching.covered = matching.covered && all.covered
	}
	coverage := all
	if hasTarget {
		coverage = matching
	}
	p.selectors[key] = coverage
	return coverage
}

func configuredRuleCoverage(target evaluatedBatch, name string) (covered, ran bool) {
	if descriptor, ok := target.Processor.RuleSet.FindRule(name); ok && descriptor.Provider == "actionlint" {
		return true, !target.Action || descriptor.SupportsActions
	}
	for _, descriptor := range target.RulesRun {
		if descriptor.Name == name {
			return true, true
		}
	}
	return false, false
}

func configuredIgnoreEvidence(files []evaluatedBatch, checks []report.IncompleteCheck, uses map[report.ConfiguredIgnoreLocation]struct{}) []report.ConfiguredIgnoreEvidence {
	projects := make(map[string]*configuredProject)
	for _, file := range files {
		project := projects[file.Project]
		if project == nil {
			project = &configuredProject{inventory: file.ConfiguredIgnoreFiles, checked: make(map[string]evaluatedBatch), selectors: make(map[configuredSelector]configuredCoverage)}
			projects[file.Project] = project
		}
		if file.Source.Valid() && file.Policy.Scope != nil && file.Policy.Bindings != nil {
			path := filepath.ToSlash(file.Processor.projectRelativePath(file.Project, file.InputPath))
			project.checked[path] = file
			project.ruleSet = file.Processor.RuleSet
		}
	}
	incomplete := indexConfiguredIncomplete(checks)
	evidence := make([]report.ConfiguredIgnoreEvidence, 0, len(uses))
	for location := range uses {
		evidence = append(evidence, report.UsedConfiguredIgnore(location))
	}
	type configScope struct {
		project string
		cfg     *configuration.Config
		level   string
	}
	seen := make(map[configScope]bool)
	for _, file := range files {
		p := file.Policy
		if p.Scope == nil || p.Bindings == nil {
			if cfg := file.ConfiguredIgnoreConfig; cfg != nil {
				for index, ignore := range cfg.Ignores {
					location := configuredIgnorePosition(cfg, index)
					project := projects[file.Project]
					if location.File != "" && location.Position.Line > 0 &&
						!project.coverage(ignore, project.ruleSet.ResolveAlias(ignore.Rule), incomplete).covered {
						evidence = append(evidence, report.UncheckedConfiguredIgnore(location))
					}
				}
			}
			continue
		}
		cfg := p.Scope.Caller()
		if file.Action {
			cfg = p.Scope.Source()
		}
		level := p.Scope.DiagnosticLevel("unused-suppression")
		key := configScope{file.Project, cfg, string(level)}
		if cfg == nil || seen[key] {
			continue
		}
		seen[key] = true
		var candidates []unusedConfiguredIgnoreNoticeCandidate
		for index, ignore := range cfg.Ignores {
			location := configuredIgnorePosition(cfg, index)
			if location.File == "" || location.Position.Line == 0 {
				continue
			}
			if _, used := uses[location]; used {
				continue
			}
			name := file.Processor.RuleSet.ResolveAlias(ignore.Rule)
			coverage := projects[file.Project].coverage(ignore, name, incomplete)
			if !coverage.covered {
				evidence = append(evidence, report.UncheckedConfiguredIgnore(location))
				continue
			}
			if severity, ok := level.Severity(); coverage.enabled && ok {
				declarationPath := cfg.IgnoreLocation(index).File
				notice := &finding.Finding{
					Rule: "unused-suppression", Origin: results.ProjectOrigin, Severity: severity,
					Message: fmt.Sprintf("configured ignore of %q did not match any findings", ignore.Rule),
					Path:    declarationPath, Start: location.Position,
				}
				candidates = append(candidates, unusedConfiguredIgnoreNoticeCandidate{
					ignoreIndex: index, location: location, declarationPath: declarationPath, findings: []*finding.Finding{notice},
				})
			}
		}
		ignoresUsedByNotices := make(map[report.ConfiguredIgnoreLocation]struct{})
		for i := range candidates {
			candidate := &candidates[i]
			candidate.findings = file.Processor.filterConfigured(candidate.declarationPath, file.Project, nil, candidate.findings, configuredPolicy{
				cfg: cfg, level: p.Scope.DiagnosticLevel, uses: ignoresUsedByNotices, ignoreExcludedFromMatching: &cfg.Ignores[candidate.ignoreIndex],
			})
		}
		for location := range ignoresUsedByNotices {
			evidence = append(evidence, report.UsedConfiguredIgnore(location))
		}
		for _, candidate := range candidates {
			if _, used := ignoresUsedByNotices[candidate.location]; used {
				continue
			}
			repositoryRelativeDeclarationPath := filepath.ToSlash(file.Processor.projectRelativePath(file.Project, candidate.declarationPath))
			var published []results.PublishedDiagnostic
			for _, item := range candidate.findings {
				severity, enabled := p.Scope.DiagnosticLevel(item.Rule).Severity()
				if !enabled {
					continue
				}
				diagnostic := item.Diagnostic
				diagnostic.Severity = severity
				diagnostic.Path = file.Processor.displayPath(p.WorkingDir, candidate.declarationPath)
				if p.IgnoreSelectors.matches(file.Processor.RuleSet, diagnostic) ||
					len(filterErrors(p, []*finding.Finding{{Diagnostic: diagnostic}}, cfg.PathConfigs(repositoryRelativeDeclarationPath))) == 0 {
					continue
				}
				file.Processor.completeDiagnostic(&diagnostic, nil, candidate.declarationPath, true)
				published = append(published, results.Publish(diagnostic, results.DiagnosticSource{}))
			}
			if len(published) != 0 {
				evidence = append(evidence, report.UnusedConfiguredIgnore{Location: candidate.location, Diagnostics: published})
			}
		}
	}
	return evidence
}

type unusedConfiguredIgnoreNoticeCandidate struct {
	ignoreIndex     int
	location        report.ConfiguredIgnoreLocation
	declarationPath string
	findings        []*finding.Finding
}

func configuredInventoryFailures(files []evaluatedBatch) []report.IncompleteCheck {
	reported := make(map[string]bool)
	var checks []report.IncompleteCheck
	for _, file := range files {
		err := file.ConfiguredIgnoreFiles.err
		if err == nil || reported[file.Project] || !file.Source.Valid() {
			continue
		}
		reported[file.Project] = true
		checks = append(checks, report.IncompleteCheck{
			Source: sourcetext.Reference{Document: file.Source.Document(), Revision: file.Source.Digest()},
			Rule:   "unused-suppression", Reason: fmt.Sprintf("could not list files for configured ignores: %v", err),
		})
	}
	return checks
}
