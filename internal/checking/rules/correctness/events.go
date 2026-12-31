package correctness

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"actionlint.kjanat.dev/v2/internal/base/sourcetext"
	"actionlint.kjanat.dev/v2/internal/checking/define"
	"actionlint.kjanat.dev/v2/internal/checking/rules/reporting"
	"actionlint.kjanat.dev/v2/internal/languages/messages"
	"actionlint.kjanat.dev/v2/internal/model/applicability"
	"actionlint.kjanat.dev/v2/internal/model/contexts/events"
	"actionlint.kjanat.dev/v2/internal/model/workflows"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"github.com/robfig/cron/v3"
)

var EventsRule = &define.Rule{
	Name:        "events",
	Description: "Validate workflow triggers and their options",
	Category:    "correctness",
	Subcategory: "triggers",
	Recommended: true,
	Help:        "Fix the trigger name, activity type or filter.",
	Checks:      define.Fixed(define.Checks{Workflow: Events}),
}

type eventsCheck struct {
	reporting.Collector
	source indexedSource
}

func Events(n workflows.BoundWorkflow) []reporting.StepFinding {
	rule := &eventsCheck{source: indexSource(n.ContentText())}

	rule.checkRepeatedEvents(n.On)
	for _, e := range n.On {
		rule.checkEvent(e)
	}
	return rule.Findings
}

func (rule *eventsCheck) checkEvent(event definition.Event) {
	if e, ok := event.(*definition.ScheduledEvent); ok {
		for _, s := range e.Schedules {
			rule.checkCron(s.Cron)
			if s.Timezone != nil {
				rule.checkTimezone(s.Timezone)
			}
		}
		rule.checkRepeatedSchedules(e.Schedules)
	} else if e, ok := event.(*definition.WorkflowDispatchEvent); ok {
		rule.checkWorkflowDispatchEvent(e)
	} else if e, ok := event.(*definition.RepositoryDispatchEvent); ok {
		rule.checkRepeatedTypes(e.EventName(), e.Types)
	} else if e, ok := event.(*definition.WorkflowCallEvent); ok {
		rule.checkWorkflowCallEvent(e)
	} else if e, ok := event.(*definition.WebhookEvent); ok {
		rule.checkWebhookEvent(e)
	} else if e, ok := event.(*definition.ImageVersionEvent); ok {
		rule.checkImageVersionEvent(e)
	} else {
		panic("unreachable")
	}
}

// https://docs.github.com/en/actions/learn-github-actions/workflow-syntax-for-github-actions#onschedule
func (rule *eventsCheck) checkCron(spec *definition.String) {
	p := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
	sched, err := p.Parse(spec.Value)
	if err != nil {
		rule.Errorf(spec.Pos, "invalid CRON format %q in schedule event: %s", spec.Value, err.Error())
		return
	}

	start := sched.Next(time.Unix(0, 0))
	next := sched.Next(start)
	diff := next.Sub(start).Seconds()

	// (#14) https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#scheduled-events
	//
	// > The shortest interval you can run scheduled workflows is once every 5 minutes.
	if diff < 60.0*5 {
		rule.Errorf(spec.Pos, "scheduled job runs too frequently. it runs once per %g seconds. the shortest interval is once every 5 minutes", diff)
	}
}

// https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#onschedule
func (rule *eventsCheck) checkTimezone(tz *definition.String) {
	// Local is a Go host-timezone selector; UTC is a valid IANA alias for Etc/UTC.
	ok := tz.Value != "" && !strings.EqualFold(tz.Value, "local")
	if ok {
		_, err := time.LoadLocation(tz.Value)
		ok = err == nil
	}
	if !ok {
		rule.Errorf(tz.Pos, "invalid timezone %q in schedule event. it must be a valid IANA timezone name", tz.Value)
	}
}

func (rule *eventsCheck) filterNotAvailable(pos *sourcetext.Position, filter, hook string, available []string) {
	e := "events"
	if len(available) < 2 {
		e = "event"
	}
	rule.Errorf(pos, "%q filter is not available for %s event. it is only for %s %s", filter, hook, strings.Join(available, ", "), e)
}

