package correctness

import (
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/rules/reporting"
	"actionlint.kjanat.dev/v2/internal/languages/byteoffset"
	"actionlint.kjanat.dev/v2/internal/model/applicability"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/results"
)

type indexedSource struct {
	text  string
	index func() byteoffset.YAMLIndex
}

func indexSource(text string) indexedSource {
	return indexedSource{text, sync.OnceValue(func() byteoffset.YAMLIndex { return byteoffset.NewYAMLIndex(text) })}
}

type listedValue struct {
	text     string
	position sourcetext.Position
}

func listedValues(values []*definition.String) []listedValue {
	listed := make([]listedValue, len(values))
	for i, value := range values {
		listed[i] = listedValue{value.Text(), sourcetext.ZeroIfNil(reporting.SourcePosition(value))}
	}
	return listed
}

func eventPosition(event definition.Event) *sourcetext.Position {
	switch event := event.(type) {
	case *definition.WebhookEvent:
		return event.Pos
	case *definition.ScheduledEvent:
		return event.Pos
	case *definition.WorkflowDispatchEvent:
		return event.Pos
	case *definition.RepositoryDispatchEvent:
		return event.Pos
	case *definition.WorkflowCallEvent:
		return event.Pos
	case *definition.ImageVersionEvent:
		return event.Pos
	default:
		panic("unreachable")
	}
}

func (rule *eventsCheck) checkRepeatedEvents(events []definition.Event) {
	names := make([]listedValue, len(events))
	for i, event := range events {
		names[i] = listedValue{event.EventName(), sourcetext.ZeroIfNil(eventPosition(event))}
	}
	rule.checkRepeatedValues(names, `event %q is listed more than once in "on" section`)
}

func (rule *eventsCheck) checkRepeatedTypes(hook string, types []*definition.String) {
	rule.checkRepeatedValues(listedValues(types), "activity type %q is listed more than once for %q event", hook)
}

// A later pattern overrides earlier ones: https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#example-including-and-excluding-branches
func (rule *eventsCheck) checkRepeatedPatterns(hook, filter string, patterns []*definition.String) {
	start := 0
	for i := 1; i <= len(patterns); i++ {
		if i < len(patterns) && bothIncludeOrBothExclude(patterns[i-1], patterns[i]) {
			continue
		}
		rule.checkRepeatedValues(listedValues(patterns[start:i]), "pattern %q is listed more than once in %q filter of %q event", filter, hook)
		start = i
	}
}

func bothIncludeOrBothExclude(a, b *definition.String) bool {
	return !a.ContainsExpression() && !b.ContainsExpression() &&
		strings.HasPrefix(a.Text(), "!") == strings.HasPrefix(b.Text(), "!")
}

func (rule *eventsCheck) checkRepeatedFilter(hook string, filter *definition.WebhookEventFilter) {
	if !filter.IsEmpty() {
		rule.checkRepeatedPatterns(hook, filter.Name.Text(), filter.Values)
	}
}

func (rule *eventsCheck) checkRepeatedValues(values []listedValue, description string, context ...any) {
	first := make(map[string]sourcetext.Position, len(values))
	for i, value := range values {
		if value.text == "" {
			continue
		}
		earlier, repeated := first[value.text]
		if !repeated {
			first[value.text] = value.position
			continue
		}
		finding := repeatedValueFinding(value.position, earlier, fmt.Sprintf(description, append([]any{value.text}, context...)...))
		finding.Fixes = repeatedEntryFixes(rule.source, values[i-1], value, "-", applicability.Safe)
		rule.Findings = append(rule.Findings, finding)
	}
}

func (rule *eventsCheck) checkRepeatedSchedules(schedules []*definition.ScheduleEntry) {
	type schedule struct{ cron, timezone string }
	first := make(map[schedule]sourcetext.Position, len(schedules))
	for i, entry := range schedules {
		key := schedule{entry.Cron.Text(), entry.Timezone.Text()}
		position := sourcetext.ZeroIfNil(entry.Cron.Pos)
		earlier, repeated := first[key]
		if !repeated {
			first[key] = position
			continue
		}
		finding := repeatedValueFinding(position, earlier, fmt.Sprintf(`cron %q is listed more than once in "schedule" section`, key.cron))
		if entry.Timezone == nil {
			previous := schedules[i-1].Cron
			finding.Fixes = repeatedEntryFixes(rule.source, listedValue{previous.Text(), sourcetext.ZeroIfNil(previous.Pos)}, listedValue{key.cron, position}, "- cron:", applicability.Suggested)
		}
		rule.Findings = append(rule.Findings, finding)
	}
}

func repeatedValueFinding(position, earlier sourcetext.Position, message string) reporting.StepFinding {
	finding := reporting.Warning("events", "duplicate-trigger-value", &position, "%s. previously listed at %s", message, earlier)
	finding.Help = "Delete the repeated entry."
	return finding
}

func repeatedEntryFixes(source indexedSource, previous, repeated listedValue, blockEntryPrefix string, kind applicability.Applicability) []results.Fix {
	edit, ok := entryDeletion(source, previous, repeated, blockEntryPrefix)
	if !ok {
		return nil
	}
	return []results.Fix{{Description: fmt.Sprintf("Delete the repeated %q", repeated.text), Applicability: kind, Edits: []results.Edit{edit}}}
}

func entryDeletion(indexed indexedSource, previous, repeated listedValue, blockEntryPrefix string) (results.Edit, bool) {
	source, index := indexed.text, indexed.index()
	previousStart, previousErr := index.Offset(previous.position)
	repeatedStart, repeatedErr := index.Offset(repeated.position)
	if previousErr != nil || repeatedErr != nil {
		return results.Edit{}, false
	}
	previousLength, previousPlain := lengthInSource(source[previousStart:], previous.text)
	repeatedLength, repeatedPlain := lengthInSource(source[repeatedStart:], repeated.text)
	previousEnd := previousStart + previousLength
	if !previousPlain || !repeatedPlain || previousEnd > repeatedStart {
		return results.Edit{}, false
	}
	start, end := previous.position, repeated.position
	start.Column += utf8.RuneCountInString(source[previousStart:previousEnd])
	end.Column += utf8.RuneCountInString(source[repeatedStart : repeatedStart+repeatedLength])

	between := source[previousEnd:repeatedStart]
	restOfPreviousLine, followingLines, onLaterLine := strings.Cut(between, "\n")
	restOfRepeatedLine, _, _ := strings.Cut(source[repeatedStart+repeatedLength:], "\n")
	restOfRepeatedLine = strings.TrimSuffix(restOfRepeatedLine, "\r")
	switch {
	case onLaterLine && strings.Join(strings.Fields(followingLines), " ") == blockEntryPrefix && strings.TrimSpace(restOfRepeatedLine) == "":
		start.Column += utf8.RuneCountInString(strings.TrimSuffix(restOfPreviousLine, "\r"))
		end.Column += utf8.RuneCountInString(restOfRepeatedLine)
	case strings.TrimSpace(between) == "," && (!onLaterLine || !strings.Contains(restOfRepeatedLine, "#")):
	default:
		return results.Edit{}, false
	}
	return results.Edit{Start: start, End: end}, true
}

func lengthInSource(source, value string) (int, bool) {
	spelling := value
	switch {
	case strings.HasPrefix(source, "'"):
		spelling = "'" + strings.ReplaceAll(value, "'", "''") + "'"
	case strings.HasPrefix(source, `"`):
		spelling = `"` + value + `"`
	}
	if len(source) < len(spelling) || !strings.EqualFold(source[:len(spelling)], spelling) {
		return 0, false
	}
	return len(spelling), true
}
