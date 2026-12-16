package policy

import (
	"fmt"
	"slices"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/configuration/ruleconfig"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/finding"
	"actionlint.kjanat.dev/v2/internal/results/suppression"
)

func (processor Processor) SuppressionRules(additional ...string) []string {
	rules := processor.RuleSet.Rules()
	names := make([]string, 0, len(rules)+len(additional))
	for _, rule := range rules {
		names = append(names, rule.Name)
	}
	return append(names, additional...)
}

type inlineAudit struct {
	level func(string) ruleconfig.Level
	used  func(sourcetext.Position, string)
	// declared receives each rule named in a directive, used or not.
	declared func(sourcetext.Position, string)
}

func (processor Processor) filterInlineSuppressionsAt(source []byte, findings []*finding.Finding, policy *configuration.SuppressionsPolicy, scope string, audit *inlineAudit, additional ...string) []*finding.Finding {
	allowedRules := processor.SuppressionRules(additional...)
	directives, plainIgnoreCommentsNamingNoRule, invalid := suppression.ParseInlineSuppressionsAndPlainIgnoreCommentsNamingNoRule(source, allowedRules, processor.RuleSet.Names())
	for _, comment := range plainIgnoreCommentsNamingNoRule {
		selectsSomeFindingByDiagnosticCode := false
		comment.Selectors = slices.DeleteFunc(slices.Clone(comment.Selectors), func(selected suppression.Selector) bool {
			if !selected.SelectsDiagnosticCodeOfAnyRule() {
				return false
			}
			matches := processor.someFindingHasTheSelectedDiagnosticCode(selected, comment, findings, scope)
			selectsSomeFindingByDiagnosticCode = selectsSomeFindingByDiagnosticCode || matches
			return !matches
		})
		if selectsSomeFindingByDiagnosticCode {
			directives = append(directives, comment)
		}
	}
	if audit != nil && audit.declared != nil {
		for _, directive := range directives {
			for _, name := range directive.SelectorTexts() {
				audit.declared(directive.Position, name)
			}
		}
	}
	evaluation, reports := suppression.Evaluate(directives, func(name string) suppression.Decision {
		mode := policy.ReportFor(processor.RuleSet.ResolveAlias(name))
		return suppression.Decision{
			Suppress: mode == configuration.SuppressionsAllowed || mode == configuration.ReportSuppression,
			Report:   mode == configuration.ReportSuppression || mode == configuration.ReportAll,
		}
	}, processor.RuleSet.Names())
	for _, d := range invalid {
		findings = append(findings, findingAddedDuringSuppressionEvaluation(d))
	}
	filtered := make([]*finding.Finding, 0, len(findings)+len(reports))
	type selector struct {
		directive int
		selected  suppression.Selector
	}
	used := make(map[selector]bool)
	for _, finding := range findings {
		lines, applies, targetPath := linesAnInlineSuppressionCovers(finding, scope)
		if audit != nil && applies && audit.level(finding.Rule) != "off" && finding.Rule != "unused-suppression" {
			for index, directive := range directives {
				for _, selected := range directive.Selectors {
					if !lines.Overlaps(directive.Lines) || !selected.MatchesDiagnostic(processor.RuleSet.Names(), finding.Rule, finding.Code) {
						continue
					}
					used[selector{index, selected}] = true
					if audit.used != nil {
						audit.used(directive.Position, selected.String())
					}
					break
				}
			}
		}
		if applies && finding.Rule != "inline-suppression" && processor.RuleSet.ResolveAlias(finding.Rule) != "forbidden-suppression" &&
			slices.ContainsFunc(allowedRules, func(name string) bool {
				return processor.RuleSet.ResolveAlias(name) == processor.RuleSet.ResolveAlias(finding.Rule)
			}) && policy.ReportFor(finding.Rule) == configuration.SuppressionsAllowed {
			finding.Source.Suppression = &results.SuppressionOrigin{Path: targetPath, Lines: lines}
		} else {
			finding.Source.Suppression = nil
		}
		if applies && finding.Rule != "inline-suppression" && processor.RuleSet.ResolveAlias(finding.Rule) != "forbidden-suppression" {
			for _, report := range evaluation.ReportsForDiagnostic(finding.Rule, finding.Code, lines) {
				if !slices.ContainsFunc(reports, func(existing results.Diagnostic) bool {
					return existing.Start == report.Start && existing.Message == report.Message
				}) {
					reports = append(reports, report)
				}
			}
		}
		if applies && evaluation.SuppressesDiagnostic(finding.Rule, finding.Code, lines) {
			if finding.MetadataIdentity != nil {
				finding.MetadataIdentity.Suppressed = true
			}
			continue
		}
		filtered = append(filtered, finding)
	}
	for _, d := range reports {
		filtered = append(filtered, findingAddedDuringSuppressionEvaluation(d))
	}
	if audit != nil {
		for index, directive := range directives {
			for _, selected := range directive.Selectors {
				if !used[selector{index, selected}] && !evaluation.Suppresses("unused-suppression", sourcetext.LineRange{First: directive.Position.Line, Last: directive.Position.Line}) {
					message := fmt.Sprintf("inline suppression of %q did not match any findings", selected.String())
					if selected.SelectsDiagnosticCodeOfAnyRule() {
						if similarRuleName := suppression.RuleNameSimilarToSelector(selected, allowedRules); similarRuleName != "" {
							message += fmt.Sprintf(". Did you mean %q?", similarRuleName)
						}
					}
					finding := findingAddedDuringSuppressionEvaluation(results.Diagnostic{
						Rule: "unused-suppression", Start: directive.Position,
						Message: message,
					})
					finding.UnusedSuppressionRule = selected.String()
					filtered = append(filtered, finding)
				}
			}
		}
	}
	return filtered
}