func (rule *eventsCheck) checkExclusiveFilters(filter, ignore *definition.WebhookEventFilter, hook string, available []string) {
	if !filter.IsEmpty() && !ignore.IsEmpty() {
		rule.Errorf(sourcetext.NilUnlessPresent(ignore.Name.Position()), "both %q and %q filters cannot be used for the same event %q. note: use '!' to negate patterns", filter.Name.Text(), ignore.Name.Text(), hook)
	}
	if !slices.Contains(available, hook) {
		if !filter.IsEmpty() {
			rule.filterNotAvailable(sourcetext.NilUnlessPresent(filter.Name.Position()), filter.Name.Text(), hook, available)
		}
		if !ignore.IsEmpty() {
			rule.filterNotAvailable(sourcetext.NilUnlessPresent(ignore.Name.Position()), ignore.Name.Text(), hook, available)
		}
	}
}

// https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#webhook-events
func (rule *eventsCheck) checkWebhookEvent(event *definition.WebhookEvent) {
	hook := event.Hook.Text()

	types, ok := events.AllWebhookTypes[hook]
	if !ok {
		rule.Errorf(event.Pos, "unknown Webhook event %q. see https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#webhook-events for list of all Webhook event names", hook)
		return
	}

	rule.checkTypes(event.Hook.Text(), event.Types, types)
	rule.checkRepeatedTypes(hook, event.Types)
	rule.checkRepeatedPatterns(hook, "workflows", event.Workflows)
	for _, filter := range []*definition.WebhookEventFilter{event.Branches, event.BranchesIgnore, event.Tags, event.TagsIgnore, event.Paths, event.PathsIgnore} {
		rule.checkRepeatedFilter(hook, filter)
	}

	if hook == "workflow_run" {
		if len(event.Workflows) == 0 {
			rule.Error(event.Pos, "no workflow is configured for \"workflow_run\" event")
		}
	} else if event.WorkflowsName != nil {
		rule.Findings = append(rule.Findings, reporting.Warning("events", "", event.WorkflowsName.Pos, "\"workflows\" filter is not available for %s event. GitHub loads the workflow and the filter belongs to workflow_run event", hook))
	}

	rule.checkExclusiveFilters(
		event.Paths,
		event.PathsIgnore,
		hook,
		events.EventsWithField("paths"),
	)
	rule.checkExclusiveFilters(
		event.Branches,
		event.BranchesIgnore,
		hook,
		events.EventsWithField("branches"),
	)
	rule.checkExclusiveFilters(
		event.Tags,
		event.TagsIgnore,
		hook,
		events.EventsWithField("tags"),
	)
}

func (rule *eventsCheck) checkTypes(hook string, types []*definition.String, expected []string) {
	if len(expected) == 0 {
		for _, ty := range types {
			rule.Errorf(ty.Pos, "activity type %q cannot be specified for %q Webhook event, which has no activity types", ty.Value, hook)
		}
		return
	}

	for _, ty := range types {
		valid := slices.Contains(expected, ty.Value)
		if !valid {
			rule.Errorf(
				ty.Pos,
				"invalid activity type %q for %q Webhook event. available types are %s",
				ty.Value,
				hook,
				messages.SortedQuotes(expected),
			)
		}
	}
}

// https://docs.github.com/en/actions/learn-github-actions/reusing-workflows
func (rule *eventsCheck) checkWorkflowCallEvent(event *definition.WorkflowCallEvent) {
	for _, i := range event.Inputs {
		if i.Default == nil {
			continue
		}
		if !i.Default.ContainsExpression() {
			switch i.Type {
			case definition.WorkflowCallEventInputTypeNumber:
				if _, err := strconv.ParseFloat(i.Default.Text(), 64); err != nil && !errors.Is(err, strconv.ErrRange) {
					rule.Errorf(
						sourcetext.NilUnlessPresent(i.Default.Position()),
						"input of workflow_call event %q is typed as number but its default value %q cannot be parsed as a float number: %s",
						i.Name.Text(),
						i.Default.Text(),
						err,
					)
				}
			case definition.WorkflowCallEventInputTypeBoolean:
				if d := strings.ToLower(i.Default.Text()); d != "true" && d != "false" {
					rule.Errorf(
						sourcetext.NilUnlessPresent(i.Default.Position()),
						"input of workflow_call event %q is typed as boolean. its default value must be true or false but got %q",
						i.Name.Text(),
						i.Default.Text(),
					)
				}
			case definition.WorkflowCallEventInputTypeInvalid, definition.WorkflowCallEventInputTypeString:
			}
		}
		if i.Required != nil && i.Required.Value {
			rule.Errorf(
				sourcetext.NilUnlessPresent(i.Default.Position()),
				"input %q of workflow_call event has the default value %q, but it is also required. if an input is marked as required, its default value will never be used",
				i.Name.Text(),
				i.Default.Text(),
			)
		}
	}
}

