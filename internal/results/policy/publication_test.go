package policy_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sha256hex"
	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/model/workflows/facts"
	"actionlint.kjanat.dev/v2/internal/results"
	"actionlint.kjanat.dev/v2/internal/results/finding"
	"actionlint.kjanat.dev/v2/internal/results/policy"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

func TestPublicationDeduplicatesInferredAliasReferencesWithinEntry(t *testing.T) {
	t.Parallel()
	input := []*finding.Finding{
		{Rule: "expression-reference", Message: "same anchored expression", Start: sourcetext.Position{Line: 1, Column: 1}, InferredReference: true, Reference: &sourcetext.Reference{Document: "workflow", Revision: "revision", Node: "first invocation"}},
		{Rule: "expression-reference", Message: "same anchored expression", Start: sourcetext.Position{Line: 1, Column: 1}, InferredReference: true, Reference: &sourcetext.Reference{Document: "workflow", Revision: "revision", Node: "second invocation"}},
	}
	rules := checking.ConfigurationRules()
	p := preparePolicy(rules, nil, policy.DocumentInputs{Path: "ci.yml", Content: []byte("value")}, nil, input)
	result, err := policy.Publish([]policy.Batch{{Processor: policy.Processor{RuleSet: rules}, Policy: p, Findings: input}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Diagnostics) != 1 {
		t.Fatalf("inferred alias owners produced duplicates: %+v", result.Diagnostics)
	}
	if input[0].Path != "" || input[1].Path != "" {
		t.Fatal("publication mutated its raw input records")
	}
}

func TestPublicationRejectsUnpreparedFindings(t *testing.T) {
	t.Parallel()
	input := []*finding.Finding{{Rule: "expression-reference", Message: "prepared"}}
	rules := checking.ConfigurationRules()
	p := preparePolicy(rules, nil, policy.DocumentInputs{Path: "valid.yml"}, nil, input)
	result, err := policy.Publish([]policy.Batch{
		{InputPath: "ci.yml", Findings: []*finding.Finding{{Rule: "action", Message: "unprepared"}}},
		{Processor: policy.Processor{RuleSet: rules}, Policy: p, Findings: input},
	}, nil)
	if err == nil || len(result.Diagnostics) != 1 || result.Diagnostics[0].Message != "prepared" {
		t.Fatalf("unprepared finding escaped publication: result=%+v error=%v", result, err)
	}
}

func TestPublicationCopiesEntryContent(t *testing.T) {
	t.Parallel()
	content := []byte("entry token\n")
	input := []*finding.Finding{{Rule: "expression-reference", Message: "finding", Start: sourcetext.Position{Line: 1, Column: 1}}}
	rules := checking.ConfigurationRules()
	p := preparePolicy(rules, nil, policy.DocumentInputs{Path: "ci.yml", Content: content}, nil, input)
	result, err := policy.Publish([]policy.Batch{{Processor: policy.Processor{RuleSet: rules}, Policy: p, Findings: input}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Diagnostics) != 1 {
		t.Fatalf("missing source: %+v", result)
	}
	content[0] = 'X'
	if string(result.Diagnostics[0].Source.Content) != "entry token\n" {
		t.Fatal("publication reflects a later write to the caller's content")
	}
	result.Diagnostics[0].Source.Content[1] = 'Y'
	if content[1] != 'n' {
		t.Fatal("published source mutation escaped to the caller")
	}
}

func TestPublicationFailureInvalidatesUnusedSuppressionProof(t *testing.T) {
	t.Parallel()
	content := []byte("# actionlint-ignore-next-line expression-reference -- intentional\nrun: echo ok\n")
	ref := sourcetext.Reference{Document: "shared-action", Revision: sha256hex.Digest(content)}
	references := map[string]facts.SourceIndex{"action.yml": {Document: ref}}
	rules := checking.ConfigurationRules()
	p := preparePolicy(rules, nil, policy.DocumentInputs{Path: "action.yml", ConfigPath: "action.yml", Content: content}, nil, nil)
	result, err := policy.Publish([]policy.Batch{
		{Processor: policy.Processor{RuleSet: rules}, Policy: p, References: references},
		{InputPath: "failed.yml", References: references, Findings: []*finding.Finding{{Rule: "action", Message: "unprepared"}}},
	}, nil)
	if err == nil || len(result.Diagnostics) != 0 || len(result.IncompleteChecks) != 1 || result.IncompleteChecks[0].Source != ref {
		t.Fatalf("failed invocation allowed an unused-suppression claim: result=%+v error=%v", result, err)
	}
}

func TestPublicationCopiesForeignSourceOnceForOneHundredFindings(t *testing.T) {
	t.Parallel()
	content := bytes.Repeat([]byte("echo ok\n"), 8192)
	input := make([]*finding.Finding, 100)
	for i := range input {
		input[i] = &finding.Finding{Path: "shared/action.yml", Source: results.DiagnosticSource{Content: content}, Rule: "expression-reference", Message: "finding", Start: sourcetext.Position{Line: i + 1, Column: 1}}
	}
	rules := checking.ConfigurationRules()
	p := preparePolicy(rules, nil, policy.DocumentInputs{Path: "ci.yml", Content: []byte("entry\n")}, nil, input)
	result, err := policy.Publish([]policy.Batch{{Processor: policy.Processor{RuleSet: rules}, Policy: p, Findings: input}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Diagnostics) != len(input) {
		t.Fatalf("retained %d findings, want %d", len(result.Diagnostics), len(input))
	}
	first := &result.Diagnostics[0].Source.Content[0]
	if first == &content[0] {
		t.Fatal("publication shares the caller's content array")
	}
	for _, reported := range result.Diagnostics {
		if len(reported.Source.Content) != 65536 || &reported.Source.Content[0] != first {
			t.Fatal("shared source was copied separately for each finding")
		}
	}
	content[0] = 'X'
	if result.Diagnostics[0].Source.Content[0] != 'e' {
		t.Fatal("caller mutation changed the published source")
	}
}

func TestConfiguredIgnorePublicationPreservesCoveredSource(t *testing.T) {
	t.Parallel()
	rules := checking.ConfigurationRules()
	config, err := rules.Read("config.yaml", func(string) ([]byte, error) {
		return []byte(`lint:
  rules:
    correctness:
      unused-suppression: info
ignores:
  - {rule: expression-reference, file: valid.yml}
  - {rule: expression-reference, file: failed.yml}
`), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config
	revision := func(path string) sourcetext.Revision {
		rev, err := sourcetext.NewRevision(path, sha256hex.Digest([]byte(path)))
		if err != nil {
			t.Fatal(err)
		}
		return rev
	}
	inventory := policy.KnownConfiguredIgnoreFiles([]string{"valid.yml", "failed.yml"})
	valid := policy.Batch{
		Project: "repo", InputPath: "valid.yml", Source: revision("valid.yml"), ConfiguredIgnoreFiles: inventory,
		Processor: policy.Processor{RuleSet: rules},
		Policy:    preparePolicy(rules, cfg, policy.DocumentInputs{Path: "valid.yml"}, nil, nil),
	}
	failed := policy.Batch{
		Project: "repo", InputPath: "failed.yml", Source: revision("failed.yml"), ConfiguredIgnoreFiles: inventory,
		ConfiguredIgnoreConfig: cfg,
		Findings:               []*finding.Finding{{Rule: "action", Message: "unprepared"}},
	}
	pub, err := policy.Publish([]policy.Batch{valid, failed}, nil)
	if err == nil || !strings.Contains(err.Error(), "failed.yml") || len(pub.IncompleteChecks) != 1 ||
		pub.IncompleteChecks[0].Source.Document != failed.Source.Document() {
		t.Fatalf("expected publication failure for failed.yml: %+v, %v", pub, err)
	}
	var analysis report.Analysis
	analysis.RecordConfiguredIgnores(pub.ConfiguredIgnores)
	if len(analysis.Diagnostics) != 1 || analysis.Diagnostics[0].Start.Line != 6 || !analysis.Diagnostics[0].ConfiguredIgnoreNotice {
		t.Fatalf("expected unused ignore for valid.yml only: %+v", analysis.Diagnostics)
	}
}

func TestConfiguredIgnoreWithoutLocation(t *testing.T) {
	t.Parallel()
	rules := checking.ConfigurationRules()
	cfg := &configuration.Config{Ignores: configuration.IgnoreConfigs{{Rule: "expression-reference", File: "ci.yml"}}}
	rev, err := sourcetext.NewRevision("ci.yml", sha256hex.Digest([]byte("workflow")))
	if err != nil {
		t.Fatal(err)
	}
	pub, err := policy.Publish([]policy.Batch{{
		Processor: policy.Processor{RuleSet: rules}, Project: "repo", InputPath: "ci.yml", Source: rev,
		ConfiguredIgnoreFiles: policy.KnownConfiguredIgnoreFiles([]string{"ci.yml"}),
		Policy:                preparePolicy(rules, cfg, policy.DocumentInputs{Path: "ci.yml"}, nil, nil),
	}}, nil)
	if err != nil || len(pub.ConfiguredIgnores) != 0 || len(policy.UncheckedConfiguredIgnores(cfg)) != 0 {
		t.Fatalf("ignore with no location generated evidence: %+v, %v", pub, err)
	}
}

func TestConfiguredIgnorePluginRuleAvailability(t *testing.T) {
	t.Parallel()
	descriptor := rule.Descriptor{Name: "fixture-plugin-check", Provider: "fixture", Category: "correctness", Maturity: "stable", Recommended: true, DefaultLevel: "error"}
	rules, err := checking.ConfigurationRules().WithRegisteredRules(configuration.RuleRegistration{
		Declaration: rule.Declaration{Descriptor: descriptor},
	})
	if err != nil {
		t.Fatal(err)
	}
	config, err := rules.Read("config.yaml", func(string) ([]byte, error) {
		return []byte(`lint:
  rules:
    correctness:
      unused-suppression: info
ignores: [{rule: fixture-plugin-check, file: ci.yml}]
`), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	rev, err := sourcetext.NewRevision("ci.yml", sha256hex.Digest([]byte("workflow")))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		run  []rule.Descriptor
		want int
	}{
		{"provider ran", []rule.Descriptor{descriptor}, 1},
		{"provider unavailable", nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			batch := policy.Batch{
				Processor: policy.Processor{RuleSet: rules}, Project: "repo", InputPath: "ci.yml", Source: rev,
				ConfiguredIgnoreFiles: policy.KnownConfiguredIgnoreFiles([]string{"ci.yml"}),
				Policy:                preparePolicy(rules, config.Config, policy.DocumentInputs{Path: "ci.yml"}, nil, nil),
				RulesRun:              tc.run,
			}
			pub, err := policy.Publish([]policy.Batch{batch}, nil)
			var analysis report.Analysis
			analysis.RecordConfiguredIgnores(pub.ConfiguredIgnores)
			if err != nil || len(analysis.Diagnostics) != tc.want {
				t.Fatalf("configured-ignore diagnostics = %+v, want %d, error = %v", analysis.Diagnostics, tc.want, err)
			}
			if tc.want == 0 {
				if len(pub.ConfiguredIgnores) != 1 {
					t.Fatalf("expected unchecked evidence: %+v", pub.ConfiguredIgnores)
				}
				if _, ok := pub.ConfiguredIgnores[0].(report.UncheckedConfiguredIgnore); !ok {
					t.Fatalf("evidence = %T, want UncheckedConfiguredIgnore", pub.ConfiguredIgnores[0])
				}
			}
		})
	}
}

func TestConfiguredIgnoreNativeRuleAvailability(t *testing.T) {
	t.Parallel()
	rules := checking.ConfigurationRules()
	for _, tc := range []struct {
		name, file, rule string
		paths            []string
		want             int
	}{
		{"workflow rule on action", "action.yml", "missing-permissions", []string{"action.yml"}, 0},
		{"workflow rule on workflow", "ci.yml", "missing-permissions", []string{"ci.yml"}, 1},
		{"workflow rule on mixed selection", "*.yml", "missing-permissions", []string{"action.yml", "ci.yml"}, 1},
		{"script interpolation on action", "action.yml", "script-interpolation", []string{"action.yml"}, 1},
		{"context availability on action", "action.yml", "context-availability", []string{"action.yml"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			config, err := rules.Read("config.yaml", func(string) ([]byte, error) {
				return fmt.Appendf(nil, `lint:
  rules:
    correctness:
      unused-suppression: info
      context-availability: error
      script-interpolation: error
    security:
      missing-permissions: error
ignores: [{rule: %s, file: %q}]
`, tc.rule, tc.file), nil
			})
			if err != nil {
				t.Fatal(err)
			}
			inventory := policy.KnownConfiguredIgnoreFiles(tc.paths)
			var batches []policy.Batch
			for _, path := range tc.paths {
				rev, err := sourcetext.NewRevision(path, sha256hex.Digest([]byte(path)))
				if err != nil {
					t.Fatal(err)
				}
				batch := policy.Batch{
					Processor: policy.Processor{RuleSet: rules}, Project: "repo", InputPath: path, Source: rev, Action: path == "action.yml",
					ConfiguredIgnoreFiles: inventory,
					Policy:                preparePolicy(rules, config.Config, policy.DocumentInputs{Path: path}, nil, nil),
				}
				if !batch.Action {
					declared, _ := rules.FindRule(tc.rule)
					batch.RulesRun = []rule.Descriptor{declared.Descriptor}
				}
				if level := batch.Policy.Scope.DiagnosticLevel(tc.rule); level != "error" {
					t.Fatalf("configured rule level for %s = %q, want error", path, level)
				}
				batches = append(batches, batch)
			}
			pub, err := policy.Publish(batches, nil)
			var analysis report.Analysis
			analysis.RecordConfiguredIgnores(pub.ConfiguredIgnores)
			if err != nil || len(analysis.Diagnostics) != tc.want {
				t.Fatalf("configured-ignore diagnostics = %+v, want %d, error = %v", analysis.Diagnostics, tc.want, err)
			}
		})
	}
}
