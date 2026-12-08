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
		if !slices.ContainsFunc(comment.Selectors, func(selected suppression.Selector) bool {
			return selected.SelectsDiagnosticCodeOfAnyRule() && !processor.someFindingHasTheSelectedDiagnosticCode(selected, comment, findings, scope)
		}) {
			directives = append(directives, comment)
		}
	}
	directives, withoutMatch := processor.rejectDirectivesWithUnmatchedDiagnosticCode(directives, findings, scope, allowedRules)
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
	findings = append(findings, withoutMatch...)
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
					finding := findingAddedDuringSuppressionEvaluation(results.Diagnostic{
						Rule: "unused-suppression", Start: directive.Position,
						Message: fmt.Sprintf("inline suppression of %q did not match any findings", selected.String()),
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

func (processor Processor) rejectDirectivesWithUnmatchedDiagnosticCode(directives []suppression.Directive, findings []*finding.Finding, scope string, allowedRules []string) ([]suppression.Directive, []*finding.Finding) {
	var withoutMatch []*finding.Finding
	matched := slices.DeleteFunc(directives, func(directive suppression.Directive) bool {
		for _, selected := range directive.Selectors {
			if selected.SelectsDiagnosticCodeOfAnyRule() && !processor.someFindingHasTheSelectedDiagnosticCode(selected, directive, findings, scope) {
				unknown := findingAddedDuringSuppressionEvaluation(results.Diagnostic{Start: directive.Position, Rule: "inline-suppression", Message: suppression.UnknownRuleMessage(selected.DiagnosticCode, allowedRules)})
				unknown.DiagnosticCodeSelectorWithoutMatchInThisInvocation = selected.String()
				withoutMatch = append(withoutMatch, unknown)
				return true
			}
		}
		return false
	})
	return matched, withoutMatch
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
