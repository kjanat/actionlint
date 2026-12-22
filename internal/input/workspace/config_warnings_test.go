package workspace_test

import (
	"bytes"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/input/configuration/configreport"
	"actionlint.kjanat.dev/v2/internal/input/workspace"
)

func TestConfigUnknownKeysWarnWithoutRejecting(t *testing.T) {
	t.Parallel()
	path := writeToolFixture(t, t.TempDir(), "actionlint.yaml", `config-variable: [FOO]
self-hosted-runner:
  label: [custom]
paths:
  '**':
    ignores: [something]
`)
	inspection, err := checking.ConfigurationRules().Inspect(configuration.ConfigFileSelection{Path: path}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(inspection.Warnings) != 3 {
		t.Fatalf("warnings: %+v", inspection.Warnings)
	}
	for i, line := range []int{1, 3, 6} {
		warning := inspection.Warnings[i]
		if warning.Line != line || warning.Column < 1 || !strings.Contains(warning.Message, "ignored. Expected") {
			t.Fatalf("unhelpful warning: %+v", warning)
		}
	}
	var log bytes.Buffer
	session, err := workspace.New(t.Context(), workspace.Options{ConfigFile: path, LogWriter: &log, Rules: checking.ConfigurationRules()})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := session.ConfigForProject(nil); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Count(log.String(), "warning:") != 3 {
		t.Fatalf("warnings missing or repeated: %s", &log)
	}
	if _, err := checking.ConfigurationRules().ParseOverlay("config", []byte("config-variable: [FOO]")); err == nil {
		t.Fatal("new inline input must reject unknown keys")
	}
}

func TestConfigWarningsAreSuppressedOnRequest(t *testing.T) {
	t.Parallel()
	path := writeToolFixture(t, t.TempDir(), "actionlint.yaml", "config-variable: [FOO]\n")
	var log bytes.Buffer
	session, err := workspace.New(t.Context(), workspace.Options{ConfigFile: path, LogWriter: &log, SuppressWarnings: true, Rules: checking.ConfigurationRules()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.ConfigForProject(nil); err != nil {
		t.Fatal(err)
	}
	if log.Len() != 0 {
		t.Fatalf("suppressed warnings reached the log: %s", &log)
	}
}

func TestConfigWarningSurvivesOverlay(t *testing.T) {
	t.Parallel()
	path := writeToolFixture(t, t.TempDir(), "actionlint.yaml", "config-variable: [FOO]\n")
	overlay, err := checking.ConfigurationRules().ParseOverlay("config", []byte("config-variables: [BAR]"))
	if err != nil {
		t.Fatal(err)
	}
	var report configreport.Report
	session, err := workspace.New(t.Context(), workspace.Options{ConfigFile: path, ConfigOverlays: []configuration.Overlay{overlay}, OnConfigLoaded: func(value configreport.Report) { report = value }, Rules: checking.ConfigurationRules()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.ConfigForProject(nil); err != nil {
		t.Fatal(err)
	}
	if len(report.Inspection.Warnings) != 1 || report.Inspection.Warnings[0].Line != 1 {
		t.Fatalf("file warning lost: %+v", report)
	}
}
