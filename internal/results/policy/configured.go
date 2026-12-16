package policy

import (
	"fmt"
	"path/filepath"

	"actionlint.kjanat.dev/v2/internal/languages/expressions/syntax"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/configuration/ruleconfig"
	"actionlint.kjanat.dev/v2/internal/input/selection"
	"actionlint.kjanat.dev/v2/internal/model/binding"

	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/finding"
	"actionlint.kjanat.dev/v2/internal/results/report"
	"actionlint.kjanat.dev/v2/internal/results/suppression"
)

type configuredPolicy struct {
	cfg                        *configuration.Config
	foreign                    bool
	level                      func(string) ruleconfig.Level
	uses                       map[report.ConfiguredIgnoreLocation]struct{}
	additional                 []string
	ignoreExcludedFromMatching *configuration.IgnoreConfig
}

func (processor Processor) filterConfigured(path, root string, source []byte, findings []*finding.Finding, policy configuredPolicy) []*finding.Finding {
	cfg := policy.cfg
	if cfg == nil || len(cfg.Ignores) == 0 || len(findings) == 0 {
		return findings
	}
	contexts := suppression.Contexts(source, syntax.LiteralExpressionValue)
	filtered := make([]*finding.Finding, 0, len(findings))
	for _, finding := range findings {
		manifestFindingWithCallSiteOrigin := finding.SuppressionOrigin != nil && finding.IgnoreOrigin != nil && finding.IgnoreOrigin.Metadata
		callSiteFile := filepath.ToSlash(processor.projectRelativePath(root, path))
		reportedPath := path
		if finding.Path != "" {
			reportedPath = finding.Path
		}
		file := filepath.ToSlash(processor.projectRelativePath(root, reportedPath))
		if policy.level(finding.Rule) == "off" || finding.Rule == "forbidden-suppression" {
			filtered = append(filtered, finding)
			continue
		}
		line, column, applies := finding.Start.Line, finding.Start.Column, finding.Source.Content == nil || policy.foreign
		if origin := finding.SuppressionOrigin; origin != nil {
			line, applies = origin.Lines.First, origin.Path == path || !policy.foreign && origin.Path == ""
			column = 0
		}
		var first *configuration.IgnoreConfig
		firstIndex := -1
		if applies {
			for index, ignore := range cfg.Ignores {
				if &cfg.Ignores[index] == policy.ignoreExcludedFromMatching {
					continue
				}
				if processor.RuleSet.ResolveAlias(finding.Rule) != processor.RuleSet.ResolveAlias(ignore.Rule) || processor.RuleSet.ValidateIgnore(ignore, policy.additional...) != nil {
					continue
				}
				if !configuredIgnoreMatchesFile(ignore, file) && !(manifestFindingWithCallSiteOrigin && configuredIgnoreMatchesFile(ignore, callSiteFile)) {
					continue
				}
				matches := contexts.Match(line, column, ignore.Job, ignore.Step, ignore.Uses)
				if finding.IgnoreOrigin != nil {
					matches = finding.IgnoreOrigin.Matches(ignore.Job, ignore.Step, ignore.Uses)
					if finding.IgnoreOrigin.Metadata {
						matches = (ignore.Job == "" || ignore.Job == finding.IgnoreOrigin.Job) && contexts.Match(line, column, "", ignore.Step, ignore.Uses)
					}
				}
				if !matches {
					continue
				}
				if policy.uses != nil {
					policy.uses[configuredIgnorePosition(cfg, index)] = struct{}{}
				}
				if first == nil {
					first, firstIndex = &cfg.Ignores[index], index
				}
			}
		}
		if first == nil {
			filtered = append(filtered, finding)
			continue
		}
		mode := cfg.Policy.DisallowSuppressions.ReportFor(processor.RuleSet.ResolveAlias(first.Rule))
		if mode == configuration.ReportSuppression || mode == configuration.ReportAll {
			policyError := *finding
			policyError.Rule = "forbidden-suppression"
			policyError.Binding = binding.ID{}
			policyError.MetadataIdentity = nil
			policyError.MetadataParseSource = sourcetext.Revision{}
			policyError.Message = fmt.Sprintf("configured suppression of %s is disallowed by policy.forbidden-suppression", first.Rule)
			policyError.Code, policyError.Severity, policyError.Fixes = "", "", nil
			policyError.AddedDuringSuppressionEvaluation = true
			if declaration := configuredIgnorePosition(cfg, firstIndex); declaration.File != "" && declaration.Position.Line != 0 {
				filtered = append(filtered, forbiddenSuppressionAtItsDeclaration(policyError.Message, cfg.IgnoreLocation(firstIndex).File, declaration.Position))
			} else {
				filtered = append(filtered, &policyError)
			}
		}
		if mode != configuration.SuppressionsAllowed && mode != configuration.ReportSuppression {
			filtered = append(filtered, finding)
		} else if finding.MetadataIdentity != nil {
			finding.MetadataIdentity.Suppressed = true
		}
	}
	return filtered
}

func forbiddenSuppressionAtItsDeclaration(message, declarationPath string, position sourcetext.Position) *finding.Finding {
	item := &finding.Finding{
		Diagnostic:                       results.Diagnostic{Rule: "forbidden-suppression", Origin: results.ProjectOrigin, Message: message, Path: declarationPath, Start: position},
		AddedDuringSuppressionEvaluation: true,
	}
	item.Source.Content = []byte{}
	return item
}

func configuredIgnoreMatchesFile(ignore configuration.IgnoreConfig, file string) bool {
	return ignore.File == "" || selection.MatchPatterns([]string{ignore.File}, nil, file)
}

func (processor Processor) levels(cfg *configuration.Config) func(string) ruleconfig.Level {
	return func(name string) ruleconfig.Level { return processor.RuleSet.DiagnosticLevel(cfg, name) }
}
