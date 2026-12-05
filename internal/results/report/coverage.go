package report

import (
	"cmp"
	"maps"
	"slices"
	"strings"
)

type RuleOutcome struct {
	Rule                             string `json:"rule"`
	Collected                        int    `json:"collected"`
	AddedDuringSuppressionEvaluation int    `json:"added_during_suppression_evaluation,omitempty"`
	Completed                        *int   `json:"completed,omitempty"`
}

func (a *Analysis) ProviderStatusesMergedAcrossBatches() []ProviderStatus {
	// Each repository batch reports its own providers.
	statuses := slices.Clone(a.Providers)
	slices.SortFunc(statuses, compareProviderStatuses)
	return slices.CompactFunc(statuses, func(x, y ProviderStatus) bool { return compareProviderStatuses(x, y) == 0 })
}

func compareProviderStatuses(x, y ProviderStatus) int {
	return cmp.Or(
		strings.Compare(string(x.Kind), string(y.Kind)),
		strings.Compare(x.Name, y.Name),
		strings.Compare(x.Version, y.Version),
		strings.Compare(x.Digest, y.Digest),
		compareBools(x.OnDemand, y.OnDemand),
		strings.Compare(x.Inactive, y.Inactive),
		slices.Compare(x.Incomplete, y.Incomplete),
	)
}

func compareBools(x, y bool) int {
	switch {
	case x == y:
		return 0
	case x:
		return 1
	default:
		return -1
	}
}

func (a *Analysis) RuleOutcomesMergedAcrossBatches() []RuleOutcome {
	merged := map[string]RuleOutcome{}
	for _, collection := range a.CollectedByRule {
		outcome := merged[collection.Rule]
		outcome.Rule = collection.Rule
		outcome.Collected += collection.Findings
		outcome.Completed = new(collection.Completed + valueOrZero(outcome.Completed))
		merged[collection.Rule] = outcome
	}
	addSuppressionFindings := func(rule string, findings int) {
		outcome := merged[rule]
		outcome.Rule = rule
		outcome.AddedDuringSuppressionEvaluation += findings
		merged[rule] = outcome
	}
	for _, added := range a.FindingsAddedDuringSuppressionEvaluationByRule {
		addSuppressionFindings(added.Rule, added.Findings)
	}
	for _, diagnostic := range a.Diagnostics {
		if diagnostic.ConfiguredIgnoreNotice {
			addSuppressionFindings(diagnostic.Rule, 1)
		}
	}
	outcomes := make([]RuleOutcome, 0, len(merged))
	for _, name := range slices.Sorted(maps.Keys(merged)) {
		outcomes = append(outcomes, merged[name])
	}
	return outcomes
}

func valueOrZero(count *int) int {
	if count == nil {
		return 0
	}
	return *count
}
