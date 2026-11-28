package policy

import (
	"errors"
	"strings"
	"testing"

	"actionlint.kjanat.dev/v2/internal/base/sha256hex"
	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/input/configuration"
	"actionlint.kjanat.dev/v2/internal/results/report"
)

func TestConfiguredIgnoreInventoryFailure(t *testing.T) {
	t.Parallel()
	revision, err := sourcetext.NewRevision("entry.yml", sha256hex.Digest([]byte("test")))
	if err != nil {
		t.Fatal(err)
	}
	file := evaluatedBatch{Batch{Project: "repo", Source: revision, ConfiguredIgnoreFiles: FailedConfiguredIgnoreInventory(errors.New("permission denied"))}}
	checks := configuredInventoryFailures([]evaluatedBatch{file, file})
	if len(checks) != 1 || checks[0].Rule != "unused-suppression" || checks[0].Source.Document != revision.Document() ||
		!strings.Contains(checks[0].Reason, "permission denied") {
		t.Fatalf("inventory failures = %+v", checks)
	}
}

func TestConfiguredIgnoreCoverageWithIncompleteTarget(t *testing.T) {
	t.Parallel()
	revision, err := sourcetext.NewRevision("entry.yml", sha256hex.Digest([]byte("test")))
	if err != nil {
		t.Fatal(err)
	}
	ref := sourcetext.Reference{Document: revision.Document(), Revision: revision.Digest()}
	for _, check := range []report.IncompleteCheck{
		{Source: ref},
		{Rule: "shellcheck", Invocation: report.CheckInvocation{Entry: ref}},
	} {
		project := configuredProject{
			inventory: KnownConfiguredIgnoreFiles([]string{"entry.yml"}),
			checked:   map[string]evaluatedBatch{"entry.yml": {Batch{Source: revision}}},
			selectors: make(map[configuredSelector]configuredCoverage),
		}
		if got := project.coverage(configuration.IgnoreConfig{File: "entry.yml"}, "shellcheck", indexConfiguredIncomplete([]report.IncompleteCheck{check})); got.covered {
			t.Fatalf("covered an incomplete target: %+v", check)
		}
	}
}
