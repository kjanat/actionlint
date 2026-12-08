package report

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/model/rule"
	"actionlint.kjanat.dev/v2/internal/model/severity"
	"actionlint.kjanat.dev/v2/internal/results"
)

func TestConfiguredIgnoresMergeAcrossProjects(t *testing.T) {
	t.Parallel()
	location := ConfiguredIgnoreLocation{File: "shared.toml", Position: sourcetext.Position{Line: 3, Column: 1}}
	candidate := func(level severity.Severity) ConfiguredIgnoreEvidence {
		diagnostic := results.Publish(results.Diagnostic{Rule: "unused-suppression", Path: location.File, Start: location.Position, Severity: level}, results.DiagnosticSource{})
		return UnusedConfiguredIgnore{Location: location, Diagnostics: []results.PublishedDiagnostic{diagnostic}}
	}
	for _, tc := range []struct {
		name   string
		second ConfiguredIgnoreEvidence
		want   severity.Severity
	}{
		{"use in another project", UsedConfiguredIgnore(location), ""},
		{"incomplete project", UncheckedConfiguredIgnore(location), ""},
		{"project with unknown config", UnknownConfiguredIgnoreScope{}, ""},
		{"highest configured severity", candidate(severity.Error), severity.Error},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			inline := results.Publish(results.Diagnostic{Rule: "unused-suppression", Path: "entry.yml", Severity: severity.Info}, results.DiagnosticSource{})
			first, second := Analysis{Diagnostics: []results.PublishedDiagnostic{inline}}, Analysis{}
			first.RecordConfiguredIgnores([]ConfiguredIgnoreEvidence{candidate(severity.Info)})
			second.RecordConfiguredIgnores([]ConfiguredIgnoreEvidence{tc.second})
			result, err := Merge(first, second)
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Diagnostics) == 0 || result.Diagnostics[0].Path != inline.Path || result.Diagnostics[0].ConfiguredIgnoreNotice ||
				tc.want == "" && len(result.Diagnostics) != 1 ||
				tc.want != "" && (len(result.Diagnostics) != 2 || !result.Diagnostics[1].ConfiguredIgnoreNotice || result.Diagnostics[1].Severity != tc.want) {
				t.Fatalf("diagnostics = %+v", result.Diagnostics)
			}
		})
	}
}

func TestConfiguredIgnoresRejectedMergeRetainsUnrelatedNotice(t *testing.T) {
	t.Parallel()
	candidate := func(path string) ConfiguredIgnoreEvidence {
		location := ConfiguredIgnoreLocation{File: path, Position: sourcetext.Position{Line: 1, Column: 1}}
		diagnostic := results.Publish(results.Diagnostic{
			Rule: "unused-suppression", Path: path, Start: location.Position, Severity: severity.Info,
		}, results.DiagnosticSource{})
		return UnusedConfiguredIgnore{Location: location, Diagnostics: []results.PublishedDiagnostic{diagnostic}}
	}
	first := Analysis{Rules: []rule.Descriptor{{Name: "plugin-rule", Provider: "first"}}}
	first.RecordConfiguredIgnores([]ConfiguredIgnoreEvidence{candidate("shared.toml"), candidate("independent.toml")})
	rejected := Analysis{Rules: []rule.Descriptor{{Name: "plugin-rule", Provider: "second"}}}
	rejected.RecordConfiguredIgnores([]ConfiguredIgnoreEvidence{candidate("shared.toml"), candidate("rejected.toml")})
	if _, err := Merge(first, rejected); err == nil {
		t.Fatal("conflicting plugin metadata merged")
	}
	first.RecordUnmergedConfiguredIgnores(rejected)
	if len(first.Diagnostics) != 1 || first.Diagnostics[0].Path != "independent.toml" || !first.Diagnostics[0].ConfiguredIgnoreNotice {
		t.Fatalf("expected only the independent notice: %+v", first.Diagnostics)
	}
}
