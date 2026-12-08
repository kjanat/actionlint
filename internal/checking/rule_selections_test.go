package checking

import (
	"slices"
	"testing"

	"actionlint.kjanat.dev/v2/internal/input/checkrequest"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/configuration/rulebinding"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/results/finding"
	"actionlint.kjanat.dev/v2/internal/results/policy"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

func TestRuleSelectionsUseEachEntryConfiguration(t *testing.T) {
	t.Parallel()
	rules := ConfigurationRules()
	batch := func(source string, presets configuration.Presets) *policy.Batch {
		t.Helper()
		parsed, err := rules.ParseConfig([]byte(source))
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := rules.ResolveSettings(presets, parsed)
		if err != nil {
			t.Fatal(err)
		}
		return &policy.Batch{Processor: policy.Processor{RuleSet: rules}, Policy: policy.DocumentInputs{Scope: rulebinding.NewRegistry(rules).Prepare(cfg, cfg, cfg)}}
	}
	result := analysisResult{files: []analyzedFile{
		{
			rules:       []rule.Descriptor{{Name: "expression"}, {Name: "errexit-status", Maturity: rule.NurseryMaturity}},
			errors:      []*finding.Finding{{Rule: "script-interpolation"}, {Rule: "expression"}},
			publication: batch("{lint: {rules: {correctness: {script-interpolation: warn}}}}", configuration.Presets{}),
		},
		{
			rules:       []rule.Descriptor{{Name: "expression", Maturity: rule.StableMaturity}, {Name: "errexit-status", Maturity: rule.NurseryMaturity}},
			publication: batch("{}", configuration.Presets{Strict: true, Experimental: new(true)}),
		},
		{rules: []rule.Descriptor{{Name: "id"}}},
	}}
	want := []report.RuleSelection{
		{Rule: "errexit-status", Maturity: "nursery", Level: "off", Source: "default"},
		{Rule: "errexit-status", Maturity: "nursery", Level: "warn", Source: "--experimental=true"},
		{Rule: "expression", Maturity: "stable", Level: "on", Source: "--strict"},
		{Rule: "expression", Maturity: "stable", Level: "on", Source: "default"},
		{Rule: "script-interpolation", Maturity: "stable", Level: "warn", Source: "lint.rules.correctness.script-interpolation"},
	}
	result.recordRuleSelections()
	if !slices.Equal(result.RuleSelections, want) {
		t.Fatalf("RuleSelections = %+v\nwant %+v", result.RuleSelections, want)
	}
	if want := []report.ExperimentalSetting{{}}; !slices.Equal(result.ExperimentalSettings, want) {
		t.Fatalf("ExperimentalSettings = %+v, want %+v", result.ExperimentalSettings, want)
	}
}

func TestRuleSelectionsReadCleanLocalActionOverrides(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeSuppressionFixture(t, root, ".git/HEAD", "ref: refs/heads/master\n")
	writeSuppressionFixture(t, root, ".github/actionlint.yaml", "tools: {shellcheck: false, ruff: false}\noverrides:\n  - includes: ['.github/actions/**']\n    lint: {experimental: true}\n")
	writeSuppressionFixture(t, root, ".github/actions/probe/action.yml", "name: Probe\ndescription: Probe\nruns:\n  using: composite\n  steps:\n    - shell: bash\n      run: echo ok\n")
	path := writeSuppressionFixture(t, root, ".github/workflows/ci.yml", "on: push\npermissions: {}\njobs:\n  check:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: ./.github/actions/probe\n")
	result, err := Check(t.Context(), Options{WorkingDir: root, Verbose: true}, checkrequest.Request{Kind: checkrequest.Files, Paths: []string{path}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(result.ExperimentalSettings, report.ExperimentalSetting{Value: true, Configured: true}) {
		t.Errorf("ExperimentalSettings lack the action override: %+v", result.ExperimentalSettings)
	}
	if want := (report.RuleSelection{Rule: "errexit-status", Maturity: "nursery", Level: "warn", Source: "lint.experimental=true"}); !slices.Contains(result.RuleSelections, want) {
		t.Errorf("RuleSelections lack %+v: %+v", want, result.RuleSelections)
	}
}

func TestRuleSelectionsReadFileOverrides(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeSuppressionFixture(t, root, ".git/HEAD", "ref: refs/heads/master\n")
	writeSuppressionFixture(t, root, ".github/actionlint.yaml", "tools: {shellcheck: false, ruff: false}\nlint: {experimental: false}\noverrides:\n  - includes: ['.github/workflows/nursery.yml']\n    lint: {experimental: true}\n")
	workflow := "on: push\npermissions: {}\njobs:\n  check:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo ok\n"
	paths := []string{writeSuppressionFixture(t, root, ".github/workflows/nursery.yml", workflow), writeSuppressionFixture(t, root, ".github/workflows/stable.yml", workflow)}
	result, err := Check(t.Context(), Options{WorkingDir: root, Verbose: true}, checkrequest.Request{Kind: checkrequest.Files, Paths: paths})
	if err != nil {
		t.Fatal(err)
	}
	if want := []report.ExperimentalSetting{{Configured: true}, {Value: true, Configured: true}}; !slices.Equal(result.ExperimentalSettings, want) {
		t.Fatalf("ExperimentalSettings = %+v, want %+v", result.ExperimentalSettings, want)
	}
	for _, want := range []report.RuleSelection{
		{Rule: "errexit-status", Maturity: "nursery", Level: "off", Source: "lint.experimental=false"},
		{Rule: "errexit-status", Maturity: "nursery", Level: "warn", Source: "lint.experimental=true"},
	} {
		if !slices.Contains(result.RuleSelections, want) {
			t.Errorf("RuleSelections lack %+v: %+v", want, result.RuleSelections)
		}
	}
}