// https://github.blog/changelog/2021-11-10-github-actions-input-types-for-manual-workflows/
// https://docs.github.com/en/actions/learn-github-actions/workflow-syntax-for-github-actions#onworkflow_dispatchinputs
func (rule *eventsCheck) checkWorkflowDispatchEvent(event *definition.WorkflowDispatchEvent) {
	for n, i := range event.Inputs {
		if i.Type == definition.WorkflowDispatchEventInputTypeChoice {
			if i.Options == nil {
				rule.Errorf(sourcetext.NilUnlessPresent(i.Name.Position()), "input type of %q is \"choice\" but \"options\" is not set", n)
				continue
			}
			if len(i.Options) == 0 {
				// GitHub loads a choice input with "options: []".
				rule.Findings = append(rule.Findings, reporting.Warning("events", "choice-without-options", sourcetext.NilUnlessPresent(i.Name.Position()), "input type of %q is \"choice\" but its \"options\" is empty. GitHub loads the workflow and the input offers nothing to choose", n))
				continue
			}
			seen := make(map[string]struct{}, len(i.Options))
			options := listedValues(i.Options)
			for index, o := range i.Options {
				if _, ok := seen[o.Value]; ok {
					rule.Errorf(o.Pos, "option %q is duplicated in options of %q input", o.Value, n)
					rule.Findings[len(rule.Findings)-1].Fixes = repeatedEntryFixes(rule.source, options[index-1], options[index], "-", applicability.Safe)
					continue
				}
				seen[o.Value] = struct{}{}
			}
			if i.Default != nil {
				var b messages.QuotesBuilder
				for _, o := range i.Options {
					b.Append(o.Value)
				}
				if _, ok := seen[i.Default.Text()]; !ok {
					rule.Errorf(sourcetext.NilUnlessPresent(i.Default.Position()), "default value %q of %q input is not included in its options %q", i.Default.Text(), n, b.Build())
				}
			}
		} else {
			if i.Options != nil {
				rule.Errorf(i.OptionsPos, "\"options\" can not be set to %q input because its input type is not \"choice\"", n)
			}
			if i.Default != nil {
				switch i.Type {
				case definition.WorkflowDispatchEventInputTypeNumber:
					if _, err := strconv.ParseFloat(i.Default.Text(), 64); err != nil && !errors.Is(err, strconv.ErrRange) {
						rule.Errorf(
							sourcetext.NilUnlessPresent(i.Default.Position()),
							"type of %q input is \"number\" but its default value %q cannot be parsed as a float number: %s",
							i.Name.Text(),
							i.Default.Text(),
							err,
						)
					}
				case definition.WorkflowDispatchEventInputTypeBoolean:
					if d := strings.ToLower(i.Default.Text()); d != "true" && d != "false" {
						rule.Errorf(sourcetext.NilUnlessPresent(i.Default.Position()), "type of %q input is \"boolean\". its default value %q must be \"true\" or \"false\"", n, i.Default.Text())
					}
				case definition.WorkflowDispatchEventInputTypeNone,
					definition.WorkflowDispatchEventInputTypeString,
					definition.WorkflowDispatchEventInputTypeChoice,
					definition.WorkflowDispatchEventInputTypeEnvironment:
				}
			}
		}
	}
	// https://docs.github.com/en/actions/using-workflows/events-that-trigger-workflows#providing-inputs
	// https://github.blog/changelog/2025-12-04-actions-workflow-dispatch-workflows-now-support-25-inputs
	if len(event.Inputs) > 25 {
		rule.Errorf(
			event.InputsPos,
			"workflow_dispatch has %d inputs, more than the 25 GitHub accepts. see https://docs.github.com/en/actions/using-workflows/events-that-trigger-workflows#providing-inputs",
			len(event.Inputs),
		)
	}
}

// https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#image_version
func (rule *eventsCheck) checkImageVersionEvent(event *definition.ImageVersionEvent) {
	rule.checkTypes("image_version", event.Types, events.AllWebhookTypes["image_version"])
	rule.checkRepeatedTypes(event.EventName(), event.Types)
	rule.checkRepeatedPatterns(event.EventName(), "names", event.Names)
	rule.checkRepeatedPatterns(event.EventName(), "versions", event.Versions)
}
