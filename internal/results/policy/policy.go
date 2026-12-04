package policy

import (
	"fmt"
	"path/filepath"
	"slices"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/configuration/rulebinding"
	"actionlint.kjanat.dev/v2/internal/input/configuration/ruleconfig"
	"actionlint.kjanat.dev/v2/internal/model/actionmeta"
	"actionlint.kjanat.dev/v2/internal/model/lifecycle"
	"actionlint.kjanat.dev/v2/internal/model/severity"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/finding"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

type DocumentInputs struct {
	Path, ConfigPath, Root, WorkingDir string
	ProjectRoot                        string
	Content                            []byte

	EnforcedLifecycle   []lifecycle.Policy
	Bindings            *rulebinding.SealedRegistry
	Scope               *rulebinding.Scope
	SourceBindings      map[string]*rulebinding.Scope
	Metadata            *actionmeta.Metadata
	AdditionalRules     []string
	IgnorePatterns      configuration.IgnorePatterns
	IgnoreSelectors     IgnoreSelectors
	Log                 func(...any)
	Debug               func(string, ...any)
	usedSuppression     func(string, sourcetext.Position, string)
	declaredSuppression func(string, sourcetext.Position, string)

	configuredUses map[report.ConfiguredIgnoreLocation]struct{}
}

func (processor Processor) evaluate(p DocumentInputs, all []*finding.Finding, metadataSources map[string][]byte, authority map[*finding.Finding]obligation) ([]*finding.Finding, error) {
	path, configPath, root, content, cfg, metadata := p.Path, p.ConfigPath, p.Root, p.Content, p.Scope.Caller(), p.Metadata
	additionalRules := p.AdditionalRules
	var suppressionPolicy *configuration.SuppressionsPolicy
	if cfg != nil {
		suppressionPolicy = cfg.Policy.DisallowSuppressions
	}
	if metadata != nil {
		metadataSources[metadata.Path()] = content
		for _, item := range all {
			if item.Path == "" {
				item.Path, item.Source.Content = metadata.Path(), content
			}
		}
	}
	all, requiredLifecycle, err := processor.assessLifecycle(p, all, authority)
	if err != nil {
		return nil, err
	}
	if metadata == nil {
		all = processor.filterInlineSuppressionsAt(content, all, suppressionPolicy, "", p.inlineAudit(configPath, processor.levels(cfg)), additionalRules...)
		all = processor.filterConfigured(configPath, root, content, all, configuredPolicy{cfg: cfg, level: processor.levels(cfg), uses: p.configuredUses, additional: additionalRules})
	}
	type occurrenceScope struct {
		path    string
		binding *rulebinding.Scope
	}
	byPath := make(map[occurrenceScope][]*finding.Finding)
	seenSources := make(map[string]bool)
	findingKey := func(findingPath string) string {
		if findingPath == "" {
			findingPath = path
		} else if p.ProjectRoot != "" && filepath.IsAbs(findingPath) {
			findingPath = processor.projectRelativePath(p.ProjectRoot, findingPath)
		}
		return findingPath
	}
	for _, item := range all {
		if !item.Binding.Valid() {
			item.Binding = p.Scope.Rule(item.Rule).ID()
		}
		key := findingKey(item.Path)
		if origin := item.SuppressionOrigin; origin != nil && origin.Path != "" {
			key = origin.Path
		} else if declaration := item.MetadataDeclarationSuppressionOrigin; declaration != nil && metadataSources[declaration.Path] != nil {
			item.SuppressionOrigin = declaration
			key = declaration.Path
		} else if _, isMetadata := metadataSources[item.Path]; isMetadata {
			key = item.Path
		}
		prepared, exists := p.Bindings.Lookup(item.Binding)
		if !exists {
			return nil, fmt.Errorf("finding %q has no prepared configuration binding", item.Rule)
		}
		group := occurrenceScope{key, prepared.Scope()}
		byPath[group] = append(byPath[group], item)
		seenSources[key] = true
	}
	foreignSources := map[string]string{}
	for sourcePath := range metadataSources {
		key := sourcePath
		foreignSources[key] = sourcePath
		if !seenSources[key] {
			scope, exists := p.SourceBindings[sourcePath]
			if !exists {
				return nil, fmt.Errorf("rule configuration was not prepared for source %q", sourcePath)
			}
			byPath[occurrenceScope{key, scope}] = nil
		}
	}
	all = nil
	for group, findings := range byPath {
		sourcePath, isMetadata := foreignSources[group.path]
		source := metadataSources[sourcePath]
		scope := group.binding
		diagnosticLevel := func(kind string) ruleconfig.Level {
			return scope.DiagnosticLevel(kind)
		}
		if isMetadata && source != nil {
			prepared, exists := p.SourceBindings[sourcePath]
			if !exists {
				return nil, fmt.Errorf("rule configuration was not prepared for source %q", sourcePath)
			}
			findingConfig := prepared.Source()
			var policy *configuration.SuppressionsPolicy
			if findingConfig != nil {
				policy = findingConfig.Policy.DisallowSuppressions
			}
			findings = processor.filterForeignInline(sourcePath, source, findings, policy, p.inlineAudit(sourcePath, diagnosticLevel), additionalRules...)
			findings = processor.filterConfigured(sourcePath, root, source, findings, configuredPolicy{cfg: findingConfig, foreign: true, level: diagnosticLevel, uses: p.configuredUses, additional: additionalRules})
		}
		for _, item := range findings {
			if !item.Binding.Valid() {
				item.Binding = scope.Rule(item.Rule).ID()
			}
			if _, exists := p.Bindings.Lookup(item.Binding); !exists {
				return nil, fmt.Errorf("finding %q has a foreign configuration binding", item.Rule)
			}
		}
		findings = slices.DeleteFunc(findings, func(e *finding.Finding) bool {
			e.Origin = processor.diagnosticOrigin(p, e.Path)
			if e.Origin == results.DependencyOrigin && e.Rule == "unused-suppression" {
				return true
			}
			descriptor, _ := processor.RuleSet.FindRule(e.Rule)
			executionFailure := descriptor.ExecutionFailure && e.Severity.Effective() == severity.Error
			e.NonBlocking = e.Origin == results.DependencyOrigin &&
				!processor.RuleSet.DependencyFindingFails(cfg, e.Rule, e.Code, executionFailure)
			prepared, _ := p.Bindings.Lookup(e.Binding)
			level := prepared.Scope().DiagnosticLevel(e.Rule)
			if e.LifecycleEvidence != nil && e.Lifecycle != nil && level != "off" {
				return false
			}
			if level == "off" {
				return true
			}
			if selected, ok := level.Severity(); ok {
				e.Severity = selected
			}
			return false
		})
		for _, item := range findings {
			if p.IgnoreSelectors.matches(processor.RuleSet, item.Diagnostic) {
				continue
			}
			all = append(all, filterErrors(p, []*finding.Finding{item}, cfg.PathConfigs(findingKey(item.Path)))...)
		}
	}

	all = append(requiredLifecycle, all...)
	for _, err := range all {
		err.Origin = processor.diagnosticOrigin(p, err.Path)
		if err.Path == "" {
			err.Path = path
		} else {
			err.Path = processor.displayPath(p.WorkingDir, err.Path)
		}
	}

	slices.SortFunc(all, finding.Compare)

	return all, nil
}

func (processor Processor) diagnosticOrigin(p DocumentInputs, path string) results.DiagnosticOrigin {
	if !sourcetext.RemoteAddress(path) || path == p.Path || path == p.ConfigPath {
		return results.ProjectOrigin
	}
	entry := processor.CanonicalPaths[p.Path]
	if entry == "" {
		entry = processor.CanonicalPaths[p.ConfigPath]
	}
	if entry != "" && processor.CanonicalPaths[path] == entry {
		return results.ProjectOrigin
	}
	return results.DependencyOrigin
}

func (p DocumentInputs) inlineAudit(path string, level func(string) ruleconfig.Level) *inlineAudit {
	return &inlineAudit{level: level, used: func(position sourcetext.Position, rule string) {
		if p.usedSuppression != nil {
			p.usedSuppression(path, position, rule)
		}
	}, declared: func(position sourcetext.Position, rule string) {
		if p.declaredSuppression != nil {
			p.declaredSuppression(path, position, rule)
		}
	}}
}

func filterErrors(p DocumentInputs, errs []*finding.Finding, cfgs []configuration.PathConfig) []*finding.Finding {
	if len(p.IgnorePatterns) == 0 && len(cfgs) == 0 {
		return errs
	}

	filtered := make([]*finding.Finding, 0, len(errs))
Loop:
	for _, err := range errs {
		if matchesIgnorePatterns(p.IgnorePatterns, err) {
			debug(p, "Error %q is ignored due to --ignore-regex command line option", err.Message)
			continue Loop
		}
		for _, c := range cfgs {
			if matchesIgnorePatterns(c.Ignore, err) {
				debug(p, "Error %q is ignored due to the \"ignore\" config in the config file", err.Message)
				continue Loop
			}
		}
		filtered = append(filtered, err)
	}
	if len(filtered) != len(errs) {
		log(p, "Filtered", len(errs)-len(filtered), "error(s) due to \"--ignore-regex\" command line option and \"ignore\" configuration")
	}
	return filtered
}

// Matching the plain message keeps message-anchored patterns working.
func matchesIgnorePatterns(patterns configuration.IgnorePatterns, item *finding.Finding) bool {
	return len(patterns) != 0 && (patterns.Match(item.Message) ||
		item.Code != "" && patterns.Match(item.Code+": "+item.Message))
}

func debug(p DocumentInputs, format string, args ...any) {
	if p.Debug != nil {
		p.Debug(format, args...)
	}
}

func log(p DocumentInputs, args ...any) {
	if p.Log != nil {
		p.Log(args...)
	}
}