func linesAnInlineSuppressionCovers(finding *finding.Finding, scope string) (lines sourcetext.LineRange, applies bool, targetPath string) {
	if origin := finding.SuppressionOrigin; origin != nil {
		return origin.Lines, origin.Path == scope, origin.Path
	}
	return sourcetext.LineRange{First: finding.Start.Line, Last: finding.Start.Line}, finding.Source.Content == nil, scope
}

func (processor Processor) someFindingHasTheSelectedDiagnosticCode(selected suppression.Selector, directive suppression.Directive, findings []*finding.Finding, scope string) bool {
	names := processor.RuleSet.Names()
	return slices.ContainsFunc(findings, func(finding *finding.Finding) bool {
		lines, applies, _ := linesAnInlineSuppressionCovers(finding, scope)
		return applies && lines.Overlaps(directive.Lines) && selected.MatchesDiagnostic(names, finding.Rule, finding.Code)
	})
}

func findingAddedDuringSuppressionEvaluation(diagnostic results.Diagnostic) *finding.Finding {
	added := finding.FromDiagnostic(diagnostic)
	added.AddedDuringSuppressionEvaluation = true
	return added
}

func (processor Processor) filterForeignInline(path string, source []byte, findings []*finding.Finding, policy *configuration.SuppressionsPolicy, audit *inlineAudit, additional ...string) []*finding.Finding {
	local := make([]*finding.Finding, len(findings))
	for i, finding := range findings {
		scoped := *finding
		if scoped.SuppressionOrigin == nil {
			scoped.Source.Content = nil
		}
		local[i] = &scoped
	}
	local = processor.filterInlineSuppressionsAt(source, local, policy, path, audit, additional...)
	for _, finding := range local {
		if finding.SuppressionOrigin == nil {
			finding.Source.Content = source
		}
		if finding.Source.Suppression != nil && finding.Source.Suppression.Path == "" {
			finding.Source.Suppression.Path = path
		}
		if finding.Path == "" {
			finding.Path = path
		}
	}
	return local
}

func (processor Processor) filterMetadataDeclarationSuppressions(p DocumentInputs, findings []*finding.Finding, metadataSources map[string][]byte) []*finding.Finding {
	type declarationSelector struct {
		path     string
		position sourcetext.Position
		selector string
	}
	candidatesBySource := make(map[string][]*finding.Finding)
	reportedFindingByCandidate := make(map[*finding.Finding]*finding.Finding)
	for _, item := range findings {
		declaration := item.MetadataDeclarationSuppressionOrigin
		if declaration == nil || metadataSources[declaration.Path] == nil {
			continue
		}
		candidate := *item
		candidate.SuppressionOrigin = declaration
		candidatesBySource[declaration.Path] = append(candidatesBySource[declaration.Path], &candidate)
		reportedFindingByCandidate[&candidate] = item
	}
	suppressedFindings := make(map[*finding.Finding]bool)
	usedDeclarationSelectors := make(map[declarationSelector]bool)
	var policyReports []*finding.Finding
	for sourcePath, candidates := range candidatesBySource {
		scope := p.SourceBindings[sourcePath]
		var policy *configuration.SuppressionsPolicy
		if config := scope.Source(); config != nil {
			policy = config.Policy.DisallowSuppressions
		}
		audit := p.inlineAudit(sourcePath, scope.DiagnosticLevel)
		observeUsedSelector := audit.used
		audit.used = func(position sourcetext.Position, selector string) {
			usedDeclarationSelectors[declarationSelector{sourcePath, position, selector}] = true
			observeUsedSelector(position, selector)
		}
		audit.declared = nil
		kept := make(map[*finding.Finding]bool, len(candidates))
		for _, item := range processor.filterInlineSuppressionsAt(metadataSources[sourcePath], candidates, policy, sourcePath, audit, p.AdditionalRules...) {
			kept[item] = true
			if _, isCandidate := reportedFindingByCandidate[item]; isCandidate || item.Rule != "forbidden-suppression" {
				continue
			}
			level := scope.DiagnosticLevel(item.Rule)
			if level == "off" {
				continue
			}
			if selected, ok := level.Severity(); ok {
				item.Severity = selected
			}
			item.Path, item.Source.Content, item.Binding = sourcePath, metadataSources[sourcePath], scope.Rule(item.Rule).ID()
			if !slices.ContainsFunc(findings, func(reported *finding.Finding) bool {
				return reported.Rule == item.Rule && reported.Path == item.Path && reported.Start == item.Start && reported.Message == item.Message
			}) {
				policyReports = append(policyReports, item)
			}
		}
		for _, candidate := range candidates {
			if !kept[candidate] {
				suppressedFindings[reportedFindingByCandidate[candidate]] = true
			}
		}
	}
	return append(slices.DeleteFunc(findings, func(item *finding.Finding) bool {
		return suppressedFindings[item] ||
			item.Rule == "unused-suppression" && usedDeclarationSelectors[declarationSelector{item.Path, item.Start, item.UnusedSuppressionRule}]
	}), policyReports...)
}
