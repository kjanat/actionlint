package report

import (
	"cmp"
	"maps"
	"slices"
	"strings"
)

func (a Analysis) ProviderStatusesMergedAcrossBatches() []ProviderStatus {
	// Each repository batch reports its own providers.
	statuses := slices.Clone(a.Providers)
	slices.SortStableFunc(statuses, func(x, y ProviderStatus) int {
		return cmp.Or(strings.Compare(string(x.Kind), string(y.Kind)), strings.Compare(x.Name, y.Name), strings.Compare(x.Inactive, y.Inactive))
	})
	return slices.CompactFunc(statuses, func(x, y ProviderStatus) bool {
		return x.Kind == y.Kind && x.Name == y.Name && x.Version == y.Version && x.Digest == y.Digest &&
			x.OnDemand == y.OnDemand && x.Inactive == y.Inactive && slices.Equal(x.Incomplete, y.Incomplete)
	})
}

func (a Analysis) RuleCollectionsMergedAcrossBatches() []RuleCollection {
	merged := map[string]RuleCollection{}
	for _, collection := range a.CollectedByRule {
		total := merged[collection.Rule]
		total.Rule = collection.Rule
		total.Findings += collection.Findings
		total.Completed += collection.Completed
		merged[collection.Rule] = total
	}
	collections := make([]RuleCollection, 0, len(merged))
	for _, name := range slices.Sorted(maps.Keys(merged)) {
		collections = append(collections, merged[name])
	}
	return collections
}
