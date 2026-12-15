package suspicious_test

import (
	"testing"

	"actionlint.kjanat.dev/v2/internal/checking/rules/suspicious"
	"actionlint.kjanat.dev/v2/internal/development/tests/testutil/rulefixture"
)

func TestWorkflowWithoutTriggersIsReportedAtTheValueOfOn(t *testing.T) {
	t.Parallel()
	for on, position := range map[string]string{
		"on: {}\n": "1:5",
		"on: []\n": "1:5",
		"on:\n":    "1:4",
	} {
		rulefixture.Require(t, suspicious.EmptyTriggersRule, on+rulefixture.JobThatEchoes,
			position+`: warning: "on" defines no event trigger, so no event ever starts this workflow`,
		)
	}
}
